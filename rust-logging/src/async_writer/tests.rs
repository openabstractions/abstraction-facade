//! Tests of the generated queued writer (idl/gen/queued_rust.go), the
//! sink-outage conformance fixture among them.
use super::*;
use std::path::PathBuf;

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
        self.get(key)
            .unwrap_or_else(|| panic!("fixture has no member {key}"))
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
                while *i < b.len() && (b[*i] == b'-' || b[*i] == b'.' || b[*i].is_ascii_digit())
                {
                    *i += 1;
                }
                Json::Number(
                    std::str::from_utf8(&b[start..*i])
                        .expect("digits")
                        .parse()
                        .expect("number"),
                )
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
                format!(
                    "service resolution: {}: abstraction.logging/sink@1 (capability abstraction.logging) at the installed runtime: {}",
                    outage.status, outage.cause
                ),
            ));
        }
        Ok(())
    }
}

impl OutageSink {
    fn set(&self, down: bool) {
        self.0.lock().expect("outage").down = down;
    }
    fn rebinds(&self) -> usize {
        self.0.lock().expect("outage").rebinds
    }
    fn delivered(&self) -> Vec<Record> {
        self.0.lock().expect("outage").delivered.clone()
    }
}

fn outage_sink() -> OutageSink {
    OutageSink(Arc::new(Mutex::new(Outage {
        write_error: "down".into(),
        status: "runtime_unavailable".into(),
        cause: "down".into(),
        ..Default::default()
    })))
}

fn eventually(what: &str, condition: impl Fn() -> bool) {
    let deadline = Instant::now() + Duration::from_secs(10);
    while !condition() {
        assert!(Instant::now() < deadline, "timed out waiting for {what}");
        std::thread::sleep(Duration::from_millis(1));
    }
}

fn counts_of(c: &Counts) -> (u64, u64, u64, u64, u64, usize, bool) {
    (
        c.accepted,
        c.dropped,
        c.written,
        c.failed,
        c.abandoned,
        c.queued,
        c.failing,
    )
}

fn counts_from(j: &Json) -> (u64, u64, u64, u64, u64, usize, bool) {
    let n = |k: &str| j.at(k).number() as u64;
    (
        n("accepted"),
        n("dropped"),
        n("written"),
        n("failed"),
        n("abandoned"),
        n("queued") as usize,
        j.at("failing").flag(),
    )
}

fn fixture() -> Option<Json> {
    let path = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("../../../conformance/faults/sink-outage/sink-outage.json");
    std::fs::read_to_string(path).ok().map(|text| parse(&text))
}

