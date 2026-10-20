//! Installed shared-IPC connector for the transport-independent facade.
use abstraction_facade_service::Connector;
pub use abstraction_facade_service::wire::Scope;
pub use abstraction_ipc::{Cancellation, Error as TransportError, ServerExpectation};
use std::time::{Duration, Instant};
/// Connects through the shared C ABI. A connector holding a server expectation
/// verifies that identity on every connection before any byte is sent; the
/// default connector holds none and serves explicit endpoints unverified, as the
/// other languages' explicit endpoints do.
#[derive(Clone, Default)]
pub struct NativeConnector {
    server: Option<ServerExpectation>,
    selected_default: bool,
}
impl NativeConnector {
    /// A connector that requires `server` on every connection it opens.
    pub fn verified(server: ServerExpectation) -> Self {
        Self {
            server: Some(server),
            selected_default: false,
        }
    }
    /// The identity every connection must prove, when one is required.
    pub fn server(&self) -> Option<&ServerExpectation> {
        self.server.as_ref()
    }
}
impl Connector for NativeConnector {
    type Transport = abstraction_ipc::FrameTransport;
    type Cancellation = Cancellation;
    fn supports(&self, scope: abstraction_facade_service::wire::Scope, transport: &str) -> bool {
        matches!(scope, abstraction_facade_service::wire::Scope::Local | abstraction_facade_service::wire::Scope::Remote)
            && transport == "oa-framed-local@1"
    }
    fn connect(
        &self,
        endpoint: &str,
        deadline: Option<Instant>,
        cancellation: Option<Cancellation>,
        max_frame: usize,
    ) -> Result<Self::Transport, TransportError> {
        let mut t = abstraction_ipc::FrameTransport::new(endpoint, Duration::ZERO)?.with_limit(max_frame)?;
        if let Some(deadline) = deadline {
            t = t.with_deadline(deadline);
        }
        if let Some(server) = &self.server {
            t = t.with_server_expectation(server.clone())?;
        }
        if let Some(c) = cancellation {
            t = t.with_cancellation(c);
        }
        Ok(t)
    }
    /// The resolver endpoint serves sessions: its connection is kept for the
    /// next resolution by the shared library's pool.
    fn connect_resolver(
        &self,
        endpoint: &str,
        deadline: Option<Instant>,
        cancellation: Option<Cancellation>,
        max_frame: usize,
    ) -> Result<Self::Transport, TransportError> {
        self.connect(endpoint, deadline, cancellation, max_frame)
            .map(|transport| transport.with_sessions(true))
    }
    fn runtime_endpoint(&self) -> Result<String, TransportError> {
        abstraction_ipc::runtime_endpoint()
    }
    /// Selects the installed runtime through the shared native selector, the one
    /// the Go, C++ and Python defaults use. A connector already holding an
    /// explicit expectation keeps it.
    fn select_installed(
        &self,
        deadline: Option<Instant>,
        cancellation: Option<Cancellation>,
    ) -> Result<Self, TransportError> {
        if self.server.is_some() {
            return Ok(Self { server:self.server.clone(), selected_default:false });
        }
        abstraction_ipc::select_runtime(deadline, cancellation.as_ref()).map(|server| Self {
            server: Some(server), selected_default: true,
        })
    }
    fn activate_runtime(&self, endpoint: &str, cause: &TransportError, deadline: Option<Instant>,
                        cancellation: Option<Cancellation>) -> Result<bool, TransportError> {
        if !self.selected_default || cause.status != abstraction_ipc::OPEN_IO_ERROR
            || cfg!(target_os = "macos") || endpoint.starts_with("xpc:")
            || std::env::var_os("ABSTRACTION_RUNTIME_ENDPOINT").is_some_and(|v| !v.is_empty()) {
            return Ok(false);
        }
        let Some(server) = self.server.as_ref() else { return Ok(false); };
        use abstraction_ipc::ActivationOutcome;
        match abstraction_ipc::activate_runtime(server, deadline, cancellation.as_ref())? {
            ActivationOutcome::RequestCompleted | ActivationOutcome::EndpointPresent => Ok(true),
            outcome => Err(TransportError { status: abstraction_ipc::IO_ERROR, transferred: 0,
                message: if outcome == ActivationOutcome::UpgradeInProgress {
                    "runtime upgrade in progress"
                } else { "runtime activation refused" } }),
        }
    }
    fn is_cancellation(&self, error: &TransportError) -> bool {
        error.status == abstraction_ipc::CANCELLED
    }
}
pub type Machine = abstraction_facade_service::Machine<NativeConnector>;
/// Resolves through the installed runtime. Each resolution selects the
/// runtime's identity, reads its endpoint and verifies that identity on the
/// resolver and provider connections, so a missing, ambiguous or impostor
/// runtime is that resolution's `runtime_unavailable`.
pub fn discover() -> Machine {
    Machine::installed()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[cfg(target_os = "linux")]
    #[test]
    fn ordinary_and_resolver_connections_keep_their_raw_routes() {
        use std::{
            io::{ErrorKind, Read, Write},
            os::unix::net::UnixListener,
            thread,
            time::{SystemTime, UNIX_EPOCH},
        };

        const SESSION: u32 = 0x80000000;
        const REQUEST: &[u8] = b"\0raw\xff";
        const REPLY: &[u8] = b"ack";
        const BUDGET: Duration = abstraction_ipc::DEFAULT_CALL_BUDGET;
        const POLL: Duration = Duration::from_millis(5);

        let path = std::env::temp_dir().join(format!(
            "oa-raw-route-{}-{}",
            std::process::id(),
            SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos()
        ));
        let listener = UnixListener::bind(&path).unwrap();
        listener.set_nonblocking(true).unwrap();
        let end = Instant::now() + BUDGET;
        let worker = thread::spawn(move || {
            for expected_session in [0, SESSION] {
                let mut peer = loop {
                    match listener.accept() {
                        Ok((peer, _)) => break peer,
                        Err(error) if error.kind() == ErrorKind::WouldBlock => {
                            assert!(Instant::now() < end, "raw fixture accept deadline");
                            thread::sleep(POLL);
                        }
                        Err(error) => panic!("raw fixture accept: {error}"),
                    }
                };
                peer.set_read_timeout(Some(BUDGET)).unwrap();
                peer.set_write_timeout(Some(BUDGET)).unwrap();
                let mut header = [0; 4];
                peer.read_exact(&mut header).unwrap();
                assert_eq!(u32::from_be_bytes(header), expected_session | REQUEST.len() as u32);
                if expected_session == SESSION {
                    peer.write_all(&SESSION.to_be_bytes()).unwrap();
                }
                let mut request = [0; REQUEST.len()];
                peer.read_exact(&mut request).unwrap();
                assert_eq!(&request[..], REQUEST);
                peer.write_all(&(REPLY.len() as u32).to_be_bytes()).unwrap();
                peer.write_all(REPLY).unwrap();
            }
        });
        let endpoint = path.to_str().unwrap();
        let connector = NativeConnector::default();
        let ordinary = connector.connect(endpoint, Some(end), None, 512)
            .and_then(|transport| transport.exchange_frame(REQUEST));
        let resolver = connector.connect_resolver(endpoint, Some(end), None, 512)
            .and_then(|transport| transport.exchange_frame(REQUEST));
        let observed = worker.join();
        std::fs::remove_file(&path).unwrap();
        observed.unwrap();
        assert_eq!(ordinary.unwrap(), REPLY);
        assert_eq!(resolver.unwrap(), REPLY);
    }

    #[cfg(target_os = "linux")]
    #[test]
    fn generated_facade_describe_negotiates_only_with_timed_abi() {
        use abstraction_facade_service::wire::{Endpoint, EndpointClient, FrameTransport};
        use std::{
            cell::RefCell,
            io::{ErrorKind, Read, Write},
            os::unix::net::{UnixListener, UnixStream},
            path::Path,
            thread,
            time::{SystemTime, UNIX_EPOCH},
        };

        const REPLY: &[u8] = br#"{"version":1,"service":"abstraction.facade/endpoint@1","method":"Describe","ok":true,"payload":{"value":{"outcome":"described","program":"fixture","version":"1","services":[]}}}"#;
        const SESSION: u32 = 0x80000000;
        const HELLO: u32 = 0xBFFFFFFF;
        const ACCEPT: u32 = 0xA0000000;
        const LENGTH: u32 = 0x3FFFFFFF;
        const BUDGET: Duration = abstraction_ipc::DEFAULT_CALL_BUDGET;
        const POLL: Duration = Duration::from_millis(5);

        struct Plain(RefCell<Vec<u8>>);
        impl FrameTransport for Plain {
            type Error = ();
            fn write_frame(&self, _: &[u8]) -> Result<(), ()> { unreachable!() }
            fn exchange_frame(&self, frame: &[u8]) -> Result<Vec<u8>, ()> {
                *self.0.borrow_mut() = frame.to_vec();
                Ok(REPLY.to_vec())
            }
        }
        fn read_header(peer: &mut UnixStream) -> u32 {
            let mut raw = [0; 4];
            peer.read_exact(&mut raw).unwrap();
            u32::from_be_bytes(raw)
        }

        // The current CMake export guarantees the timed entry point. The
        // same fixture also runs against older static packages.
        let timed_prefix = option_env!("OA_IPC_PREFIX").is_some_and(|prefix| {
            let targets = Path::new(prefix).join("lib/cmake/abstraction_ipc/abstraction_ipcTargets.cmake");
            std::fs::read_to_string(targets).is_ok_and(|text| {
                text.contains(r#"INTERFACE_COMPILE_DEFINITIONS "ABSTRACTION_IPC_DETAIL_LINK_TIMED""#)
            })
        });
        let capture = EndpointClient::new(Plain(RefCell::new(Vec::new())));
        assert_eq!(capture.describe().unwrap().program, "fixture");
        let plain = capture.transport().0.borrow().clone();
        for capability in [false, true] {
            let path = std::env::temp_dir().join(format!("oa-describe-{}-{}",
                std::process::id(), SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_nanos()));
            let listener = UnixListener::bind(&path).unwrap();
            listener.set_nonblocking(true).unwrap();
            let end = Instant::now() + BUDGET;
            let worker = thread::spawn(move || {
                let mut peer = loop {
                    match listener.accept() {
                        Ok((peer, _)) => break peer,
                        Err(error) if error.kind() == ErrorKind::WouldBlock => {
                            assert!(Instant::now() < end, "typed call did not connect");
                            thread::sleep(POLL);
                        }
                        Err(error) => panic!("typed fixture accept: {error}"),
                    }
                };
                peer.set_read_timeout(Some(BUDGET)).unwrap();
                peer.set_write_timeout(Some(BUDGET)).unwrap();
                let opening = read_header(&mut peer);
                assert_eq!(opening == HELLO, timed_prefix);
                let header = if opening == HELLO {
                    let answer = ACCEPT | if capability { 1 } else { 0 };
                    peer.write_all(&answer.to_be_bytes()).unwrap();
                    read_header(&mut peer)
                } else {
                    opening
                };
                assert_eq!(header & SESSION != 0, timed_prefix);
                let length = (header & LENGTH) as usize;
                assert!(length <= 512);
                let mut request = vec![0; length];
                peer.read_exact(&mut request).unwrap();
                peer.write_all(&(REPLY.len() as u32).to_be_bytes()).unwrap();
                peer.write_all(REPLY).unwrap();
                (opening == HELLO, request)
            });
            let endpoint = path.to_str().unwrap();
            let machine = Machine::new(endpoint);
            let machine = if capability { machine.with_deadline(end) } else { machine };
            let described = machine.describe_endpoint(endpoint);
            let observed = worker.join();
            std::fs::remove_file(&path).unwrap();
            let (hello, request) = observed.unwrap();
            assert_eq!(described.unwrap().program, "fixture");
            assert_eq!(hello, timed_prefix);
            if capability && hello {
                let request = std::str::from_utf8(&request).unwrap();
                let (prefix, remainder) = request.rsplit_once(",\n  \"timeout_ms\": ").unwrap();
                assert_eq!(format!("{prefix}\n}}").as_bytes(), plain.as_slice());
                let remaining: u128 = remainder.strip_suffix("\n}").unwrap().parse().unwrap();
                assert!((1..=BUDGET.as_millis()).contains(&remaining));
            } else {
                assert_eq!(request, plain);
            }
        }
    }

    #[test]
    fn explicit_and_reused_expectations_cannot_activate() {
        let expected=ServerExpectation {principal_kind:2,principal:"1000".into(),program:"/fixture/runtime".into()};
        let end=Instant::now()+Duration::from_secs(1);
        let cause=TransportError {status:abstraction_ipc::OPEN_IO_ERROR,transferred:0,message:"absent"};
        let explicit=NativeConnector::verified(expected.clone());
        assert!(!explicit.activate_runtime("resolver",&cause,Some(end),None).unwrap());
        let reused=NativeConnector {server:Some(expected),selected_default:true}
            .select_installed(Some(end),None).unwrap();
        assert!(!reused.selected_default);
        assert!(!reused.activate_runtime("resolver",&cause,Some(end),None).unwrap());
    }
    #[test]
    fn partial_and_untrusted_failures_never_activate() {
        let connector=NativeConnector {server:Some(ServerExpectation {principal_kind:2,
            principal:"1000".into(),program:"/fixture/runtime".into()}),selected_default:true};
        for (status,transferred) in [(abstraction_ipc::IO_ERROR,0),(abstraction_ipc::IO_ERROR,1),
                                    (abstraction_ipc::DISCONNECTED,0),(abstraction_ipc::UNTRUSTED,0)] {
            let cause=TransportError {status,transferred,message:"terminal"};
            assert!(!connector.activate_runtime("resolver",&cause,Some(Instant::now()+Duration::from_secs(1)),None).unwrap());
        }
    }
    #[cfg(not(target_os = "macos"))]
    #[test]
    fn affirmative_open_failure_reaches_native_budget_validation() {
        let connector=NativeConnector {server:Some(ServerExpectation {principal_kind:if cfg!(windows) {1} else {2},
            principal:if cfg!(windows) {"S-1-5-21-1-2-3-1000".into()} else {"1000".into()},
            program:if cfg!(windows) {r"C:\fixture\runtime.exe".into()} else {"/fixture/runtime".into()}}),selected_default:true};
        let cause=TransportError {status:abstraction_ipc::OPEN_IO_ERROR,transferred:0,message:"initial open"};
        // Native activation refuses an expired budget before selection or effects.
        assert_eq!(connector.activate_runtime("resolver",&cause,Some(Instant::now()),None)
            .unwrap_err().status,abstraction_ipc::TIMEOUT);
        assert!(!connector.activate_runtime("xpc:fixture",&cause,Some(Instant::now()),None).unwrap());
        let cancellation=Cancellation::new().unwrap();
        cancellation.signal();
        for deadline in [None, Some(Instant::now() + Duration::from_secs(1))] {
            assert_eq!(connector.activate_runtime("resolver", &cause, deadline, Some(cancellation.clone())).unwrap_err().status, abstraction_ipc::CANCELLED);
        }
    }
}
