//! Installed shared-IPC connector for the transport-independent facade.
use abstraction_facade_service::Connector;
pub use abstraction_facade_service::wire::Scope;
pub use abstraction_ipc::{Cancellation, Error as TransportError, ServerExpectation};
use std::time::Instant;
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
        deadline: Instant,
        cancellation: Option<Cancellation>,
        max_frame: usize,
    ) -> Result<Self::Transport, TransportError> {
        let mut t = abstraction_ipc::FrameTransport::new(endpoint, abstraction_ipc::DEFAULT_CALL_BUDGET)?
            .with_deadline(deadline)
            .with_limit(max_frame)?;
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
        deadline: Instant,
        cancellation: Option<Cancellation>,
        max_frame: usize,
    ) -> Result<Self::Transport, TransportError> {
        Ok(self
            .connect(endpoint, deadline, cancellation, max_frame)?
            .with_sessions(true))
    }
    fn runtime_endpoint(&self) -> Result<String, TransportError> {
        abstraction_ipc::runtime_endpoint()
    }
    /// Selects the installed runtime through the shared native selector, the one
    /// the Go, C++ and Python defaults use. A connector already holding an
    /// explicit expectation keeps it.
    fn select_installed(
        &self,
        deadline: Instant,
        cancellation: Option<Cancellation>,
    ) -> Result<Self, TransportError> {
        if self.server.is_some() {
            return Ok(Self { server:self.server.clone(), selected_default:false });
        }
        abstraction_ipc::select_runtime(deadline, cancellation.as_ref()).map(|server| Self {
            server: Some(server), selected_default: true,
        })
    }
    fn activate_runtime(&self, endpoint: &str, cause: &TransportError, deadline: Instant,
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
    use std::time::Duration;
    #[test]
    fn explicit_and_reused_expectations_cannot_activate() {
        let expected=ServerExpectation {principal_kind:2,principal:"1000".into(),program:"/fixture/runtime".into()};
        let end=Instant::now()+Duration::from_secs(1);
        let cause=TransportError {status:abstraction_ipc::OPEN_IO_ERROR,transferred:0,message:"absent"};
        let explicit=NativeConnector::verified(expected.clone());
        assert!(!explicit.activate_runtime("resolver",&cause,end,None).unwrap());
        let reused=NativeConnector {server:Some(expected),selected_default:true}
            .select_installed(end,None).unwrap();
        assert!(!reused.selected_default);
        assert!(!reused.activate_runtime("resolver",&cause,end,None).unwrap());
    }
    #[test]
    fn partial_and_untrusted_failures_never_activate() {
        let connector=NativeConnector {server:Some(ServerExpectation {principal_kind:2,
            principal:"1000".into(),program:"/fixture/runtime".into()}),selected_default:true};
        for (status,transferred) in [(abstraction_ipc::IO_ERROR,0),(abstraction_ipc::IO_ERROR,1),
                                    (abstraction_ipc::DISCONNECTED,0),(abstraction_ipc::UNTRUSTED,0)] {
            let cause=TransportError {status,transferred,message:"terminal"};
            assert!(!connector.activate_runtime("resolver",&cause,Instant::now()+Duration::from_secs(1),None).unwrap());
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
        assert_eq!(connector.activate_runtime("resolver",&cause,Instant::now(),None)
            .unwrap_err().status,abstraction_ipc::TIMEOUT);
        assert!(!connector.activate_runtime("xpc:fixture",&cause,Instant::now(),None).unwrap());
        let cancellation=Cancellation::new().unwrap();
        cancellation.signal();
        assert_eq!(connector.activate_runtime("resolver",&cause,Instant::now()+Duration::from_secs(1),Some(cancellation))
            .unwrap_err().status,abstraction_ipc::CANCELLED);
    }
}