fn run_fixture(f: &Json, reporter: bool) {
    let options = f.at("options");
    let sink = OutageSink(Arc::new(Mutex::new(Outage {
        write_error: f.at("outage").at("write_error").text().into(),
        status: f.at("outage").at("rebind_error").at("status").text().into(),
        cause: f.at("outage").at("rebind_error").at("cause").text().into(),
        ..Default::default()
    })));
    let transitions = Arc::new(Mutex::new(Vec::<String>::new()));
    let failure = Arc::new(Mutex::new(None::<DeliveryError>));
    let lines = Arc::new(Mutex::new(Vec::<String>::new()));
    let mut async_options = AsyncOptions {
        capacity: options.at("capacity").number() as usize,
        initial_backoff: Duration::from_millis(options.at("initial_backoff_ms").number() as u64),
        max_backoff: Duration::from_millis(options.at("max_backoff_ms").number() as u64),
        program: options.at("program").text().into(),
        ..Default::default()
    };
    if !reporter {
        let (t1, t2, t3, seen) = (
            Arc::clone(&transitions),
            Arc::clone(&transitions),
            Arc::clone(&transitions),
            Arc::clone(&failure),
        );
        async_options.on_failure = Some(Box::new(move |error, _| {
            *seen.lock().expect("failure") = Some(error.clone());
            t1.lock().expect("transitions").push("failure".into());
        }));
        async_options.on_overflow = Some(Box::new(move |_| {
            t2.lock().expect("transitions").push("overflow".into())
        }));
        async_options.on_recovery = Some(Box::new(move |_| {
            t3.lock().expect("transitions").push("recovery".into())
        }));
    }
    let captured = Arc::clone(&lines);
    let mut writer = AsyncWriter::reporting(
        sink.clone(),
        async_options,
        Arc::new(move |line: &str| captured.lock().expect("lines").push(line.to_string())),
    );
    let reported = || {
        if reporter {
            lines.lock().expect("lines").len()
        } else {
            transitions.lock().expect("transitions").len()
        }
    };
    let mut last = Counts::default();
    for (index, step) in f.at("steps").items().iter().enumerate() {
        if let Some(defaults) = step.get("defaults") {
            let options = AsyncOptions::default();
            assert_eq!(options.capacity as f64, defaults.at("capacity").number());
            assert_eq!(options.initial_backoff.as_millis() as f64, defaults.at("initial_backoff_ms").number());
            assert_eq!(options.max_backoff.as_millis() as f64, defaults.at("max_backoff_ms").number());
            assert_eq!(options.write_timeout.expect("default timeout").as_millis() as f64, defaults.at("write_timeout_ms").number());
            assert_eq!(BACKOFF_JITTER * 100.0, defaults.at("jitter_percent").number());
            assert_eq!(GAP_MESSAGE, defaults.at("gap_message").text());
        } else if let Some(messages) = step.get("log") {
            for message in messages.texts() {
                writer.log(0, &message, BTreeMap::new());
            }
        } else if let Some(down) = step.get("outage") {
            sink.set(down.flag());
        } else if let Some(hold) = step.get("hold") {
            let mut outage = sink.0.lock().expect("outage");
            outage.hold = Some(hold.text().to_string());
            outage.release = false;
        } else if step.get("release").is_some() {
            sink.0.lock().expect("outage").release = true;
        } else if let Some(counts) = step.get("counts") {
            assert_eq!(
                counts_of(&writer.counts()),
                counts_from(counts),
                "step {index}"
            );
        } else if step.get("close").is_some() {
            last = writer.close(Duration::from_secs(5));
        } else {
            match step.at("await").text() {
                "settled" => eventually("settled", || {
                    let c = writer.counts();
                    c.queued == 0
                        && !c.failing
                        && c.written + c.failed + c.abandoned == c.accepted
                }),
                "failing" => eventually("the failure report", || {
                    writer.counts().failing && reported() >= 1
                }),
                "retry" => eventually("a retry during the outage", || sink.rebinds() >= 2),
                "held" => {
                    eventually("the held delivery", || sink.0.lock().expect("outage").held)
                }
                other => panic!("unknown await {other}"),
            }
        }
    }
    let expect = f.at("expect");
    assert_eq!(counts_of(&last), counts_from(expect.at("counts")));
    assert!(
        last.last_error
            .contains(expect.at("last_error_contains").text()),
        "last error {}",
        last.last_error
    );
    let delivered = sink.delivered();
    assert_eq!(
        delivered.iter().map(|r| r.msg.clone()).collect::<Vec<_>>(),
        expect.at("delivered").texts()
    );
    let (gap, want) = (&delivered[2], expect.at("gap"));
    assert_eq!(
        (gap.level, gap.msg.as_str()),
        (want.at("level").number() as i64, want.at("msg").text())
    );
    assert_eq!(gap.identity.len(), 1);
    let writer_claim = &gap.identity[0];
    assert_eq!(
        (
            writer_claim.hop,
            writer_claim.by.as_str(),
            writer_claim.program.as_str()
        ),
        (
            want.at("hop").number() as i64,
            want.at("by").text(),
            want.at("program").text()
        )
    );
    if let Json::Object(attrs) = want.at("attrs") {
        for (key, value) in attrs {
            assert_eq!(
                gap.attrs.get(key).map(String::as_str),
                Some(value.text()),
                "gap attribute {key}"
            );
        }
    }
    for key in want.at("timestamps").texts() {
        let value = &gap.attrs[&key];
        assert!(
            value.len() == 27 && value.ends_with('Z') && value.as_bytes()[19] == b'.',
            "gap instant {key} = {value}"
        );
    }
    assert!(gap.attrs["since"] <= gap.attrs["until"]);
    // Every drop is reported by exactly one gap record; a later gap record
    // begins where the previous one ended.
    let gaps: Vec<&Record> = delivered
        .iter()
        .filter(|r| r.msg == want.at("msg").text())
        .collect();
    assert_eq!(
        gaps.iter()
            .map(|r| r.attrs["dropped"].clone())
            .collect::<Vec<_>>(),
        expect.at("gaps_dropped").texts()
    );
    let reported_total: u64 = gaps
        .iter()
        .map(|r| r.attrs["dropped"].parse::<u64>().expect("dropped count"))
        .sum();
    assert_eq!(reported_total, last.dropped, "gap records against counts");
    for pair in gaps.windows(2) {
        assert_eq!(pair[1].attrs["since"], pair[0].attrs["until"]);
    }
    for r in &gaps {
        for key in want.at("timestamps").texts() {
            let value = &r.attrs[&key];
            assert!(
                value.len() == 27 && value.ends_with('Z') && value.as_bytes()[19] == b'.',
                "gap instant {key} = {value}"
            );
        }
        assert!(r.attrs["since"] <= r.attrs["until"]);
    }
    if reporter {
        assert_eq!(*lines.lock().expect("lines"), expect.at("reporter").texts());
    } else {
        assert!(lines.lock().expect("lines").is_empty());
        assert_eq!(
            *transitions.lock().expect("transitions"),
            expect.at("transitions").texts()
        );
        let failure = failure.lock().expect("failure").clone().expect("a failure");
        assert_eq!(failure.class, expect.at("failure_status").text());
    }
}

