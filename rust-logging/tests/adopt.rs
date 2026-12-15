//! One-line adoption and its crash hook (designs/0.9.0/logging.md L2, L5;
//! CONTRACT.md LOG-S11, LOG-S17, LOG-S18) through the generated start_with
//! over a scripted runtime: the resolver answers, the sink takes records and
//! the crash service answers Report.
mod common;
use abstraction_facade_logging::{logging, start_with};
use abstraction_facade_service::{Error, Machine, ResolutionFailure};
use common::{copied, Down, NoRuntime, Runtime};
use logging::JsonRecord;
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

/// Each start installs a panic hook, which is the process's: the tests run
/// one at a time.
static SERIAL: Mutex<()> = Mutex::new(());

fn serial() -> std::sync::MutexGuard<'static, ()> {
    SERIAL.lock().unwrap_or_else(|poisoned| poisoned.into_inner())
}

/// The crash record inside a Report frame.
fn crash_of(frame: &str) -> logging::Crash {
    let at = frame.find("\"crash\":").expect("crash argument") + "\"crash\":".len();
    logging::Crash::from_json(&frame.as_bytes()[at..frame.len() - 2]).expect("a generated Crash")
}

/// LOG-S11: with no runtime, start returns at once, check returns the
/// facade's resolution error and close reports the record not delivered.
#[test]
fn start_with_no_runtime_returns_and_close_reports_the_record() {
    let _serial = serial();
    let began = Instant::now();
    let log = start_with(Machine::installed_with_connector(NoRuntime), "adopt-test").expect("start never fails");
    assert!(began.elapsed() < Duration::from_secs(1));
    assert!(log.info("first record", &[]));
    let error = log.check(None).expect_err("no runtime");
    match *error.downcast::<Error<Down>>().expect("the facade's error") {
        Error::Resolution(r) => {
            assert_eq!(r.failure, ResolutionFailure::RuntimeUnavailable);
            assert_eq!(r.contract, "abstraction.logging/sink@1");
            assert_eq!(r.cause, Some(Down("no runtime installed")));
        }
        other => panic!("want Error::Resolution, got {other:?}"),
    }
    let counts = log.close(None);
    assert_eq!((counts.failed, counts.written, counts.queued), (1, 0, 0));
    assert!(counts.last_error.contains("runtime_unavailable"), "{}", counts.last_error);
}

/// LOG-S11: a runtime that answers five seconds late still receives the first
/// record: start returns at once and close without a deadline waits for it.
#[test]
fn a_runtime_that_answers_late_receives_the_first_record() {
    let _serial = serial();
    let runtime = Runtime::slow(Duration::from_secs(5));
    let began = Instant::now();
    let log = start_with(Machine::with_connector("resolver", runtime.clone()), "first-run").expect("start");
    assert!(log.info("first record", &[]));
    assert!(began.elapsed() < Duration::from_secs(1));
    let counts = log.close(None);
    assert!(began.elapsed() >= Duration::from_secs(5));
    assert_eq!((counts.written, counts.failed), (1, 0));
    let writes = copied(&runtime.writes);
    assert_eq!(writes.len(), 1, "{writes:?}");
    assert!(writes[0].contains("\"first record\""), "{}", writes[0]);
    assert!(!counts.failing && counts.last_error.is_empty(), "{counts:?}");
}

/// A runtime without crash@1 still takes the records, and the logger queues
/// one warning naming the crash service's failure once it learns of it.
#[test]
fn start_without_the_crash_service_logs_and_warns() {
    let _serial = serial();
    let runtime = Runtime::new(Some("abstraction.logging/crash@1"));
    let log = start_with(Machine::with_connector("resolver", runtime.clone()), "adopt-test").expect("start");
    assert!(log.info("after start", &[]));
    log.check(None).expect("bound");
    let deadline = Instant::now() + Duration::from_secs(5);
    while log.writer().counts().accepted < 2 && Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(10));
    }
    let counts = log.close(Duration::from_secs(5));
    assert_eq!((counts.written, counts.dropped), (2, 0));
    let writes = copied(&runtime.writes);
    assert!(writes[0].contains("\"after start\""), "{}", writes[0]);
    assert!(writes[1].contains("\"crash reports unavailable\"") && writes[1].contains("\"level\":4"), "{}", writes[1]);
}

/// LOG-S18: the panic hook reports kind panic, the payload, the backtrace, the
/// thread's name and the program, each cut on a character boundary, then runs
/// the hook it replaced, after the records queued before it. One test: the
/// panic hook is the process's.
#[test]
fn panic_hook_reports_the_crash_and_runs_the_previous_hook() {
    let _serial = serial();
    let previous: Arc<Mutex<Vec<String>>> = Arc::default();
    let seen = Arc::clone(&previous);
    std::panic::set_hook(Box::new(move |info| {
        let payload = info.payload();
        let text = payload.downcast_ref::<&str>().map(|s| s.to_string()).or_else(|| payload.downcast_ref::<String>().cloned());
        seen.lock().unwrap().push(text.unwrap_or_default());
    }));
    let runtime = Runtime::new(None);
    let log = start_with(Machine::with_connector("resolver", runtime.clone()), "adopt-test").expect("start");
    assert!(log.info("first record", &[("language", "rust")]));

    let crashed = std::thread::Builder::new()
        .name("crasher".into())
        .spawn(|| panic!("forced crash from rust"))
        .unwrap()
        .join();
    assert!(crashed.is_err());
    let reports = copied(&runtime.reports);
    assert_eq!(reports.len(), 1);
    let crash = crash_of(&reports[0]);
    assert_eq!(
        (crash.kind.as_str(), crash.value.as_str(), crash.thread.as_str(), crash.program.as_str()),
        ("panic", "forced crash from rust", "crasher", "adopt-test")
    );
    assert!(!crash.stack.is_empty() && crash.stack.len() <= 262144);
    assert_eq!(copied(&previous), vec!["forced crash from rust".to_string()]);
    // The record queued before the panic reached the sink before the report.
    assert_eq!(copied(&runtime.written_before), vec![1]);

    // A payload past its bound is cut on a character boundary; a payload
    // that is no string is the language's own placeholder.
    let long = "é".repeat(9000);
    let thrown = long.clone();
    assert!(std::panic::catch_unwind(move || panic!("{thrown}")).is_err());
    assert!(std::panic::catch_unwind(|| std::panic::panic_any(7u32)).is_err());
    let reports = copied(&runtime.reports);
    assert_eq!(reports.len(), 3);
    let cut = crash_of(&reports[1]);
    assert_eq!(cut.value, "é".repeat(8192));
    assert_eq!(cut.thread, std::thread::current().name().unwrap_or_default());
    assert_eq!(crash_of(&reports[2]).value, "Box<dyn Any>");
    assert_eq!(copied(&previous).len(), 3);

    let counts = log.close(Duration::from_secs(5));
    assert_eq!((counts.written, counts.dropped), (1, 0));
    // The scripted reply is the outcome the generated client decodes.
    use logging::CrashReporter;
    let outcome = logging::CrashReporterClient::new(runtime.clone()).report(logging::Crash::default()).expect("outcome");
    assert_eq!(outcome.as_str(), "recorded");
    let writes = copied(&runtime.writes);
    assert!(writes[0].contains("\"first record\"") && writes[0].contains("\"language\":\"rust\""), "{}", writes[0]);
}
