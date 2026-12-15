use super::*;
use std::{cell::RefCell, rc::Rc};

#[test]
fn machines_last_call_optional_codec() {
    use super::machines::{JsonRecord, MachineRecord};
    let old = format!("{{\"peer_key\":\"{}\",\"state\":\"active\",\"service_address\":\"\"}}", "a".repeat(64));
    let mut record = MachineRecord::from_json(old.as_bytes()).unwrap();
    assert_eq!(record.last_call_unix_ms, 0);
    assert!(!String::from_utf8(record.to_json()).unwrap().contains("last_call_unix_ms"));
    record.last_call_unix_ms = 1767268800123;
    record.binding_name = "office-computer".into();
    let roundtrip = MachineRecord::from_json(&record.to_json()).unwrap();
    assert_eq!(roundtrip.last_call_unix_ms, 1767268800123);
    assert_eq!(roundtrip.binding_name, "office-computer");
    use super::machines::MachinePage;
    let page = MachinePage::from_json(br#"{"outcome":"page","epoch":"e","request_expires_ms":1,"revision":"r","next_cursor":"","machines":[],"local_service_address":"192.168.10.20:54321"}"#).unwrap();
    assert_eq!(MachinePage::from_json(&page.to_json()).unwrap().local_service_address,"192.168.10.20:54321");
}

#[derive(Clone)]
struct Activating {
    attempts: Rc<RefCell<Vec<Option<Instant>>>>,
    activations: Rc<RefCell<Vec<Option<Instant>>>>,
    allow: bool,
}
impl FrameTransport for Activating {
    type Error = ();
    fn write_frame(&self, _: &[u8]) -> Result<(), ()> { Ok(()) }
    fn exchange_frame(&self, _: &[u8]) -> Result<Vec<u8>, ()> {
        if self.attempts.borrow().len() == 1 { Err(()) }
        else { Ok(reply_frame(Some(reference()), "resolved")) }
    }
}
impl Connector for Activating {
    type Transport = Self;
    type Cancellation = ();
    fn supports(&self, _: wire::Scope, _: &str) -> bool { true }
    fn connect(&self, _: &str, deadline: Option<Instant>, _: Option<()>, _: usize) -> Result<Self, ()> {
        self.attempts.borrow_mut().push(deadline); Ok(self.clone())
    }
    fn runtime_endpoint(&self) -> Result<String, ()> { Ok("resolver".into()) }
    fn platform(&self) -> &str { "linux" }
    fn activate_runtime(&self, _: &str, _: &(), deadline: Option<Instant>, _: Option<()>) -> Result<bool, ()> {
        self.activations.borrow_mut().push(deadline); Ok(self.allow)
    }
}
#[test]
fn installed_activation_retries_once_under_the_original_budget() {
    let end = Instant::now() + Duration::from_secs(8);
    for deadline in [None, Some(end)] {
        let connector = Activating { attempts: Default::default(), activations: Default::default(), allow: true };
        let mut machine = Machine::installed_with_connector(connector.clone());
        if let Some(deadline) = deadline {
            machine = machine.with_deadline(deadline);
        }
        machine.resolve_service("abstraction.job/acceptance@1", vec!["required".into()], wire::Scope::Remote).unwrap();
        assert_eq!(*connector.activations.borrow(), vec![deadline]);
        assert_eq!(*connector.attempts.borrow(), vec![deadline; 3]);
    }
}
#[test]
fn explicit_connector_never_requests_activation() {
    let connector = Activating { attempts: Default::default(), activations: Default::default(), allow: true };
    assert!(Machine::with_connector("explicit", connector.clone())
        .resolve_service("abstraction.job/acceptance@1", vec![], wire::Scope::Remote).is_err());
    assert!(connector.activations.borrow().is_empty());
}
/// Each exchange the fixture saw: endpoint, deadline, cancellation byte, frame size.
type Calls = Rc<RefCell<Vec<(String, Option<Instant>, Option<u8>, usize)>>>;
#[derive(Clone)]
struct Alternate {
    calls: Calls,
    reply: Rc<Vec<u8>>,
}
impl Alternate {
    /// A supported operating system wherever the suite runs.
    const PLATFORM: &'static str = "linux";
}
impl FrameTransport for Alternate {
    type Error = ();
    fn write_frame(&self, _: &[u8]) -> Result<(), ()> {
        Ok(())
    }
    fn exchange_frame(&self, _: &[u8]) -> Result<Vec<u8>, ()> {
        Ok((*self.reply).clone())
    }
}
impl Connector for Alternate {
    type Transport = Self;
    type Cancellation = u8;
    fn supports(&self, s: wire::Scope, t: &str) -> bool {
        s == "remote" && t == "test-framed@1"
    }
    fn connect(&self, e: &str, d: Option<Instant>, c: Option<u8>, n: usize) -> Result<Self, ()> {
        self.calls.borrow_mut().push((e.into(), d, c, n));
        Ok(self.clone())
    }
    fn runtime_endpoint(&self) -> Result<String, ()> {
        Ok("resolver".into())
    }
    fn platform(&self) -> &str {
        Self::PLATFORM
    }
}
fn reference() -> wire::ServiceReference {
    wire::ServiceReference {
        capability: "abstraction.job".into(),
        contract: "abstraction.job/acceptance@1".into(),
        provider: "implementation".into(),
        endpoint: "selected".into(),
        scope: wire::Scope::Remote,
        transport: "test-framed@1".into(),
        guarantees: vec!["required".into()],
    }
}
/// A JSON string literal, escaped the way the wire requires.
fn json(s: &str) -> String {
    let mut out = String::from("\"");
    for c in s.chars() {
        match c {
            '"' => out.push_str("\\\""),
            '\\' => out.push_str("\\\\"),
            c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
            c => out.push(c),
        }
    }
    out.push('"');
    out
}
/// The resolver's reply frame, spelled from the contract's wire names; the
/// generated envelope codec is private to the generated crate.
fn connector(r: Option<wire::ServiceReference>, status: &str) -> Alternate {
    Alternate {
        calls: Rc::new(RefCell::new(vec![])),
        reply: Rc::new(reply_frame(r, status)),
    }
}
fn reply_frame(r: Option<wire::ServiceReference>, status: &str) -> Vec<u8> {
    let reference = match r {
        Some(r) => format!(
            ",\"reference\":{{\"provider\":{},\"capability\":{},\"contract\":{},\"guarantees\":[{}],\"scope\":{},\"transport\":{},\"endpoint\":{}}}",
            json(&r.provider),
            json(&r.capability),
            json(&r.contract),
            r.guarantees.iter().map(|g| json(g)).collect::<Vec<_>>().join(","),
            json(r.scope.as_str()),
            json(&r.transport),
            json(&r.endpoint),
        ),
        None => String::new(),
    };
    format!(
        "{{\"version\":1,\"service\":\"abstraction.facade/resolver@1\",\"method\":\"Resolve\",\"ok\":true,\"payload\":{{\"value\":{{\"status\":{}{}}}}}}}",
        json(status),
        reference
    )
    .into_bytes()
}
/// CONTRACT.md FAC-B4: a resolved binding carries the reference the runtime
/// returned, so an application can name the provider that served it.
#[test]
fn a_resolved_binding_carries_the_reference_the_runtime_returned() {
    let served = reference();
    let c = connector(Some(served.clone()), "resolved");
    let binding = Machine::with_connector("resolver", c)
        .resolve_service(
            &served.contract,
            vec!["required".into()],
            wire::Scope::Remote,
        )
        .unwrap();
    assert_eq!(binding.reference(), Some(&served));
    assert_eq!(binding.reference().unwrap().provider, "implementation");
}
#[test]
fn alternate_connector_preserves_one_budget_and_fixed_binding() {
    let c = connector(Some(reference()), "resolved");
    let d = Instant::now() + Duration::from_secs(1);
    let m = Machine::with_connector("resolver", c.clone())
        .with_deadline(d)
        .with_cancellation(7);
    let b = m
        .resolve_service(
            "abstraction.job/acceptance@1",
            vec!["required".into()],
            wire::Scope::Remote,
        )
        .unwrap();
    assert_eq!(b.endpoint(), "selected");
    assert_eq!(b.reference().unwrap().provider, "implementation");
    assert_eq!(
        *c.calls.borrow(),
        vec![
            ("resolver".into(), Some(d), Some(7), 1048576),
            ("selected".into(), Some(d), Some(7), 1048576)
        ]
    );
    let b = b.with_limit(2097152).unwrap();
    assert_eq!(c.calls.borrow().last().unwrap().1, Some(d));
    let later = d + Duration::from_secs(2);
    let fresh = b.with_waiting(Some(later), Some(9)).unwrap();
    assert_eq!(fresh.endpoint(), "selected");
    assert_eq!(
        fresh.reference().unwrap().contract,
        b.reference().unwrap().contract
    );
    assert_eq!(
        c.calls.borrow().last().unwrap(),
        &("selected".into(), Some(later), Some(9), 2097152)
    );
    let restored = Binding::restore(c.clone(), fresh.endpoint(), Some(d), None, 2097152).unwrap();
    assert!(restored.reference().is_none());
    assert_eq!(restored.endpoint(), "selected");
}
/// The shared restore case: an app saves the reference of its job binding,
/// restarts, and binds the same provider again through the connector
/// resolution would use, without asking the resolver; a saved reference this
/// connector cannot use, or that is malformed, connects nowhere.
#[test]
fn a_restarted_app_restores_its_binding_and_an_unusable_reference_is_refused() {
    let saved = reference();
    let c = connector(None, "unavailable");
    let restored = Machine::with_connector("resolver", c.clone())
        .restore_binding(&saved.contract, saved.clone())
        .unwrap();
    assert_eq!(restored.reference(), Some(&saved));
    assert_eq!(restored.endpoint(), "selected");
    assert_eq!(c.calls.borrow().len(), 1);
    assert_eq!(c.calls.borrow()[0].0, "selected");
    let refused: Vec<fn(&mut wire::ServiceReference)> = vec![
        |r| r.transport = "unknown".into(),
        |r| r.scope = wire::Scope::Local,
        |r| r.provider.clear(),
        |r| r.endpoint = "bad\0endpoint".into(),
        |r| r.capability.clear(),
        |r| r.contract = "abstraction.job/operations@1".into(),
    ];
    for mutate in refused {
        let mut r = saved.clone();
        mutate(&mut r);
        let c = connector(None, "unavailable");
        assert!(Machine::with_connector("resolver", c.clone())
            .restore_binding(&saved.contract, r)
            .is_err());
        assert!(c.calls.borrow().is_empty());
    }
}
#[test]
fn malformed_reference_never_connects_selected_endpoint() {
    let mutations: Vec<fn(&mut wire::ServiceReference)> = vec![
        |r| r.provider.clear(),
        |r| r.contract = "wrong".into(),
        |r| r.capability = "wrong".into(),
        |r| r.endpoint.clear(),
        |r| r.endpoint = "bad\0endpoint".into(),
        |r| r.guarantees.clear(),
        |r| r.guarantees.push("required".into()),
        |r| r.scope = wire::Scope::Local,
        |r| r.transport = "unknown".into(),
    ];
    for mutate in mutations {
        let mut r = reference();
        mutate(&mut r);
        let c = connector(Some(r), "resolved");
        assert!(Machine::with_connector("resolver", c.clone())
            .resolve_service(
                "abstraction.job/acceptance@1",
                vec!["required".into()],
                wire::Scope::Remote
            )
            .is_err());
        assert_eq!(c.calls.borrow().len(), 1);
    }
    for (r, status) in [(Some(reference()), "unavailable"), (None, "resolved")] {
        let c = connector(r, status);
        assert!(Machine::with_connector("resolver", c.clone())
            .resolve_service("abstraction.job/acceptance@1", vec![], wire::Scope::Remote)
            .is_err());
        assert_eq!(c.calls.borrow().len(), 1);
    }
}
#[test]
fn invalid_requirements_do_not_connect() {
    let c = connector(None, "unavailable");
    let m = Machine::with_connector("resolver", c.clone());
    assert!(matches!(
        m.resolve_service("job", vec!["".into()], wire::Scope::Local),
        Err(Error::InvalidRequirements)
    ));
    assert!(matches!(
        m.resolve_service("", vec![], wire::Scope::Any),
        Err(Error::InvalidRequirements)
    ));
    assert!(c.calls.borrow().is_empty());
}

struct FixtureCaller {
    configured_budget: Duration,
    cancellation: u8,
}

#[test]
fn configured_budget_and_scoped_composite_waiting() {
    let caller = FixtureCaller {
        configured_budget: Duration::from_secs(1),
        cancellation: 7,
    };
    let c = connector(Some(reference()), "resolved");
    let b = Machine::with_connector("resolver", c.clone())
        .with_cancellation(caller.cancellation)
        .resolve_service("abstraction.job/acceptance@1", vec![], wire::Scope::Remote)
        .unwrap();
    let b = b.with_call_budget(caller.configured_budget);
    let created = c.calls.borrow().last().unwrap().1;
    b.exchange_frame(b"first").unwrap();
    let first = c.calls.borrow().last().unwrap().1;
    assert!(first > created, "configured call must start a fresh budget");
    b.exchange_frame(b"second").unwrap();
    assert!(c.calls.borrow().last().unwrap().1 > first);
    let scoped = b.call_scope().unwrap();
    let budget = c.calls.borrow().last().unwrap().clone();
    assert_eq!(budget.2, Some(caller.cancellation));
    assert_eq!(scoped.reference().unwrap().provider, "implementation");
    let count = c.calls.borrow().len();
    scoped.exchange_frame(b"chunk1").unwrap();
    scoped.clone().exchange_frame(b"chunk2").unwrap();
    assert_eq!(
        c.calls.borrow().len(),
        count,
        "scoped calls cannot renew waiting"
    );
    let explicit = Instant::now() - Duration::from_secs(1);
    let expired = b.with_waiting(Some(explicit), Some(9)).unwrap();
    expired
        .call_scope()
        .unwrap()
        .exchange_frame(b"expired")
        .unwrap();
    assert_eq!(c.calls.borrow().last().unwrap().1, Some(explicit));
    assert_eq!(c.calls.borrow().last().unwrap().2, Some(9));
}

#[test]
fn bounded_call_keeps_waiting_and_selected_binding() {
    let c = connector(Some(reference()), "resolved");
    let retained = Instant::now() + Duration::from_secs(2);
    let binding = Machine::with_connector("resolver", c.clone()).with_deadline(retained)
        .with_cancellation(7).resolve_service("abstraction.job/acceptance@1", vec![], wire::Scope::Remote)
        .unwrap().with_limit(2097152).unwrap();
    for candidate in [retained - Duration::from_secs(1), retained + Duration::from_secs(20)] {
        let call = binding.with_call_deadline(candidate).unwrap();
        assert_eq!(call.endpoint(), binding.endpoint());
        assert_eq!(call.reference().unwrap().provider, binding.reference().unwrap().provider);
        assert_eq!(c.calls.borrow().last().unwrap(), &("selected".into(), Some(retained.min(candidate)), Some(7), 2097152));
    }
    let replaced = binding.with_waiting(None, Some(9)).unwrap();
    let candidate = Instant::now() + Duration::from_secs(30);
    replaced.with_call_deadline(candidate).unwrap();
    assert_eq!(c.calls.borrow().last().unwrap().1, Some(candidate));
    assert_eq!(c.calls.borrow().last().unwrap().2, Some(9));
}

#[test]
fn caller_budget_reaches_resolver_and_selected_transport() {
    let caller = FixtureCaller {
        configured_budget: Duration::from_secs(8),
        cancellation: 7,
    };
    let caller_limit = Duration::from_secs(3);
    // Sample immediately after each recorded exchange. Allow up to one
    // second for the fixture to be scheduled between samples under load.
    let measurement_margin = Duration::from_secs(1);
    let c = connector(Some(reference()), "resolved");
    let binding = Machine::with_connector("resolver", c.clone())
        .with_cancellation(caller.cancellation)
        .resolve_service("abstraction.job/acceptance@1", vec![], wire::Scope::Remote)
        .unwrap();
    binding.exchange_frame(b"without budget").unwrap();
    assert_eq!(&*c.calls.borrow(), &[
        ("resolver".into(), None, Some(caller.cancellation), DEFAULT_MAX_FRAME),
        ("selected".into(), None, Some(caller.cancellation), DEFAULT_MAX_FRAME),
        ("selected".into(), None, Some(caller.cancellation), DEFAULT_MAX_FRAME),
    ]);
    let scoped = binding.call_scope().unwrap();
    scoped.exchange_frame(b"scoped without budget").unwrap();
    assert_eq!(c.calls.borrow().last().unwrap().1, None);

    let configured = binding.with_call_budget(caller.configured_budget);
    let before = Instant::now();
    configured.exchange_frame(b"configured").unwrap();
    let deadline = c.calls.borrow().last().unwrap().1.expect("configured deadline");
    assert!(deadline > before + (caller.configured_budget - measurement_margin));
    assert!(deadline <= Instant::now() + caller.configured_budget);

    let deadline = Instant::now() + caller_limit;
    let fixed = configured.with_waiting(Some(deadline), Some(caller.cancellation)).unwrap();
    fixed.exchange_frame(b"caller deadline").unwrap();
    assert_eq!(c.calls.borrow().last().unwrap().1, Some(deadline));
    let remaining = deadline.saturating_duration_since(Instant::now());
    assert!(caller_limit - measurement_margin < remaining && remaining <= caller_limit);

    let cleared = configured.with_call_budget(Duration::ZERO);
    cleared.exchange_frame(b"zero limit").unwrap();
    assert_eq!(c.calls.borrow().last().unwrap().1, None);
}

#[test]
fn unbudgeted_scope_reuses_the_eager_connector_transport() {
    type Opened = Vec<(Option<Instant>, Option<u8>)>;

    #[derive(Clone, Default)]
    struct Eager(Rc<RefCell<Opened>>);

    #[derive(Clone)]
    struct Connection(u8);

    impl FrameTransport for Connection {
        type Error = ();
        fn write_frame(&self, _: &[u8]) -> Result<(), ()> { Ok(()) }
        fn exchange_frame(&self, _: &[u8]) -> Result<Vec<u8>, ()> { Ok(vec![self.0]) }
    }

    impl Connector for Eager {
        type Transport = Connection;
        type Cancellation = u8;
        fn supports(&self, _: wire::Scope, _: &str) -> bool { true }
        fn connect(&self, _: &str, deadline: Option<Instant>, cancellation: Option<u8>, _: usize)
            -> Result<Connection, ()> {
            let mut opened = self.0.borrow_mut();
            opened.push((deadline, cancellation));
            Ok(Connection(u8::try_from(opened.len()).unwrap()))
        }
        fn runtime_endpoint(&self) -> Result<String, ()> { Err(()) }
    }

    let c = Eager::default();
    let binding = Binding::restore(c.clone(), "selected", None, Some(7), DEFAULT_MAX_FRAME).unwrap();
    let scope = binding.call_scope().unwrap();
    scope.write_frame(b"begin").unwrap();
    assert_eq!(scope.exchange_frame(b"read").unwrap(), vec![2]);
    assert_eq!(scope.clone().exchange_frame_timed(b"end", b"", b"").unwrap(), vec![2]);
    assert_eq!(*c.0.borrow(), vec![(None, Some(7)); 2]);
}

/// A transport failure with a message, so `source()` has something to show.
#[derive(Debug, PartialEq)]
struct Down(&'static str);
impl std::fmt::Display for Down {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.0)
    }
}
impl std::error::Error for Down {}

