//! Fixed provider binding. Transport errors leave acceptance unknown; no retry is issued.
pub use abstraction_job_api as wire;
use std::{
    io::Write,
    sync::{Arc, Mutex},
};
use wire::{JobInventory, JobOperator, OperationControl, RecoverableAcceptance};
#[derive(Debug)]
pub enum Error<E> {
    Call(wire::CallError<E>),
    Transport(E),
    Invalid(&'static str),
    Outcome(String),
    Writer(std::io::Error),
}
#[derive(Debug)]
pub struct CopyError<E> {
    pub confirmed: u64,
    pub cause: Error<E>,
}
fn distinct(values: &[String]) -> bool {
    values
        .iter()
        .enumerate()
        .all(|(i, v)| !v.is_empty() && !values[..i].contains(v))
}

fn require<E>(ok: bool, reason: &'static str) -> Result<(), Error<E>> {
    if ok {
        Ok(())
    } else {
        Err(Error::Invalid(reason))
    }
}
fn id(v: &wire::RequestIdentity) -> wire::RequestIdentity {
    wire::RequestIdentity {
        key: v.key.clone(),
        history_epoch: v.history_epoch.clone(),
        attempt: v.attempt,
    }
}
fn identity<E>(v: &wire::RequestIdentity) -> Result<(), Error<E>> {
    require(
        !v.key.is_empty() && !v.history_epoch.is_empty() && v.attempt >= 0,
        "request identity",
    )
}
#[derive(Clone)]
pub struct Jobs<T> {
    transport: T,
    owner: Arc<Mutex<String>>,
    required: Vec<String>,
}
impl<T: wire::FrameTransport + Clone> Jobs<T> {
    pub fn new(
        transport: T,
        expected_owner: String,
        required: Vec<String>,
    ) -> Result<Self, Error<T::Error>> {
        require(distinct(&required), "required guarantees")?;
        Ok(Self {
            transport,
            owner: Arc::new(Mutex::new(expected_owner)),
            required,
        })
    }
    pub fn owner(&self) -> String {
        self.owner.lock().unwrap().clone()
    }
    fn pin(&self, owner: &str) -> Result<(), Error<T::Error>> {
        let mut current = self.owner.lock().unwrap();
        require(
            !owner.is_empty() && (current.is_empty() || *current == owner),
            "logical owner",
        )?;
        *current = owner.into();
        Ok(())
    }
    fn receipt(
        &self,
        r: &wire::Receipt,
        wanted: &wire::RequestIdentity,
        required: &[String],
    ) -> Result<(), Error<T::Error>> {
        identity(wanted)?;
        require(
            r.identity.key == wanted.key
                && r.identity.history_epoch == wanted.history_epoch
                && r.identity.attempt == wanted.attempt
                && !r.operation_id.is_empty()
                && !r.logical_owner.is_empty()
                && r.history_retention_ms > 0
                && distinct(&r.accepted_guarantees)
                && required.iter().all(|g| r.accepted_guarantees.contains(g)),
            "receipt",
        )
    }
    fn acceptance(
        &self,
        r: wire::AcceptanceResult,
        wanted: &wire::RequestIdentity,
        required: &[String],
    ) -> Result<wire::AcceptanceResult, Error<T::Error>> {
        if r.outcome == "accepted" {
            let receipt = r
                .receipt
                .as_ref()
                .ok_or(Error::Invalid("missing receipt"))?;
            self.receipt(receipt, wanted, required)?;
            self.pin(&receipt.logical_owner)?;
        } else {
            require(
                matches!(
                    r.outcome.as_str(),
                    "definitely_not_accepted"
                        | "unknown"
                        | "key_conflict"
                        | "forbidden"
                        | "invalid"
                        | "unavailable"
                ) && r.receipt.is_none(),
                "acceptance outcome",
            )?;
        }
        Ok(r)
    }
    pub fn history_window(&self) -> Result<wire::HistoryWindow, Error<T::Error>> {
        let r = wire::RecoverableAcceptanceClient::new(self.transport.clone())
            .get_history_window()
            .map_err(Error::Call)?;
        require(
            !r.history_epoch.is_empty() && r.minimum_retention_ms > 0 && r.result_retention_ms >= 0,
            "history window",
        )?;
        self.pin(&r.logical_owner)?;
        Ok(r)
    }
    fn outgoing(
        &self,
        mut submission: wire::Submission,
    ) -> Result<wire::Submission, Error<T::Error>> {
        identity(&submission.identity)?;
        require(
            !submission.kind.is_empty() && distinct(&submission.required_guarantees),
            "submission",
        )?;
        for g in &self.required {
            if !submission.required_guarantees.contains(g) {
                submission.required_guarantees.push(g.clone());
            }
        }
        Ok(submission)
    }
    pub fn submit(
        &self,
        submission: wire::Submission,
    ) -> Result<wire::AcceptanceResult, Error<T::Error>> {
        let submission = self.outgoing(submission)?;
        let wanted = id(&submission.identity);
        let required = submission.required_guarantees.clone();
        let r = wire::RecoverableAcceptanceClient::new(self.transport.clone())
            .submit(submission)
            .map_err(Error::Call)?;
        self.acceptance(r, &wanted, &required)
    }
    /// Submits with the record extensions the kind declares settable at
    /// submission, such as a download's schedule (abstraction-job JOB-A20). A
    /// request without extensions is a `submit`. A provider older than
    /// SubmitWithExtensions answers unknown_method and journals nothing; the
    /// same submission then goes once to Submit under the same identity, and
    /// the kind reads its defaults.
    pub fn submit_with_extensions(
        &self,
        request: wire::SubmissionWithExtensions,
    ) -> Result<wire::AcceptanceResult, Error<T::Error>> {
        if request.extensions.is_empty() {
            return self.submit(request.submission);
        }
        let submission = self.outgoing(request.submission)?;
        let wanted = id(&submission.identity);
        let required = submission.required_guarantees.clone();
        let client = wire::RecoverableAcceptanceClient::new(self.transport.clone());
        let r = match client.submit_with_extensions(wire::SubmissionWithExtensions {
            submission: submission.clone(),
            extensions: request.extensions,
        }) {
            Err(wire::CallError::Service(e)) if e.code == "unknown_method" => {
                client.submit(submission)
            }
            other => other,
        }
        .map_err(Error::Call)?;
        self.acceptance(r, &wanted, &required)
    }
    pub fn reconcile(
        &self,
        wanted: &wire::RequestIdentity,
    ) -> Result<wire::AcceptanceResult, Error<T::Error>> {
        identity(wanted)?;
        let r = wire::RecoverableAcceptanceClient::new(self.transport.clone())
            .reconcile(id(wanted))
            .map_err(Error::Call)?;
        self.acceptance(r, wanted, &self.required)
    }
    pub fn cancel_work(
        &self,
        wanted: &wire::RequestIdentity,
    ) -> Result<wire::CancellationResult, Error<T::Error>> {
        identity(wanted)?;
        wire::RecoverableAcceptanceClient::new(self.transport.clone())
            .cancel_work(id(wanted))
            .map_err(Error::Call)
    }
    fn snapshot(
        &self,
        s: &wire::OperationSnapshot,
        wanted: &wire::RequestIdentity,
        required: &[String],
    ) -> Result<(), Error<T::Error>> {
        require(
            matches!(
                s.state.as_str(),
                "pending" | "running" | "transferred" | "complete" | "failed" | "cancelled"
            ) && s.progress.done >= 0
                && s.progress.total >= 0
                && s.failure.as_ref().is_none_or(|f| {
                    matches!(
                        f.classification.as_str(),
                        "retryable" | "permanent" | "unknown"
                    )
                })
                // JOB-A8: a permanent failure belongs to failed work.
                && s
                    .failure
                    .as_ref()
                    .is_none_or(|f| f.classification != "permanent" || s.state == "failed"),
            "observation",
        )?;
        self.receipt(&s.receipt, wanted, required)
    }
    pub fn observe(
        &self,
        wanted: &wire::RequestIdentity,
    ) -> Result<wire::ObservationResult, Error<T::Error>> {
        identity(wanted)?;
        let r = wire::OperationControlClient::new(self.transport.clone())
            .observe_work(id(wanted))
            .map_err(Error::Call)?;
        if r.outcome == "observed" {
            let s = r
                .snapshot
                .as_ref()
                .ok_or(Error::Invalid("missing snapshot"))?;
            self.snapshot(s, wanted, &self.required)?;
            self.pin(&s.receipt.logical_owner)?;
        } else {
            require(
                matches!(
                    r.outcome.as_str(),
                    "unknown" | "forbidden" | "invalid" | "definitely_not_accepted" | "unavailable"
                ) && r.snapshot.is_none(),
                "observation outcome",
            )?;
        }
        Ok(r)
    }
    /// One bounded follow of the work (`job` false, JOB-N2) or of the job's
    /// own state (`job` true, JOB-N3) through `transport`. An earlier
    /// operations@1 provider's unknown_method reads unsupported.
    fn follow(
        &self,
        transport: T,
        job: bool,
        wanted: &wire::RequestIdentity,
        after: &str,
        wait_ms: i64,
    ) -> Result<wire::WorkObservation, Error<T::Error>> {
        identity(wanted)?;
        let client = wire::OperationControlClient::new(transport);
        let answer = if job {
            client.follow_job(id(wanted), after.into(), wait_ms)
        } else {
            client.follow_work(id(wanted), after.into(), wait_ms)
        };
        let r = match answer {
            Err(wire::CallError::Service(e)) if e.code == "unknown_method" => {
                return Ok(wire::WorkObservation {
                    outcome: wire::WorkObservationOutcome::Unsupported,
                    next: String::new(),
                    snapshot: None,
                    mechanism: wire::WorkObservationMechanism::Polled,
                })
            }
            other => other.map_err(Error::Call)?,
        };
        use wire::WorkObservationOutcome as O;
        let consistent = match r.outcome {
            O::Changed => r.snapshot.is_some() && !r.next.is_empty() && r.next != after,
            O::Unchanged | O::Gap => r.snapshot.is_none() && !after.is_empty() && r.next == after,
            _ => r.snapshot.is_none() && r.next.is_empty(),
        };
        require(consistent, "work observation")?;
        if let Some(s) = &r.snapshot {
            self.snapshot(s, wanted, &self.required)?;
            self.pin(&s.receipt.logical_owner)?;
        }
        Ok(r)
    }
    pub fn read_result(
        &self,
        wanted: &wire::RequestIdentity,
        offset: i64,
        max_bytes: i64,
    ) -> Result<wire::ResultRead, Error<T::Error>> {
        identity(wanted)?;
        require(
            offset >= 0 && (1..=65536).contains(&max_bytes),
            "result range",
        )?;
        let r = wire::OperationControlClient::new(self.transport.clone())
            .read_result(id(wanted), offset, max_bytes)
            .map_err(Error::Call)?;
        if r.outcome == "data" {
            let c = r.chunk.as_ref().ok_or(Error::Invalid("missing chunk"))?;
            require(c.offset == offset && c.total >= offset, "chunk range")?;
            let n = c.data.len() as i64;
            require(
                n <= max_bytes
                    && n <= c.total - offset
                    && c.eof == (n == c.total - offset)
                    && (n > 0 || c.eof),
                "chunk bounds",
            )?;
            self.receipt(&c.receipt, wanted, &self.required)?;
            self.pin(&c.receipt.logical_owner)?;
        } else {
            require(
                matches!(
                    r.outcome.as_str(),
                    "not_ready"
                        | "unavailable"
                        | "unsupported"
                        | "unknown"
                        | "forbidden"
                        | "invalid"
                ) && r.chunk.is_none(),
                "result outcome",
            )?;
        }
        Ok(r)
    }
    pub fn copy_result<W: Write>(
        &self,
        wanted: &wire::RequestIdentity,
        destination: &mut W,
    ) -> Result<u64, CopyError<T::Error>>
    where
        T: abstraction_facade_service::ScopedTransport,
    {
        let transport = self.transport.call_scope().map_err(|cause| CopyError {
            confirmed: 0,
            cause: Error::Transport(cause),
        })?;
        Jobs {
            transport,
            owner: self.owner.clone(),
            required: self.required.clone(),
        }
        .copy_scoped(wanted, destination)
    }
    fn copy_scoped<W: Write>(
        &self,
        wanted: &wire::RequestIdentity,
        destination: &mut W,
    ) -> Result<u64, CopyError<T::Error>> {
        let mut confirmed = 0u64;
        let mut saved = None;
        let result = (|| loop {
            let r = self.read_result(wanted, confirmed as i64, 65536)?;
            if r.outcome != "data" {
                return Err(Error::Outcome(r.outcome.to_string()));
            }
            let c = r.chunk.unwrap();
            let signature = (c.receipt.operation_id, c.total);
            if let Some(old) = &saved {
                require(*old == signature, "result changed")?;
            } else {
                saved = Some(signature);
            }
            let mut rest = c.data.as_slice();
            while !rest.is_empty() {
                match destination.write(rest) {
                    Ok(0) => return Err(Error::Writer(std::io::ErrorKind::WriteZero.into())),
                    Ok(n) if n <= rest.len() => {
                        confirmed += n as u64;
                        rest = &rest[n..];
                    }
                    Ok(_) => return Err(Error::Invalid("writer count")),
                    Err(e) => return Err(Error::Writer(e)),
                }
            }
            if c.eof {
                return Ok(confirmed);
            }
        })();
        result.map_err(|cause| CopyError { confirmed, cause })
    }
}
/// The bounds of an inventory observation (JOB-N4): after is at most 256
/// bytes and wait_ms 0..=30000.
fn observe_bounds<E>(after: &str, wait_ms: i64) -> Result<(), Error<E>> {
    require(
        after.len() <= 256 && (0..=30000).contains(&wait_ms),
        "inventory observation bounds",
    )
}
/// Holds an InventoryObservation to its outcome's cursor rule. An earlier
/// provider's unknown_method reads Error::Outcome("unsupported").
fn inventory_observation<E>(
    answer: Result<wire::InventoryObservation, wire::CallError<E>>,
    after: &str,
) -> Result<wire::InventoryObservation, Error<E>> {
    let o = match answer {
        Err(wire::CallError::Service(e)) if e.code == "unknown_method" => {
            return Err(Error::Outcome("unsupported".into()))
        }
        other => other.map_err(Error::Call)?,
    };
    use wire::InventoryObservationOutcome as O;
    let consistent = o.next.len() <= 256
        && match o.outcome {
            O::Changed => !o.next.is_empty() && o.next != after,
            O::Unchanged | O::Gap => !after.is_empty() && o.next == after,
            _ => o.next.is_empty(),
        };
    require(consistent, "inventory observation")?;
    Ok(o)
}
/// One bounded wait for a change ListAccountWork or ListAccountUnits would
/// answer differently (JOB-N4). The receiver bounds this wait. On changed the
/// caller lists again; on gap it restarts with an empty after.
pub fn observe_account_inventory<T: wire::FrameTransport>(
    operator: &wire::JobOperatorClient<T>,
    after: &str,
    wait_ms: i64,
) -> Result<wire::InventoryObservation, Error<T::Error>> {
    observe_bounds(after, wait_ms)?;
    inventory_observation(operator.observe_account_inventory(after.into(), wait_ms), after)
}

/// Inventory is a separate contract; older receipts need not carry new read guarantees.
pub struct Inventory<T>(pub(crate) Jobs<T>);
impl<T: wire::FrameTransport + Clone> Inventory<T> {
    pub fn new(transport: T, owner: String) -> Result<Self, Error<T::Error>> {
        Ok(Self(Jobs::new(transport, owner, vec![])?))
    }
    pub fn list(&self, cursor: &str, limit: i64) -> Result<wire::InventoryPage, Error<T::Error>> {
        require(
            cursor.len() <= 128 && (1..=64).contains(&limit),
            "inventory request",
        )?;
        let p = wire::JobInventoryClient::new(self.0.transport.clone())
            .list_work(cursor.into(), limit)
            .map_err(Error::Call)?;
        if p.outcome != "page" {
            require(
                matches!(
                    p.outcome.as_str(),
                    "gap" | "forbidden" | "invalid" | "unavailable"
                ) && p.snapshots.is_empty()
                    && p.next.is_empty()
                    && !p.complete,
                "inventory outcome",
            )?;
            return Ok(p);
        }
        require(
            p.snapshots.len() <= limit as usize
                && p.next.len() <= 128
                && if p.complete {
                    p.next.is_empty()
                } else {
                    !p.next.is_empty() && p.next != cursor
                },
            "inventory continuation",
        )?;
        let mut seen = std::collections::HashSet::new();
        let mut owner = None;
        for s in &p.snapshots {
            self.0.snapshot(s, &s.receipt.identity, &[])?;
            require(
                seen.insert(&s.receipt.operation_id)
                    && owner.is_none_or(|o| o == &s.receipt.logical_owner),
                "inventory receipts",
            )?;
            owner = Some(&s.receipt.logical_owner);
        }
        if let Some(o) = owner {
            self.0.pin(o)?;
        }
        Ok(p)
    }
}

impl<C: super::Connector> Jobs<super::Binding<C>> {
    /// Restore caller-retained binding using its trusted connector, without discovery.
    pub fn restore(
        connector: C,
        endpoint: &str,
        owner: String,
        required: Vec<String>,
        deadline: Option<std::time::Instant>,
        cancellation: Option<C::Cancellation>,
    ) -> Result<Self, Error<super::TransportError<C>>> {
        require(!owner.is_empty(), "retained owner")?;
        let binding = super::Binding::restore(
            connector,
            endpoint,
            deadline,
            cancellation,
            abstraction_facade_service::CLIENT_MAX_FRAME,
        )
        .map_err(|e| Error::Call(wire::CallError::Transport(e)))?;
        Self::new(binding, owner, required)
    }
    pub fn endpoint(&self) -> &str {
        self.transport.endpoint()
    }
    /// One bounded wait for a visible change of the work and its descendants
    /// (JOB-N2). An earlier provider reads unsupported.
    pub fn follow_work(
        &self,
        wanted: &wire::RequestIdentity,
        after: &str,
        wait_ms: i64,
    ) -> Result<wire::WorkObservation, Error<super::TransportError<C>>> {
        self.follow(self.transport.clone(), false, wanted, after, wait_ms)
    }
    /// FollowWork's form for the job's own state, lease owner and error
    /// (JOB-N3), with the same checks.
    pub fn follow_job(
        &self,
        wanted: &wire::RequestIdentity,
        after: &str,
        wait_ms: i64,
    ) -> Result<wire::WorkObservation, Error<super::TransportError<C>>> {
        self.follow(self.transport.clone(), true, wanted, after, wait_ms)
    }
    /// Fresh waiting policy through the shared binding; logical ownership stays pinned.
    pub fn with_waiting(
        &self,
        deadline: Option<std::time::Instant>,
        cancellation: Option<C::Cancellation>,
    ) -> Result<Self, Error<super::TransportError<C>>> {
        let binding = self
            .transport
            .with_waiting(deadline, cancellation)
            .map_err(|e| Error::Call(wire::CallError::Transport(e)))?;
        let mut result = Self::new(binding, self.owner(), self.required.clone())?;
        result.owner = self.owner.clone();
        Ok(result)
    }
}

/// Resolution, job and transport failures of the crate's typed resolvers.
#[derive(Debug)]
pub enum MachineError<E> {
    Resolution(abstraction_facade_service::Error<E>),
    Job(Error<E>),
    Transport(E),
}
impl<E: std::fmt::Debug> std::fmt::Display for MachineError<E> {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{self:?}")
    }
}
impl<E: std::fmt::Debug> std::error::Error for MachineError<E> {}

