//! Acceptance 3 of the ruling 2026-11-24 rust log bridge: when `log` already
//! has a logger, `start_with` still starts, queues one WARN record naming the
//! failure, and `logger()` keeps writing.
mod support;
use abstraction_facade_logging::logger;
use abstraction_facade_service::Machine;
use log_over_abstraction_logging::start_with;
use std::sync::atomic::{AtomicUsize, Ordering};
use std::time::Duration;
use support::{records, Runtime};

/// The application's own logger, set before the bridge.
struct Own(AtomicUsize);
impl log::Log for Own {
    fn enabled(&self, _: &log::Metadata<'_>) -> bool {
        true
    }
    fn log(&self, _: &log::Record<'_>) {
        self.0.fetch_add(1, Ordering::SeqCst);
    }
    fn flush(&self) {}
}
static OWN: Own = Own(AtomicUsize::new(0));

#[test]
fn another_logger_keeps_its_place_and_start_warns() {
    log::set_logger(&OWN).expect("the first logger");
    log::set_max_level(log::LevelFilter::Warn);
    let runtime = Runtime::new(None);
    let started = start_with(Machine::with_connector("resolver", runtime.clone()), "log-bridge-test").expect("start is Ok");
    assert_eq!(log::max_level(), log::LevelFilter::Warn, "the bridge leaves the level alone");
    log::warn!("to the application's logger");
    assert_eq!(OWN.0.load(Ordering::SeqCst), 1);
    assert!(logger().expect("the process logger").info("through logger()", &[]));
    let counts = started.close(Duration::from_secs(10));
    assert_eq!((counts.written, counts.dropped), (2, 0));

    let got = records(&runtime);
    assert_eq!(got.len(), 2);
    assert_eq!((got[0].level, got[0].msg.as_str()), (4, "log bridge not installed"));
    assert!(got[0].attrs["error"].contains("already initialized"), "{:?}", got[0].attrs);
    assert_eq!((got[1].level, got[1].msg.as_str()), (0, "through logger()"));
}