/// A connector whose installed runtime, listener and cancellation are chosen by the test.
#[derive(Clone)]
struct Scripted {
    installed: Option<&'static str>,
    listening: bool,
    cancelled: bool,
    reply: Rc<Vec<u8>>,
    /// A supported operating system unless a case names another.
    platform: &'static str,
}
impl Scripted {
    fn answering(reply: Vec<u8>) -> Self {
        Scripted {
            installed: Some("installed-pipe"),
            listening: true,
            cancelled: false,
            reply: Rc::new(reply),
            platform: "linux",
        }
    }
}
impl FrameTransport for Scripted {
    type Error = Down;
    fn write_frame(&self, _: &[u8]) -> Result<(), Down> {
        Ok(())
    }
    fn exchange_frame(&self, _: &[u8]) -> Result<Vec<u8>, Down> {
        if self.cancelled {
            return Err(Down("cancelled"));
        }
        if !self.listening {
            return Err(Down("nobody listens"));
        }
        Ok((*self.reply).clone())
    }
}
impl Connector for Scripted {
    type Transport = Self;
    type Cancellation = ();
    fn supports(&self, s: wire::Scope, t: &str) -> bool {
        s == wire::Scope::Local && t == "oa-framed-local@1"
    }
    fn connect(&self, _: &str, _: Option<Instant>, _: Option<()>, _: usize) -> Result<Self, Down> {
        Ok(self.clone())
    }
    fn runtime_endpoint(&self) -> Result<String, Down> {
        self.installed
            .map(String::from)
            .ok_or(Down("no runtime installed"))
    }
    fn is_cancellation(&self, error: &Down) -> bool {
        error.0 == "cancelled"
    }
    fn platform(&self) -> &str {
        self.platform
    }
}
fn resolution_error(
    result: Result<Binding<Scripted>, Error<Down>>,
) -> (ResolutionError<Down>, String, Option<String>) {
    let error = match result {
        Err(error) => error,
        Ok(_) => panic!("resolution produced a service"),
    };
    let message = error.to_string();
    let source = std::error::Error::source(&error).map(|e| e.to_string());
    match error {
        Error::Resolution(r) => (r, message, source),
        other => panic!("want Error::Resolution, got {other:?}"),
    }
}
const SINK: &str = "abstraction.logging/sink@1";

