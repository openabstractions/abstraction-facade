//! The scripted runtime the adoption tests start against: the resolver
//! answers every contract except a refused one, the sink keeps every frame and
//! the crash service answers Report with an outcome.
#![allow(dead_code)]
use abstraction_facade_service::{wire::Scope, Connector, FrameTransport};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

#[derive(Debug, PartialEq)]
pub struct Down(pub &'static str);
impl std::fmt::Display for Down {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.0)
    }
}
impl std::error::Error for Down {}

/// A runtime that resolves every contract except `refuse`, takes sink writes
/// and answers crash reports, keeping every frame it was sent.
#[derive(Clone)]
pub struct Runtime {
    pub refuse: Option<&'static str>,
    pub writes: Arc<Mutex<Vec<String>>>,
    pub reports: Arc<Mutex<Vec<String>>>,
    /// The sink writes received when each report arrived.
    pub written_before: Arc<Mutex<Vec<usize>>>,
    /// How long each resolution waits before the resolver answers.
    pub resolve_delay: Duration,
}
impl Runtime {
    pub fn new(refuse: Option<&'static str>) -> Self {
        Self { refuse, writes: Arc::default(), reports: Arc::default(), written_before: Arc::default(), resolve_delay: Duration::ZERO }
    }
    /// A runtime whose resolver answers `delay` late, as one proving a program it
    /// has not seen before.
    pub fn slow(delay: Duration) -> Self {
        Self { resolve_delay: delay, ..Self::new(None) }
    }
}
/// The frame without whitespace outside strings.
fn compact(frame: &[u8]) -> String {
    let (mut out, mut quoted, mut escaped) = (String::new(), false, false);
    for c in String::from_utf8(frame.to_vec()).unwrap().chars() {
        if quoted || !c.is_whitespace() {
            out.push(c);
        }
        if escaped {
            escaped = false;
        } else if c == '\\' {
            escaped = quoted;
        } else if c == '"' {
            quoted = !quoted;
        }
    }
    out
}
fn between<'a>(text: &'a str, start: &str, end: &str) -> &'a str {
    let at = text.find(start).unwrap_or_else(|| panic!("{start} in {text}")) + start.len();
    &text[at..at + text[at..].find(end).expect(end)]
}
impl FrameTransport for Runtime {
    type Error = Down;
    fn write_frame(&self, frame: &[u8]) -> Result<(), Down> {
        // A slow sink: a record queued just before a panic is still in flight.
        std::thread::sleep(Duration::from_millis(100));
        self.writes.lock().unwrap().push(compact(frame));
        Ok(())
    }
    fn exchange_frame(&self, frame: &[u8]) -> Result<Vec<u8>, Down> {
        let text = compact(frame);
        if text.contains("\"abstraction.facade/resolver@1\"") {
            std::thread::sleep(self.resolve_delay);
            let contract = between(&text, "\"contracts\":[\"", "\"");
            if Some(contract) == self.refuse {
                return Ok(br#"{"version":1,"service":"abstraction.facade/resolver@1","method":"Resolve","ok":true,"payload":{"value":{"status":"unavailable"}}}"#.to_vec());
            }
            let capability = contract.split('/').next().unwrap();
            return Ok(format!(
                r#"{{"version":1,"service":"abstraction.facade/resolver@1","method":"Resolve","ok":true,"payload":{{"value":{{"status":"resolved","reference":{{"provider":"scripted","capability":"{capability}","contract":"{contract}","guarantees":[],"scope":"local","transport":"oa-framed-local@1","endpoint":"{contract}"}}}}}}}}"#
            )
            .into_bytes());
        }
        assert!(text.contains("\"abstraction.logging/crash@1\""), "unexpected exchange {text}");
        self.written_before.lock().unwrap().push(self.writes.lock().unwrap().len());
        self.reports.lock().unwrap().push(text);
        Ok(br#"{"version":1,"service":"abstraction.logging/crash@1","method":"Report","ok":true,"payload":{"value":"recorded"}}"#.to_vec())
    }
}
impl Connector for Runtime {
    type Transport = Self;
    type Cancellation = ();
    fn supports(&self, scope: Scope, transport: &str) -> bool {
        scope == Scope::Local && transport == "oa-framed-local@1"
    }
    fn connect(&self, _: &str, _: Option<Instant>, _: Option<()>, _: usize) -> Result<Self, Down> {
        Ok(self.clone())
    }
    fn runtime_endpoint(&self) -> Result<String, Down> {
        Ok("resolver".into())
    }
}

/// A machine with no OpenAbstractions runtime installed.
#[derive(Clone)]
pub struct NoRuntime;
impl FrameTransport for NoRuntime {
    type Error = Down;
    fn write_frame(&self, _: &[u8]) -> Result<(), Down> {
        Err(Down("no runtime"))
    }
    fn exchange_frame(&self, _: &[u8]) -> Result<Vec<u8>, Down> {
        Err(Down("no runtime"))
    }
}
impl Connector for NoRuntime {
    type Transport = Self;
    type Cancellation = ();
    fn supports(&self, scope: Scope, transport: &str) -> bool {
        scope == Scope::Local && transport == "oa-framed-local@1"
    }
    fn connect(&self, _: &str, _: Option<Instant>, _: Option<()>, _: usize) -> Result<Self, Down> {
        Err(Down("no runtime"))
    }
    fn runtime_endpoint(&self) -> Result<String, Down> {
        Err(Down("no runtime installed"))
    }
}

/// A copy, so a failing assertion holds no lock the panic hook takes.
pub fn copied<T: Clone>(values: &Mutex<Vec<T>>) -> Vec<T> {
    values.lock().unwrap().clone()
}
