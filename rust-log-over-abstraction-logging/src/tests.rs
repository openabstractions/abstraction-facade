//! The shared fault conformance/faults/sink-outage with every record written
//! through `log::info!` (ruling 2026-11-24 rust log bridge, acceptance 2;
//! LOG-S12, LOG-S13). The installed bridge queues into an AsyncWriter built
//! with the fixture's options over an in-process sink that fails, rebinds and
//! holds as the fixture's README says.
use super::*;
use abstraction_facade_logging::logging::Record;
use abstraction_facade_logging::{AsyncOptions, Counts, Deliver, DeliveryError, GAP_MESSAGE};
use std::path::PathBuf;
use std::sync::{Arc, Mutex, Once};

/// A JSON value, enough to read the fixture.
#[derive(Clone, Debug)]
enum Json {
    Null,
    Bool(bool),
    Number(f64),
    Text(String),
    List(Vec<Json>),
    Object(Vec<(String, Json)>),
}

impl Json {
    fn get(&self, key: &str) -> Option<&Json> {
        match self {
            Json::Object(members) => members.iter().find(|(k, _)| k == key).map(|(_, v)| v),
            _ => None,
        }
    }
    fn at(&self, key: &str) -> &Json {
        self.get(key).unwrap_or_else(|| panic!("fixture has no member {key}"))
    }
    fn text(&self) -> &str {
        match self {
            Json::Text(t) => t,
            other => panic!("not text: {other:?}"),
        }
    }
    fn number(&self) -> f64 {
        match self {
            Json::Number(n) => *n,
            other => panic!("not a number: {other:?}"),
        }
    }
    fn flag(&self) -> bool {
        matches!(self, Json::Bool(true))
    }
    fn items(&self) -> &[Json] {
        match self {
            Json::List(items) => items,
            other => panic!("not a list: {other:?}"),
        }
    }
    fn texts(&self) -> Vec<String> {
        self.items().iter().map(|j| j.text().to_string()).collect()
    }
}

fn parse(text: &str) -> Json {
    fn space(b: &[u8], i: &mut usize) {
        while *i < b.len() && b[*i].is_ascii_whitespace() {
            *i += 1;
        }
    }
    fn string(b: &[u8], i: &mut usize) -> String {
        *i += 1;
        let mut out = Vec::new();
        while b[*i] != b'"' {
            if b[*i] == b'\\' {
                *i += 1;
            }
            out.push(b[*i]);
            *i += 1;
        }
        *i += 1;
        String::from_utf8(out).expect("utf-8 fixture")
    }
    fn value(b: &[u8], i: &mut usize) -> Json {
        space(b, i);
        match b[*i] {
            b'{' => {
                *i += 1;
                let mut members = Vec::new();
                loop {
                    space(b, i);
                    if b[*i] == b'}' {
                        *i += 1;
                        return Json::Object(members);
                    }
                    let key = string(b, i);
                    space(b, i);
                    *i += 1;
                    members.push((key, value(b, i)));
                    space(b, i);
                    if b[*i] == b',' {
                        *i += 1;
                    }
                }
            }
            b'[' => {
                *i += 1;
                let mut items = Vec::new();
                loop {
                    space(b, i);
                    if b[*i] == b']' {
                        *i += 1;
                        return Json::List(items);
                    }
                    items.push(value(b, i));
                    space(b, i);
                    if b[*i] == b',' {
                        *i += 1;
                    }
                }
            }
            b'"' => Json::Text(string(b, i)),
            b't' => {
                *i += 4;
                Json::Bool(true)
            }
            b'f' => {
                *i += 5;
                Json::Bool(false)
            }
            b'n' => {
                *i += 4;
                Json::Null
            }
            _ => {
                let start = *i;
                while *i < b.len() && (b[*i] == b'-' || b[*i] == b'.' || b[*i].is_ascii_digit()) {
                    *i += 1;
                }
                Json::Number(std::str::from_utf8(&b[start..*i]).expect("digits").parse().expect("number"))
            }
        }
    }
    let mut i = 0;
    value(text.as_bytes(), &mut i)
}

#[derive(Default)]
struct Outage {
    down: bool,
    delivered: Vec<Record>,
    rebinds: usize,
    write_error: String,
    status: String,
    cause: String,
    /// A held message's next successful delivery waits until release.
    hold: Option<String>,
    held: bool,
    release: bool,
}

#[derive(Clone)]
struct OutageSink(Arc<Mutex<Outage>>);