#[test]
fn unsupported_platform_names_itself_before_selection() {
    assert_eq!(unsupported_platform("android"), Some("android"));
    assert_eq!(unsupported_platform("macos"), None);
    assert_eq!(unsupported_platform("linux"), None);
    assert_eq!(unsupported_platform("windows"), None);
    let android = Scripted {
        installed: None,
        platform: "android",
        ..Scripted::answering(vec![])
    };
    let (r, message, source) = resolution_error(
        Machine::installed_with_connector(android.clone()).resolve_service(SINK, vec![], wire::Scope::Any),
    );
    assert_eq!(r.failure, ResolutionFailure::RuntimeUnavailable);
    assert_eq!(r.failure.status(), RUNTIME_UNAVAILABLE);
    assert_eq!(r.platform, Some("android"));
    assert_eq!(r.looked_for, "the installed runtime");
    assert_eq!((r.cause, source), (None, None));
    assert_eq!(message, "service resolution: runtime_unavailable: abstraction.logging/sink@1 (capability abstraction.logging) at the installed runtime: no supported OpenAbstractions runtime exists for android");
    // An explicit endpoint is the application's own choice; platform does not refuse it.
    let unreachable = Scripted {
        listening: false,
        ..android
    };
    let (explicit, _, _) = resolution_error(
        Machine::with_connector("nobody", unreachable).resolve_service(SINK, vec![], wire::Scope::Any),
    );
    assert_eq!(explicit.platform, None);
}

