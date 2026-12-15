//! Tests of the generated crate root (idl/gen/queued_rust.go).
use super::*;
struct Frames;
impl logging::FrameTransport for Frames {
    type Error = ();
    fn write_frame(&self, _: &[u8]) -> Result<(), ()> {
        Ok(())
    }
    fn exchange_frame(&self, _: &[u8]) -> Result<Vec<u8>, ()> {
        Ok(vec![])
    }
}
/// A transport failure with a message, so the resolution error has a source.
#[derive(Debug, PartialEq)]
struct Down(&'static str);
impl std::fmt::Display for Down {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(self.0)
    }
}
impl std::error::Error for Down {}

/// A machine with no OpenAbstractions runtime installed.
#[derive(Clone)]
struct NoRuntime;
impl abstraction_facade_service::FrameTransport for NoRuntime {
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
    fn supports(&self, scope: abstraction_facade_service::wire::Scope, transport: &str) -> bool {
        scope == "local" && transport == "oa-framed-local@1"
    }
    fn connect(
        &self,
        _: &str,
        _: Option<std::time::Instant>,
        _: Option<()>,
        _: usize,
    ) -> Result<Self, Down> {
        Err(Down("no runtime"))
    }
    fn runtime_endpoint(&self) -> Result<String, Down> {
        Err(Down("no runtime installed"))
    }
}

/// VISION.md 2026-09-16: an adopted capability with no runtime fails with the
/// facade's resolution error, visibly, and the application substitutes nothing.
/// "A logging seam that quietly writes to stderr instead is the same defect"
/// [LOG-S11]. `resolve_logging_sink` returns no sink, only the error.
#[test]
fn adopted_sink_with_no_runtime_is_the_resolution_error() {
    let machine = Machine::installed_with_connector(NoRuntime);
    let error = match machine.resolve_logging_sink(vec![], abstraction_facade_service::wire::Scope::Local) {
        Ok(_) => panic!("resolve_logging_sink produced a sink with no runtime"),
        Err(error) => error,
    };
    assert_eq!(
        error.to_string(),
        "service resolution: runtime_unavailable: abstraction.logging/sink@1 (capability abstraction.logging) at the installed runtime"
    );
    match error {
        Error::Resolution(r) => {
            assert_eq!(
                r.failure,
                abstraction_facade_service::ResolutionFailure::RuntimeUnavailable
            );
            assert_eq!(
                (r.capability.as_str(), r.contract.as_str()),
                ("abstraction.logging", "abstraction.logging/sink@1")
            );
            assert_eq!(r.cause, Some(Down("no runtime installed")));
        }
        other => panic!("want Error::Resolution, got {other:?}"),
    }
}

/// The asynchronous writer's sink resolves eagerly, so an absent runtime is
/// the resolution error and no writer exists to queue records [LOG-S11].
#[test]
fn resolved_sink_with_no_runtime_is_the_resolution_error() {
    let machine = Machine::installed_with_connector(NoRuntime);
    match ResolvedSink::resolve(
        machine,
        vec![],
        abstraction_facade_service::wire::Scope::Local,
    ) {
        Ok(_) => panic!("a resolved sink exists with no runtime"),
        Err(Error::Resolution(r)) => assert_eq!(r.failure.status(), "runtime_unavailable"),
        Err(other) => panic!("want Error::Resolution, got {other:?}"),
    }
}

#[test]
fn malformed_history_and_valid_end() {
    let mut page = logging::Page {
        outcome: logging::PageOutcome::Page,
        records: vec![],
        next: "cursor".into(),
        at_end: true,
    };
    assert!(validate_history::<Frames>(&page, "cursor", 1, 65536).is_ok());
    page.at_end = false;
    assert!(validate_history::<Frames>(&page, "cursor", 1, 65536).is_err());
    page.at_end = true;
    page.records.push(logging::Record {
        schema: 1,
        time: "2026-09-12T12:00:00.000000Z".into(),
        msg: "record".into(),
        ..Default::default()
    });
    assert!(validate_history::<Frames>(&page, "cursor", 1, 65536).is_err());
    page.next = "advanced".into();
    assert!(validate_history::<Frames>(&page, "cursor", 1, 65536).is_ok());
    assert!(validate_history::<Frames>(&page, "cursor", 1, 1).is_err());
    page.outcome = logging::PageOutcome::Gap;
    assert!(validate_history::<Frames>(&page, "cursor", 1, 65536).is_err());
    page.records.clear();
    page.next = "cursor".into();
    page.at_end = false;
    assert!(validate_history::<Frames>(&page, "cursor", 1, 65536).is_ok());
}
#[test]
fn observation_accepts_unsupported_only_as_a_refusal() {
    let mut page = logging::Page {
        outcome: logging::PageOutcome::Unsupported,
        records: vec![],
        next: "cursor".into(),
        at_end: false,
    };
    assert!(validate_observation::<Frames>(&page, "cursor", 16, 65536).is_ok());
    assert!(validate_history::<Frames>(&page, "cursor", 16, 65536).is_err());
    page.next = "moved".into();
    assert!(validate_observation::<Frames>(&page, "cursor", 16, 65536).is_err());
    page.outcome = logging::PageOutcome::Page;
    page.at_end = true;
    assert!(validate_observation::<Frames>(&page, "cursor", 16, 65536).is_ok());
}

/// A record the codec refuses, and a frame the native transport refused before
/// sending, are undeliverable; any other transport failure is retried [LOG-S12;
/// ruling 2026-11-24 generated-only 4(b)].
#[test]
fn refused_records_are_undeliverable_and_other_failures_retry() {
    let refused = delivery_error::<()>(logging::CallError::Refusal(logging::Refusal { word: "bad_string", offset: 0 }));
    assert_eq!(refused.class, "undeliverable");
    assert_eq!(delivery_error(logging::CallError::Transport(())).class, "write_failed");
    #[cfg(feature = "native")]
    {
        let frame = |status, transferred| {
            delivery_error(logging::CallError::Transport(abstraction_facade_native::TransportError {
                status,
                transferred,
                message: "outbound frame too large",
            }))
            .class
        };
        assert_eq!(frame(abstraction_ipc::INVALID_ARGUMENT, 0), "undeliverable");
        assert_eq!(frame(abstraction_ipc::TOO_LARGE, 0), "undeliverable");
        assert_eq!(frame(abstraction_ipc::INVALID_ARGUMENT, 5), "write_failed");
        assert_eq!(frame(abstraction_ipc::IO_ERROR, 0), "write_failed");
    }
}