impl Deliver for OutageSink {
    fn deliver(&mut self, record: &Record) -> Result<(), DeliveryError> {
        let mut outage = self.0.lock().expect("outage");
        if outage.down {
            return Err(DeliveryError::write_failed(outage.write_error.clone()));
        }
        if outage.hold.as_deref() == Some(record.msg.as_str()) {
            outage.hold = None;
            outage.held = true;
            while !outage.release {
                drop(outage);
                std::thread::sleep(Duration::from_millis(1));
                outage = self.0.lock().expect("outage");
            }
        }
        outage.delivered.push(record.clone());
        Ok(())
    }
    fn rebind(&mut self) -> Result<(), DeliveryError> {
        let mut outage = self.0.lock().expect("outage");
        outage.rebinds += 1;
        if outage.down {
            return Err(DeliveryError::resolution(
                outage.status.clone(),
                format!("service resolution: {}: {}", outage.status, outage.cause),
            ));
        }
        Ok(())
    }
}

/// The writer the installed bridge queues into; each fixture run sets its own.
static CURRENT: Mutex<Option<&'static AsyncWriter>> = Mutex::new(None);

fn current() -> Option<&'static AsyncWriter> {
    *CURRENT.lock().expect("current writer")
}

fn eventually(what: &str, condition: impl Fn() -> bool) {
    let deadline = Instant::now() + Duration::from_secs(10);
    while !condition() {
        assert!(Instant::now() < deadline, "timed out waiting for {what}");
        std::thread::sleep(Duration::from_millis(1));
    }
}

fn counts_of(c: &Counts) -> (u64, u64, u64, u64, u64, usize, bool) {
    (c.accepted, c.dropped, c.written, c.failed, c.abandoned, c.queued, c.failing)
}

fn counts_from(j: &Json) -> (u64, u64, u64, u64, u64, usize, bool) {
    let n = |k: &str| j.at(k).number() as u64;
    (n("accepted"), n("dropped"), n("written"), n("failed"), n("abandoned"), n("queued") as usize, j.at("failing").flag())
}