#[test]
fn no_runtime_installed_is_a_resolution_error() {
    let absent = Scripted {
        installed: None,
        ..Scripted::answering(vec![])
    };
    let (r, message, source) = resolution_error(
        Machine::installed_with_connector(absent).resolve_service(SINK, vec![], wire::Scope::Any),
    );
    assert_eq!(r.failure, ResolutionFailure::RuntimeUnavailable);
    assert_eq!(
        (
            r.capability.as_str(),
            r.contract.as_str(),
            r.looked_for.as_str()
        ),
        ("abstraction.logging", SINK, "the installed runtime")
    );
    assert_eq!(r.cause, Some(Down("no runtime installed")));
    assert_eq!(source.as_deref(), Some("no runtime installed"));
    assert_eq!(message, "service resolution: runtime_unavailable: abstraction.logging/sink@1 (capability abstraction.logging) at the installed runtime");
}

#[test]
fn explicit_endpoint_nobody_listens_on_is_a_resolution_error() {
    let silent = Scripted {
        listening: false,
        ..Scripted::answering(vec![])
    };
    let (r, _, source) = resolution_error(
        Machine::with_connector("absent-pipe", silent.clone()).resolve_service(SINK, vec![], wire::Scope::Any),
    );
    assert_eq!(r.failure, ResolutionFailure::RuntimeUnavailable);
    assert_eq!(r.looked_for, "the explicit endpoint absent-pipe");
    assert_eq!(source.as_deref(), Some("nobody listens"));
    let (r, _, _) = resolution_error(Machine::installed_with_connector(silent).resolve_service(
        SINK,
        vec![],
        wire::Scope::Any,
    ));
    assert_eq!(
        (r.failure.status(), r.looked_for.as_str()),
        (
            RUNTIME_UNAVAILABLE,
            "the installed runtime at installed-pipe"
        )
    );
}