/// conformance/faults/sink-outage, which every language runs [LOG-S12, LOG-S13].
#[test]
fn sink_outage_fixture() {
    let Some(f) = fixture() else {
        eprintln!("conformance/faults/sink-outage is not beside this crate; skipped");
        return;
    };
    run_fixture(&f, false);
    run_fixture(&f, true);
}

/// A 2,000-record burst while the service is down drops exactly the newest
/// 2000 - 1024, reports the overflow once, and the gap record carries the count.
#[test]
fn burst_during_an_outage_drops_the_newest_and_the_gap_carries_the_count() {
    let sink = outage_sink();
    let overflows = Arc::new(Mutex::new(0));
    let seen = Arc::clone(&overflows);
    let mut writer = AsyncWriter::new(
        sink.clone(),
        AsyncOptions {
            initial_backoff: Duration::from_millis(5),
            max_backoff: Duration::from_millis(20),
            on_overflow: Some(Box::new(move |_| *seen.lock().expect("overflows") += 1)),
            on_failure: Some(Box::new(|_, _| {})),
            ..Default::default()
        },
    );
    sink.set(true);
    for i in 0..2000 {
        writer.log(0, &format!("b{i:04}"), BTreeMap::new());
    }
    let during = writer.counts();
    assert_eq!(
        (during.accepted, during.dropped, during.queued),
        (1024, 976, 1024)
    );
    eventually("a retry during the outage", || {
        writer.counts().failing && sink.rebinds() >= 2
    });
    sink.set(false);
    let last = writer.close(Duration::from_secs(10));
    assert_eq!((last.written, last.failed, last.dropped), (1024, 0, 976));
    let delivered = sink.delivered();
    assert_eq!(delivered.len(), 1025);
    assert_eq!(
        (
            delivered[0].msg.as_str(),
            delivered[0].attrs["dropped"].as_str()
        ),
        (GAP_MESSAGE, "976")
    );
    assert_eq!(
        (delivered[1].msg.as_str(), delivered[1024].msg.as_str()),
        ("b0000", "b1023")
    );
    assert_eq!(*overflows.lock().expect("overflows"), 1);
}

/// With no callbacks, an outage and its recovery are exactly two lines, and
/// no record is among them.
#[test]
fn without_callbacks_an_outage_is_two_reporter_lines() {
    let sink = outage_sink();
    sink.set(true);
    let lines = Arc::new(Mutex::new(Vec::<String>::new()));
    let captured = Arc::clone(&lines);
    let mut writer = AsyncWriter::reporting(
        sink.clone(),
        AsyncOptions {
            initial_backoff: Duration::from_millis(5),
            max_backoff: Duration::from_millis(10),
            ..Default::default()
        },
        Arc::new(move |line: &str| captured.lock().expect("lines").push(line.into())),
    );
    for i in 0..3 {
        writer.log(0, &format!("secret record {i}"), BTreeMap::new());
    }
    eventually("a retry", || sink.rebinds() >= 3);
    sink.set(false);
    let last = writer.close(Duration::from_secs(5));
    assert_eq!(
        *lines.lock().expect("lines"),
        vec![
            "abstraction.logging: service unreachable (runtime_unavailable); 3 queued, 0 dropped".to_string(),
            "abstraction.logging: delivering again; 0 dropped".to_string(),
        ]
    );
    assert_eq!((last.written, last.failed), (3, 0));
}