/// Runs the fixture's steps, each `log` step through `log::info!`. With
/// `callbacks` the three transitions are recorded and asserted. Without them
/// the writer reports to standard error, which the facade crate's own
/// `sink_outage_fixture` asserts line by line.
fn run_fixture(f: &Json, callbacks: bool) {
    let options = f.at("options");
    let sink = OutageSink(Arc::new(Mutex::new(Outage {
        write_error: f.at("outage").at("write_error").text().into(),
        status: f.at("outage").at("rebind_error").at("status").text().into(),
        cause: f.at("outage").at("rebind_error").at("cause").text().into(),
        ..Default::default()
    })));
    let transitions = Arc::new(Mutex::new(Vec::<String>::new()));
    let failure = Arc::new(Mutex::new(None::<DeliveryError>));
    let mut async_options = AsyncOptions {
        capacity: options.at("capacity").number() as usize,
        initial_backoff: Duration::from_millis(options.at("initial_backoff_ms").number() as u64),
        max_backoff: Duration::from_millis(options.at("max_backoff_ms").number() as u64),
        program: options.at("program").text().into(),
        ..Default::default()
    };
    if callbacks {
        let (t1, t2, t3, seen) = (Arc::clone(&transitions), Arc::clone(&transitions), Arc::clone(&transitions), Arc::clone(&failure));
        async_options.on_failure = Some(Box::new(move |error, _| {
            *seen.lock().expect("failure") = Some(error.clone());
            t1.lock().expect("transitions").push("failure".into());
        }));
        async_options.on_overflow = Some(Box::new(move |_| t2.lock().expect("transitions").push("overflow".into())));
        async_options.on_recovery = Some(Box::new(move |_| t3.lock().expect("transitions").push("recovery".into())));
    }
    let writer: &'static AsyncWriter = Box::leak(Box::new(AsyncWriter::new(sink.clone(), async_options)));
    *CURRENT.lock().expect("current writer") = Some(writer);
    let mut last = Counts::default();
    for (index, step) in f.at("steps").items().iter().enumerate() {
        if let Some(defaults) = step.get("defaults") {
            let options = AsyncOptions::default();
            assert_eq!(options.capacity as f64, defaults.at("capacity").number());
            assert_eq!(options.write_timeout.expect("default timeout").as_millis() as f64, defaults.at("write_timeout_ms").number());
            assert_eq!(FLUSH.as_millis() as f64, defaults.at("write_timeout_ms").number());
            assert_eq!(GAP_MESSAGE, defaults.at("gap_message").text());
        } else if let Some(messages) = step.get("log") {
            for message in messages.texts() {
                log::info!("{message}");
            }
        } else if let Some(down) = step.get("outage") {
            sink.0.lock().expect("outage").down = down.flag();
        } else if let Some(hold) = step.get("hold") {
            let mut outage = sink.0.lock().expect("outage");
            outage.hold = Some(hold.text().to_string());
            outage.release = false;
        } else if step.get("release").is_some() {
            sink.0.lock().expect("outage").release = true;
        } else if let Some(counts) = step.get("counts") {
            assert_eq!(counts_of(&writer.counts()), counts_from(counts), "step {index}");
        } else if step.get("close").is_some() {
            // The bridge's flush waits for the queue, up to the write timeout.
            log::logger().flush();
            last = writer.counts();
        } else {
            match step.at("await").text() {
                "settled" => eventually("settled", || {
                    let c = writer.counts();
                    c.queued == 0 && !c.failing && c.written + c.failed + c.abandoned == c.accepted
                }),
                "failing" => eventually("the failure", || {
                    writer.counts().failing && (!callbacks || !transitions.lock().expect("transitions").is_empty())
                }),
                "retry" => eventually("a retry during the outage", || sink.0.lock().expect("outage").rebinds >= 2),
                "held" => eventually("the held delivery", || sink.0.lock().expect("outage").held),
                other => panic!("unknown await {other}"),
            }
        }
    }
    let expect = f.at("expect");
    assert_eq!(counts_of(&last), counts_from(expect.at("counts")));
    assert!(last.last_error.contains(expect.at("last_error_contains").text()), "last error {}", last.last_error);
    let delivered = sink.0.lock().expect("outage").delivered.clone();
    assert_eq!(delivered.iter().map(|r| r.msg.clone()).collect::<Vec<_>>(), expect.at("delivered").texts());
    let want = expect.at("gap");
    let gaps: Vec<&Record> = delivered.iter().filter(|r| r.msg == want.at("msg").text()).collect();
    assert!(std::ptr::eq(gaps[0], &delivered[2]), "the gap record is the third delivered");
    for gap in &gaps {
        assert_eq!(gap.level, want.at("level").number() as i64);
        let claim = &gap.identity[0];
        assert_eq!(
            (claim.hop, claim.by.as_str(), claim.program.as_str()),
            (want.at("hop").number() as i64, want.at("by").text(), want.at("program").text())
        );
        for key in want.at("timestamps").texts() {
            let value = &gap.attrs[&key];
            assert!(value.len() == 27 && value.ends_with('Z') && value.as_bytes()[19] == b'.', "gap instant {key} = {value}");
        }
        assert!(gap.attrs["since"] <= gap.attrs["until"]);
    }
    assert_eq!(gaps.iter().map(|r| r.attrs["dropped"].clone()).collect::<Vec<_>>(), expect.at("gaps_dropped").texts());
    let total: u64 = gaps.iter().map(|r| r.attrs["dropped"].parse::<u64>().expect("dropped count")).sum();
    assert_eq!(total, last.dropped, "gap records against counts");
    for pair in gaps.windows(2) {
        assert_eq!(pair[1].attrs["since"], pair[0].attrs["until"]);
    }
    // Every other record came through the bridge: INFO, with its logger and source.
    for record in delivered.iter().filter(|r| r.msg != want.at("msg").text()) {
        assert_eq!(record.level, logging::LEVEL_INFO);
        assert_eq!(record.attrs["logger"], module_path!());
        assert!(record.attrs["source"].starts_with(file!()), "{:?}", record.attrs);
        assert_eq!(record.identity[0].program, options.at("program").text());
    }
    if callbacks {
        assert_eq!(*transitions.lock().expect("transitions"), expect.at("transitions").texts());
        let failure = failure.lock().expect("failure").clone().expect("a failure");
        assert_eq!(failure.class, expect.at("failure_status").text());
    }
}

/// conformance/faults/sink-outage through `log::info!` [LOG-S12, LOG-S13].
#[test]
fn sink_outage_through_log_macros() {
    let path = PathBuf::from(env!("CARGO_MANIFEST_DIR")).join("../../../conformance/faults/sink-outage/sink-outage.json");
    let Ok(text) = std::fs::read_to_string(path) else {
        eprintln!("conformance/faults/sink-outage is not beside this crate; skipped");
        return;
    };
    static INSTALL: Once = Once::new();
    INSTALL.call_once(|| install(current).expect("the bridge is log's first logger"));
    let f = parse(&text);
    run_fixture(&f, true);
    run_fixture(&f, false);
}