#[test]
fn runtime_without_the_service_is_the_resolvers_refusal() {
    let empty = Scripted::answering(reply_frame(None, "unavailable"));
    let (r, _, source) = resolution_error(
        Machine::with_connector("resolver", empty).resolve_service(SINK, vec![], wire::Scope::Any),
    );
    assert_eq!(
        r.failure,
        ResolutionFailure::Refused(wire::ResolutionStatus::Unavailable)
    );
    assert_eq!(r.failure.status(), "unavailable");
    assert!(r.cause.is_none() && source.is_none());
    let mut local = reference();
    local.capability = "abstraction.logging".into();
    local.contract = SINK.into();
    local.guarantees.clear();
    local.transport = "https".into();
    let (r, message, _) = resolution_error(
        Machine::with_connector(
            "resolver",
            Scripted::answering(reply_frame(Some(local.clone()), "resolved")),
        )
        .resolve_service(SINK, vec![], wire::Scope::Any),
    );
    assert_eq!(
        r.failure,
        ResolutionFailure::UnsupportedTransport {
            scope: wire::Scope::Remote,
            transport: "https".into()
        }
    );
    assert!(
        message.ends_with(": remote reference over https"),
        "{message}"
    );
}

#[test]
fn success_is_unchanged() {
    let mut local = reference();
    local.capability = "abstraction.logging".into();
    local.contract = SINK.into();
    local.guarantees.clear();
    local.scope = wire::Scope::Local;
    local.transport = "oa-framed-local@1".into();
    let binding = Machine::installed_with_connector(Scripted::answering(reply_frame(
        Some(local),
        "resolved",
    )))
    .resolve_service(SINK, vec![], wire::Scope::Any)
    .unwrap();
    assert_eq!(binding.endpoint(), "selected");
}