/// Close at its deadline during an outage counts the head record failed and
/// the rest abandoned.
#[test]
fn close_at_the_deadline_during_an_outage_counts_abandoned() {
    let sink = outage_sink();
    sink.set(true);
    let mut writer = AsyncWriter::new(
        sink.clone(),
        AsyncOptions {
            initial_backoff: Duration::from_millis(5),
            max_backoff: Duration::from_millis(10),
            on_failure: Some(Box::new(|_, _| {})),
            ..Default::default()
        },
    );
    for i in 0..5 {
        writer.log(0, &format!("a{i}"), BTreeMap::new());
    }
    eventually("the failure", || writer.counts().failing);
    let began = Instant::now();
    let last = writer.close(Duration::from_millis(100));
    assert!(began.elapsed() < Duration::from_secs(2));
    assert_eq!(counts_of(&last), (5, 0, 0, 1, 4, 0, true));
}

/// A hung sink costs `write` nothing; the delivery times out as a failure of
/// class timeout, and the records are delivered once the sink returns.
#[test]
fn a_hung_sink_times_out_and_delivers_once_it_returns() {
    #[derive(Clone)]
    struct Gate(Arc<(Mutex<bool>, Condvar)>, Arc<Mutex<Vec<String>>>);
    impl Deliver for Gate {
        fn deliver(&mut self, record: &Record) -> Result<(), DeliveryError> {
            let (open, signal) = &*self.0;
            let mut open = open.lock().expect("gate");
            while !*open {
                open = signal.wait(open).expect("gate");
            }
            self.1.lock().expect("delivered").push(record.msg.clone());
            Ok(())
        }
    }
    let gate = Gate(
        Arc::new((Mutex::new(false), Condvar::new())),
        Arc::new(Mutex::new(Vec::new())),
    );
    let failure = Arc::new(Mutex::new(None::<DeliveryError>));
    let seen = Arc::clone(&failure);
    let mut writer = AsyncWriter::new(
        gate.clone(),
        AsyncOptions {
            write_timeout: Some(Duration::from_millis(30)),
            initial_backoff: Duration::from_millis(1),
            max_backoff: Duration::from_millis(2),
            on_failure: Some(Box::new(move |error, _| {
                *seen.lock().expect("failure") = Some(error.clone())
            })),
            ..Default::default()
        },
    );
    let mut latencies = Vec::new();
    for i in 0..100 {
        let began = Instant::now();
        writer.log(0, &format!("h{i}"), BTreeMap::new());
        latencies.push(began.elapsed());
    }
    latencies.sort();
    // The 95th percentile, so one scheduler preemption on a loaded host does not decide it.
    assert!(
        latencies[95] < Duration::from_millis(1),
        "write 95th percentile {:?}",
        latencies[95]
    );
    eventually("the timeout failure", || {
        failure.lock().expect("failure").is_some()
    });
    assert_eq!(
        failure
            .lock()
            .expect("failure")
            .as_ref()
            .map(|e| e.class.as_str()),
        Some("timeout")
    );
    let during = writer.counts();
    assert_eq!((during.failed, during.queued), (0, 100));
    {
        let (open, signal) = &*gate.0;
        *open.lock().expect("gate") = true;
        signal.notify_all();
    }
    let last = writer.close(Duration::from_secs(10));
    assert_eq!((last.written, last.failed, last.failing), (100, 0, false));
}

#[test]
fn instants_are_fixed_width() {
    assert_eq!(instant(UNIX_EPOCH), "1970-01-01T00:00:00.000000Z");
    assert_eq!(
        instant(UNIX_EPOCH + Duration::from_micros(1_789_000_123_456_789)),
        "2026-09-10T00:28:43.456789Z"
    );
}

/// A sink that refuses one message as the native transport refuses a frame
/// over its limit, before sending, through the crate's own mapping of that
/// transport error, and records every other delivery.
#[cfg(feature = "native")]
#[derive(Clone)]
struct RefusingSink {
    refuse: String,
    seen: Arc<Mutex<(Vec<String>, usize)>>,
}

#[cfg(feature = "native")]
impl Deliver for RefusingSink {
    fn deliver(&mut self, record: &Record) -> Result<(), DeliveryError> {
        if record.msg == self.refuse {
            return Err(crate::delivery_error(crate::logging::CallError::Transport(
                abstraction_facade_native::TransportError {
                    status: abstraction_ipc::INVALID_ARGUMENT,
                    transferred: 0,
                    message: "outbound frame too large",
                },
            )));
        }
        self.seen.lock().expect("seen").0.push(record.msg.clone());
        Ok(())
    }
    fn rebind(&mut self) -> Result<(), DeliveryError> {
        self.seen.lock().expect("seen").1 += 1;
        Ok(())
    }
}