/// The client the crate's JobMachine resolvers return (idl/sdk_names.tsv):
/// every receipt carries the guarantees resolved with, unless the binding is
/// an inventory's.
pub fn bind<C: super::Connector>(
    machine: &super::Machine<C>,
    contract: &str,
    guarantees: Vec<String>,
    scope: abstraction_facade_service::wire::Scope,
    receipt_requirements: bool,
) -> Result<Jobs<super::Binding<C>>, MachineError<super::TransportError<C>>> {
    let binding = machine
        .resolve_service(contract, guarantees.clone(), scope)
        .map_err(MachineError::Resolution)?
        .with_limit(abstraction_facade_service::CLIENT_MAX_FRAME)
        .map_err(MachineError::Transport)?;
    Jobs::new(
        binding,
        String::new(),
        if receipt_requirements { guarantees } else { vec![] },
    )
    .map_err(MachineError::Job)
}

#[cfg(test)]
mod tests;

impl<E: std::fmt::Debug> std::fmt::Display for Error<E> {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(f, "{self:?}")
    }
}
impl<E: std::fmt::Debug> std::error::Error for Error<E> {}
impl<E: std::fmt::Debug> std::fmt::Display for CopyError<E> {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        write!(
            f,
            "after {} confirmed bytes: {}",
            self.confirmed, self.cause
        )
    }
}
impl<E: std::fmt::Debug> std::error::Error for CopyError<E> {}
impl<C: super::Connector> Inventory<super::Binding<C>> {
    pub fn endpoint(&self) -> &str {
        self.0.endpoint()
    }
    pub fn owner(&self) -> String {
        self.0.owner()
    }
    /// One bounded wait for a change ListWork would answer differently for
    /// this caller (JOB-N4), using the receiver's wait budget. On changed
    /// the caller lists again; on gap it restarts with
    /// an empty after. An earlier provider reads Error::Outcome("unsupported").
    pub fn observe(
        &self,
        after: &str,
        wait_ms: i64,
    ) -> Result<wire::InventoryObservation, Error<super::TransportError<C>>> {
        observe_bounds(after, wait_ms)?;
        let client = wire::JobInventoryClient::new(self.0.transport.clone());
        inventory_observation(client.observe_inventory(after.into(), wait_ms), after)
    }
    pub fn with_waiting(
        &self,
        deadline: Option<std::time::Instant>,
        cancellation: Option<C::Cancellation>,
    ) -> Result<Self, Error<super::TransportError<C>>> {
        Ok(Self(self.0.with_waiting(deadline, cancellation)?))
    }
}