#[test]
fn caller_cancellation_stays_a_transport_outcome() {
    let cancelled = Scripted {
        cancelled: true,
        ..Scripted::answering(vec![])
    };
    match Machine::with_connector("resolver", cancelled).resolve_service(SINK, vec![], wire::Scope::Any) {
        Err(Error::Call(wire::CallError::Transport(Down("cancelled")))) => {}
        Err(other) => panic!("cancellation became {other:?}"),
        Ok(_) => panic!("cancelled resolution produced a service"),
    }
}

/// A connector that records installed selection and the identity each step used.
#[derive(Clone)]
struct Selecting {
    identity: Option<&'static str>,
    refusal: Option<&'static str>,
    log: Rc<RefCell<Vec<String>>>,
    reply: Rc<Vec<u8>>,
}
impl Selecting {
    fn new(refusal: Option<&'static str>) -> Self {
        let mut local = reference();
        local.capability = "abstraction.logging".into();
        local.contract = SINK.into();
        local.guarantees.clear();
        local.scope = wire::Scope::Local;
        local.transport = "oa-framed-local@1".into();
        Selecting {
            identity: None,
            refusal,
            log: Rc::new(RefCell::new(vec![])),
            reply: Rc::new(reply_frame(Some(local), "resolved")),
        }
    }
    fn log(&self) -> Vec<String> {
        self.log.borrow().clone()
    }
}
impl FrameTransport for Selecting {
    type Error = Down;
    fn write_frame(&self, _: &[u8]) -> Result<(), Down> {
        Ok(())
    }
    fn exchange_frame(&self, _: &[u8]) -> Result<Vec<u8>, Down> {
        Ok((*self.reply).clone())
    }
}
impl Connector for Selecting {
    type Transport = Self;
    type Cancellation = ();
    fn supports(&self, s: wire::Scope, t: &str) -> bool {
        s == wire::Scope::Local && t == "oa-framed-local@1"
    }
    fn connect(&self, e: &str, _: Option<Instant>, _: Option<()>, _: usize) -> Result<Self, Down> {
        let as_whom = self.identity.unwrap_or("unverified");
        self.log
            .borrow_mut()
            .push(format!("connect {e} as {as_whom}"));
        Ok(self.clone())
    }
    fn runtime_endpoint(&self) -> Result<String, Down> {
        let as_whom = self.identity.unwrap_or("unverified");
        self.log.borrow_mut().push(format!("endpoint as {as_whom}"));
        Ok("installed-pipe".into())
    }
    fn select_installed(&self, _: Option<Instant>, _: Option<()>) -> Result<Self, Down> {
        self.log.borrow_mut().push("select".into());
        match self.refusal {
            Some(word) => Err(Down(word)),
            None => Ok(Selecting {
                identity: Some("installed-identity"),
                ..self.clone()
            }),
        }
    }
    fn is_cancellation(&self, error: &Down) -> bool {
        error.0 == "cancelled"
    }
}