/// conformance/faults/sink-outage/oversized-record.json [LOG-S12; ruling
/// 2026-11-24 generated-only 4(b)]: the record the transport refuses before
/// sending is counted failed and leaves the queue, and both ordinary records
/// around it arrive, with no rebind and no transition.
#[cfg(feature = "native")]
#[test]
fn oversized_record_fixture() {
    let path = PathBuf::from(env!("CARGO_MANIFEST_DIR"))
        .join("../../../conformance/faults/sink-outage/oversized-record.json");
    let Ok(text) = std::fs::read_to_string(path) else {
        eprintln!("conformance/faults/sink-outage is not beside this crate; skipped");
        return;
    };
    let f = parse(&text);
    for reporter in [false, true] {
        let options = f.at("options");
        let sink = RefusingSink {
            refuse: f.at("refuse").text().into(),
            seen: Arc::new(Mutex::new((Vec::new(), 0))),
        };
        let transitions = Arc::new(Mutex::new(Vec::<String>::new()));
        let lines = Arc::new(Mutex::new(Vec::<String>::new()));
        let mut async_options = AsyncOptions {
            capacity: options.at("capacity").number() as usize,
            initial_backoff: Duration::from_millis(options.at("initial_backoff_ms").number() as u64),
            max_backoff: Duration::from_millis(options.at("max_backoff_ms").number() as u64),
            program: options.at("program").text().into(),
            ..Default::default()
        };
        if !reporter {
            let (t1, t2, t3) = (Arc::clone(&transitions), Arc::clone(&transitions), Arc::clone(&transitions));
            async_options.on_failure = Some(Box::new(move |_, _| t1.lock().expect("transitions").push("failure".into())));
            async_options.on_overflow = Some(Box::new(move |_| t2.lock().expect("transitions").push("overflow".into())));
            async_options.on_recovery = Some(Box::new(move |_| t3.lock().expect("transitions").push("recovery".into())));
        }
        let captured = Arc::clone(&lines);
        let mut writer = AsyncWriter::reporting(
            sink.clone(),
            async_options,
            Arc::new(move |line: &str| captured.lock().expect("lines").push(line.to_string())),
        );
        let mut last = Counts::default();
        for step in f.at("steps").items() {
            if let Some(messages) = step.get("log") {
                for message in messages.texts() {
                    writer.log(0, &message, BTreeMap::new());
                }
            } else if step.get("close").is_some() {
                last = writer.close(Duration::from_secs(5));
            } else {
                assert_eq!(step.at("await").text(), "settled");
                eventually("settled", || {
                    let c = writer.counts();
                    c.queued == 0 && c.written + c.failed + c.abandoned == c.accepted
                });
            }
        }
        let expect = f.at("expect");
        assert_eq!(counts_of(&last), counts_from(expect.at("counts")), "reporter {reporter}");
        assert!(last.last_error.contains("outbound frame too large"), "last error {}", last.last_error);
        let (delivered, rebinds) = sink.seen.lock().expect("seen").clone();
        assert_eq!(delivered, expect.at("delivered").texts());
        assert_eq!(rebinds as f64, expect.at("rebinds").number());
        assert_eq!(*lines.lock().expect("lines"), expect.at("reporter").texts());
        assert_eq!(*transitions.lock().expect("transitions"), expect.at("transitions").texts());
    }
}

/// write() cuts a message over max_message_bytes on a character boundary and
/// marks the record truncated [LOG-R8; ruling 2026-11-24 generated-only 4(c)].
#[test]
fn write_cuts_the_message_at_max_message_bytes() {
    let sink = outage_sink();
    let mut writer = AsyncWriter::new(sink.clone(), AsyncOptions::default());
    let limit = crate::logging::MAX_MESSAGE_BYTES as usize;
    // A three-byte character straddles the limit.
    let long = format!("{}\u{20ac}{}", "a".repeat(limit - 1), "z".repeat(20 * 1024 - limit - 2));
    writer.log(0, &long, BTreeMap::from([("k".to_string(), "v".to_string())]));
    writer.log(0, &"b".repeat(limit), BTreeMap::new());
    writer.close(Duration::from_secs(5));
    let delivered = sink.delivered();
    assert_eq!(delivered.len(), 2);
    assert_eq!(delivered[0].msg, "a".repeat(limit - 1));
    assert_eq!(delivered[0].attrs.get("logging.truncated").map(String::as_str), Some("true"));
    assert_eq!(delivered[0].attrs.get("k").map(String::as_str), Some("v"));
    assert_eq!(delivered[1].msg.len(), limit);
    assert!(!delivered[1].attrs.contains_key("logging.truncated"));
}