#[test]
fn installed_resolution_verifies_the_selected_identity_on_every_connection() {
    let c = Selecting::new(None);
    let binding = Machine::installed_with_connector(c.clone())
        .resolve_service(SINK, vec![], wire::Scope::Any)
        .unwrap();
    binding.exchange_frame(b"call").unwrap();
    binding.call_scope().unwrap();
    assert_eq!(
        c.log(),
        [
            "select",
            "endpoint as installed-identity",
            "connect installed-pipe as installed-identity",
            "connect selected as installed-identity",
            "connect selected as installed-identity",
            "connect selected as installed-identity",
        ]
    );
    // An explicit endpoint is the application's choice and selects nothing.
    let explicit = Selecting::new(None);
    Machine::with_connector("resolver", explicit.clone())
        .resolve_service(SINK, vec![], wire::Scope::Any)
        .unwrap();
    assert_eq!(
        explicit.log(),
        [
            "connect resolver as unverified",
            "connect selected as unverified"
        ]
    );
}

#[test]
fn selection_refusal_contacts_nothing() {
    let c = Selecting::new(Some("no installation"));
    let (r, message, source) =
        match Machine::installed_with_connector(c.clone()).resolve_service(SINK, vec![], wire::Scope::Any) {
            Err(error) => {
                let message = error.to_string();
                let source = std::error::Error::source(&error).map(|e| e.to_string());
                match error {
                    Error::Resolution(r) => (r, message, source),
                    other => panic!("want Error::Resolution, got {other:?}"),
                }
            }
            Ok(_) => panic!("refused selection produced a service"),
        };
    assert_eq!(r.failure, ResolutionFailure::RuntimeUnavailable);
    assert_eq!(r.looked_for, "the installed runtime");
    assert_eq!(source.as_deref(), Some("no installation"));
    assert!(message.ends_with("at the installed runtime"), "{message}");
    assert_eq!(c.log(), ["select"]);
    let cancelled = Selecting::new(Some("cancelled"));
    match Machine::installed_with_connector(cancelled.clone()).resolve_service(SINK, vec![], wire::Scope::Any)
    {
        Err(Error::Transport(Down("cancelled"))) => {}
        Err(other) => panic!("cancellation became {other:?}"),
        Ok(_) => panic!("cancelled selection produced a service"),
    }
    assert_eq!(cancelled.log(), ["select"]);
}
#[test]
fn describe_endpoint_reads_the_description_through_the_connector() {
    let reply = "{\"version\":1,\"service\":\"abstraction.facade/endpoint@1\",\"method\":\"Describe\",\"ok\":true,\"payload\":{\"value\":{\"outcome\":\"described\",\"program\":\"fixture\",\"version\":\"1\",\"services\":[{\"contract\":\"abstraction.logging/sink@1\",\"readiness\":\"not_ready\",\"why\":\"journal:unreadable\",\"guarantees\":[],\"capabilities\":{}}]}}}";
    let c = Alternate {
        calls: Rc::new(RefCell::new(vec![])),
        reply: Rc::new(reply.as_bytes().to_vec()),
    };
    use wire::Endpoint;
    let binding = Binding::restore(c.clone(), "provider-endpoint", None, None, DEFAULT_MAX_FRAME).unwrap();
    let description = wire::EndpointClient::new(binding).describe().unwrap();
    assert_eq!(description.program, "fixture");
    assert_eq!(description.services.len(), 1);
    assert_eq!(description.services[0].contract, "abstraction.logging/sink@1");
    assert_eq!(description.services[0].why, "journal:unreadable");
    assert_eq!(c.calls.borrow()[0].0, "provider-endpoint");
}
#[test]
fn resolve_registry_binds_the_resolved_registry_endpoint() {
    let mut r = reference();
    r.capability = "abstraction.facade".into();
    r.contract = "abstraction.facade/registry@1".into();
    r.guarantees = vec![];
    let c = connector(Some(r), "resolved");
    let registry = Machine::with_connector("resolver", c.clone())
        .resolve_registry(vec![], wire::Scope::Remote)
        .unwrap();
    assert_eq!(registry.transport().endpoint(), "selected");
}

#[test]
fn registry_pinned_preserves_complete_metadata_and_old_closed_shape() {
    use wire::JsonRecord;
    let raw=br#"{"declaration":{"name":"fixture","program":"","arguments":[],"endpoint":"tls://fixture.invalid:443","transport":"oa-remote@1","contracts":["abstraction.inference/chat@1"],"activation":"remote","remote":{"server_name":"fixture.invalid","roots":"roots","certificate":"client","key":"key"}},"supported_extensions":[{"profile":"chat","key":"vendor/steps"}],"remote_server_key_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}"#;
    let value=wire::PinnedDeclaration::from_json(raw).unwrap();
    let again=wire::PinnedDeclaration::from_json(&value.to_json()).unwrap();
    assert_eq!(again.remote_server_key_sha256,"a".repeat(64));
    assert_eq!(again.supported_extensions.len(),1);
    assert_eq!(again.supported_extensions[0].key,"vendor/steps");
    assert_eq!(wire::DeclarationWithExtensions::from_json(raw).unwrap_err().word,"unknown_field");
}
