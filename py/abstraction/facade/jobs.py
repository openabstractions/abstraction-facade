"""Validated durable job binding. Transport cancellation changes waiting only."""
from concurrent.futures import ThreadPoolExecutor, wait
import threading
import time
from abstraction.ipc import Cancellation, FrameTransport, Library
from abstraction.ipc.constants import IPC_CLIENT_MAX_FRAME
import abstraction.job.acceptance as wire

def _unknown_method(error):
    return isinstance(error, wire.ServiceError) and error.code == "unknown_method"

class JobError(RuntimeError):
    def __init__(self, code, message):
        super().__init__(message)
        self.code = code

class ResultCopyError(RuntimeError):
    """confirmed bytes were written; cause retains the original typed failure."""
    def __init__(self, confirmed, cause):
        super().__init__(str(cause))
        self.confirmed, self.cause = confirmed, cause
        self.code = getattr(cause, "code", None)

def _require(condition, code, message):
    if not condition:
        raise JobError(code, message)

def _text(value):
    if not isinstance(value, str) or not value:
        return False
    try:
        value.encode("utf-8")
        return True
    except UnicodeError:
        return False

def _guarantees(values, code="invalid_submission"):
    values = tuple(values)
    _require(all(_text(g) for g in values) and len(set(values)) == len(values),
            code, "empty or duplicate guarantee")
    return values

def _identity(value):
    _require(isinstance(value, wire.RequestIdentity) and _text(value.key) and _text(value.history_epoch)
            and isinstance(value.attempt, int) and value.attempt >= 0,
            "invalid_submission", "explicit key and history epoch required")

class _Owner:
    def __init__(self, value):
        self.value, self.lock = value, threading.Lock()
    def _bind(self, value):
        with self.lock:
            _require(_text(value) and (not self.value or self.value == value),
                    "invalid_acceptance", "logical owner absent or changed")
            self.value = value

def restore_jobs(machine, endpoint, owner, *, required_guarantees=()):
    """Restore retained work after a restart through machine's runtime trust.

    machine is the abstraction.facade.client.Machine the work was resolved
    through. The saved endpoint is authenticated against the runtime the
    machine selects (its explicit server, else the installed runtime), and
    the machine's waiting policy applies. Go's Machine.RestoreJobs is the
    same call."""
    _require(_text(owner), "invalid_submission", "persisted logical owner required")
    if machine._library is None:
        from abstraction.facade.client import ResolutionError, RUNTIME_UNAVAILABLE
        raise ResolutionError(RUNTIME_UNAVAILABLE, "abstraction.job", "abstraction.job/acceptance@1",
                              "the installed runtime", platform=machine._platform)
    options = dict(machine._options)
    # Validate waiting arguments before computing a composite selection budget.
    FrameTransport(machine._library, endpoint, **options)
    server = machine._server
    if server is None:
        end = options["deadline"] if options["deadline"] is not None else time.monotonic() + options["timeout"]
        server = machine._library.select_runtime(**dict(options, deadline=end))
    return Jobs.restore(endpoint, owner, required_guarantees=required_guarantees, library=machine._library,
                        server=server, **options)

class Jobs(wire.RecoverableAcceptance, wire.OperationControlClient):
    def __init__(self, transport, *, required_guarantees=(), expected_owner="", _owner=None):
        _require(isinstance(expected_owner, str), "invalid_submission", "invalid expected owner")
        self._transport = transport
        self._required = _guarantees(required_guarantees)
        self._owner = _owner if _owner is not None else _Owner(expected_owner)
        self._acceptance = wire.RecoverableAcceptanceClient(transport)
        self._operations = wire.OperationControlClient(transport)

    @classmethod
    def restore(cls, endpoint, owner, *, required_guarantees=(), library=None, **waiting):
        """Use caller-retained endpoint/owner/complete requirements after restart."""
        _require(_text(owner), "invalid_submission", "persisted logical owner required")
        library = library if library is not None else (waiting["cancellation"]._library if waiting.get("cancellation") is not None else Library())
        return cls(FrameTransport(library, endpoint, max_frame=IPC_CLIENT_MAX_FRAME, **waiting),
                   required_guarantees=required_guarantees, expected_owner=owner)

    @property
    def endpoint(self):
        return self._transport.endpoint.decode("utf-8")

    @property
    def owner(self):
        with self._owner.lock:
            return self._owner.value

    def with_waiting(self, *, timeout=None, deadline=None, cancellation=None):
        """Fresh waiting policy, same fixed endpoint and synchronized owner."""
        t = self._transport
        transport = FrameTransport(t.library, self.endpoint,
                                   timeout=t.timeout if timeout is None else timeout,
                                   deadline=deadline, cancellation=cancellation, max_frame=t.max_frame, server=t.server)
        return type(self)(transport, required_guarantees=self._required, _owner=self._owner)

    def get_history_window(self):
        result = self._acceptance.get_history_window()
        _require(_text(result.history_epoch) and result.minimum_retention_ms > 0 and result.result_retention_ms >= 0,
                "invalid_acceptance", "invalid history window")
        self._owner._bind(result.logical_owner)
        return result

    def _receipt(self, receipt, requested, required, *, pin=True):
        _identity(requested)
        _require(receipt is not None and receipt.identity.key == requested.key
                and receipt.identity.history_epoch == requested.history_epoch
                and receipt.identity.attempt == requested.attempt
                and _text(receipt.operation_id) and _text(receipt.logical_owner)
                and receipt.history_retention_ms > 0,
                "invalid_acceptance", "missing or mismatched receipt")
        accepted = _guarantees(receipt.accepted_guarantees, "invalid_acceptance")
        _require(set(required).issubset(accepted), "invalid_acceptance", "receipt weakens requirements")
        if pin:
            self._owner._bind(receipt.logical_owner)

    def _result(self, result, requested, required):
        if result.outcome == "accepted":
            self._receipt(result.receipt, requested, required)
        else:
            _require(result.outcome in ("definitely_not_accepted", "unknown", "key_conflict", "forbidden", "invalid", "unavailable")
                    and result.receipt is None, "invalid_acceptance", "inconsistent acceptance response")
        return result

    def _outgoing(self, submission):
        _identity(submission.identity)
        _require(_text(submission.kind), "invalid_submission", "kind required")
        requested = list(_guarantees(submission.required_guarantees))
        requested.extend(g for g in self._required if g not in requested)
        return wire.Submission(identity=submission.identity, kind=submission.kind,
                               spec=submission.spec, required_guarantees=requested,
                               label=submission.label), requested

    def submit(self, submission):
        outgoing, requested = self._outgoing(submission)
        return self._result(self._acceptance.submit(outgoing), submission.identity, requested)

    def submit_with_extensions(self, request):
        """Submit with the record extensions the kind declares settable at
        submission, such as a download's schedule (abstraction-job JOB-A20).

        A request without extensions is a submit. A provider older than
        SubmitWithExtensions answers unknown_method and journals nothing; the
        same submission then goes once to submit under the same identity, and
        the kind reads its defaults."""
        kept = dict(request.extensions or {})
        if not kept:
            return self.submit(request.submission)
        outgoing, requested = self._outgoing(request.submission)
        try:
            result = self._acceptance.submit_with_extensions(
                wire.SubmissionWithExtensions(submission=outgoing, extensions=kept))
        except wire.ServiceError as error:
            if not _unknown_method(error):
                raise
            result = self._acceptance.submit(outgoing)
        return self._result(result, request.submission.identity, requested)

    def reconcile(self, requested):
        _identity(requested)
        return self._result(self._acceptance.reconcile(requested), requested, self._required)

    def submit_set(self, job_set):
        """Admit every member or none (abstraction-job JOB-Y2).

        Each member carries this binding's required guarantees. An accepted
        answer carries one receipt per member, in member order, each validated
        as submit's, and a group id exactly when the set asked for a group.
        """
        members = list(job_set.members)
        _require(1 <= len(members) <= 64, "invalid_submission", "a set has 1 to 64 members")
        outgoing, required = [], []
        for member in members:
            submission = member.submission
            _identity(submission.identity)
            _require(_text(submission.kind), "invalid_submission", "kind required")
            requested = list(_guarantees(submission.required_guarantees))
            requested.extend(g for g in self._required if g not in requested)
            required.append(requested)
            outgoing.append(wire.SetMember(
                submission=wire.Submission(identity=submission.identity, kind=submission.kind, spec=submission.spec,
                                           required_guarantees=requested, label=submission.label),
                parent=member.parent, after=list(member.after), on=member.on,
                extensions=dict(member.extensions or {})))
        result = self._acceptance.submit_set(wire.JobSet(members=outgoing, group=bool(job_set.group)))
        if result.outcome != "accepted":
            _require(result.outcome in ("definitely_not_accepted", "unknown", "key_conflict", "forbidden", "invalid",
                                       "unavailable") and not result.receipts and not result.group,
                    "invalid_acceptance", "inconsistent set refusal")
            return result
        _require(len(result.receipts) == len(members) and bool(result.group) == bool(job_set.group),
                "invalid_acceptance", "set receipts do not match its members")
        for receipt, member, requested in zip(result.receipts, members, required):
            self._receipt(receipt, member.submission.identity, requested)
        return result

    def children(self, parent, cursor=""):
        """One page of the direct children of the caller's own operation (JOB-Y6)."""
        _identity(parent)
        _require(isinstance(cursor, str) and len(cursor.encode("utf-8")) <= 256,
                "invalid_request", "invalid children cursor")
        page = self._operations.children(parent, cursor)
        if page.outcome != "page":
            _require(page.outcome in ("gap", "forbidden", "invalid", "unavailable", "unknown")
                    and not page.snapshots and not page.next and not page.complete,
                    "invalid_inventory", "inconsistent children refusal")
            return page
        _require(len(page.snapshots) <= 64 and len(page.next.encode("utf-8")) <= 256
                and ((page.complete and not page.next) or
                     (not page.complete and page.next and page.next != cursor)),
                "invalid_inventory", "inconsistent children continuation")
        seen = set()
        for snapshot in page.snapshots:
            self._snapshot(snapshot, snapshot.receipt.identity, (), pin=False)
            _require(snapshot.receipt.operation_id not in seen, "invalid_inventory", "duplicate child")
            seen.add(snapshot.receipt.operation_id)
        return page

    def tree(self, requested):
        """The caller's own operation with its descendants and their rolled-up
        progress (JOB-Y7): the root first, then depth first."""
        _identity(requested)
        result = self._operations.tree(requested)
        if result.outcome != "observed":
            _require(result.outcome in ("unknown", "forbidden", "invalid", "definitely_not_accepted", "unavailable")
                    and not result.nodes, "invalid_observation", "inconsistent tree observation")
            return result
        _require(1 <= len(result.nodes) <= 256 and result.progress.done >= 0 and result.progress.total >= 0,
                "invalid_observation", "inconsistent tree observation")
        self._snapshot(result.nodes[0].snapshot, requested, self._required)
        return result

    def cancel_work(self, requested):
        _identity(requested)
        result = self._acceptance.cancel_work(requested)
        _require(result.outcome in tuple(wire.CancellationOutcome),
                "invalid_cancellation", "unknown cancellation outcome")
        return result

    def _snapshot(self, snapshot, requested, required, *, pin=True):
        _require(snapshot is not None and snapshot.state in
                ("pending", "running", "transferred", "complete", "failed", "cancelled")
                and snapshot.progress.done >= 0 and snapshot.progress.total >= 0,
                "invalid_observation", "inconsistent progress/state")
        _require(snapshot.failure is None or snapshot.failure.classification in
                ("retryable", "permanent", "unknown"), "invalid_observation", "invalid last failure")
        # JOB-A8: a permanent failure belongs to failed work. Causes are a grant vocabulary.
        _require(snapshot.failure is None or snapshot.failure.classification != "permanent"
                or snapshot.state == "failed", "invalid_observation", "permanent failure on nonfailed work")
        self._receipt(snapshot.receipt, requested, required, pin=pin)

    def observe_work(self, requested):
        _identity(requested)
        result = self._operations.observe_work(requested)
        if result.outcome == "observed":
            self._snapshot(result.snapshot, requested, self._required)
        else:
            _require(result.outcome in ("unknown", "forbidden", "invalid", "definitely_not_accepted", "unavailable")
                    and result.snapshot is None, "invalid_observation", "inconsistent observation")
        return result

    def follow_work(self, requested, after, wait_ms):
        """One bounded wait for a visible change of the work and its
        descendants (JOB-N2). An earlier provider reads unsupported."""
        return self._follow("follow_work", requested, after, wait_ms)

    def follow_job(self, requested, after, wait_ms):
        """FollowWork's form for the job's own state, lease owner and error
        (JOB-N3), with the same checks."""
        return self._follow("follow_job", requested, after, wait_ms)

    def _follow_transport(self, wait_ms):
        """A follow holds its reply for up to wait_ms, so its exchange gets the
        call budget plus that wait. A caller's absolute deadline still caps it."""
        t = self._transport
        if not isinstance(t, FrameTransport) or t.deadline is not None:
            return t
        return FrameTransport(t.library, self.endpoint, timeout=t.timeout + min(max(wait_ms, 0), 30000) / 1000,
                              cancellation=t.cancellation, max_frame=t.max_frame, server=t.server, sessions=t.sessions)

    def _follow(self, method, requested, after, wait_ms):
        _identity(requested)
        _require(isinstance(after, str) and type(wait_ms) is int, "invalid_request", "invalid follow arguments")
        try:
            result = getattr(wire.OperationControlClient(self._follow_transport(wait_ms)), method)(requested, after, wait_ms)
        except wire.ServiceError as error:
            if not _unknown_method(error):
                raise
            return wire.WorkObservation(outcome="unsupported", next="", mechanism="polled")
        if result.outcome == "changed":
            consistent = result.snapshot is not None and result.next and result.next != after
        elif result.outcome in ("unchanged", "gap"):
            consistent = result.snapshot is None and after and result.next == after
        else:
            consistent = result.outcome in tuple(wire.WorkObservationOutcome) and result.snapshot is None and not result.next
        _require(consistent and result.mechanism in tuple(wire.WorkObservationMechanism),
                "invalid_observation", "inconsistent work observation")
        if result.snapshot is not None:
            self._snapshot(result.snapshot, requested, self._required)
        return result

    def read_result(self, requested, offset, max_bytes):
        _identity(requested)
        _require(type(offset) is int and 0 <= offset < 2**63 and type(max_bytes) is int
                and 1 <= max_bytes <= 65536, "invalid_request", "invalid result range")
        result = self._operations.read_result(requested, offset, max_bytes)
        if result.outcome != "data":
            _require(result.outcome in ("not_ready", "unavailable", "unsupported", "unknown", "forbidden", "invalid")
                    and result.chunk is None, "invalid_result", "inconsistent result refusal")
            return result
        c = result.chunk
        _require(c is not None and c.offset == offset and c.total >= offset,
                "invalid_result", "invalid chunk offset or total")
        n = len(c.data)
        _require(n <= max_bytes and n <= c.total-offset and c.eof == (n == c.total-offset)
                and (n > 0 or c.eof), "invalid_result", "invalid chunk bounds or EOF")
        self._receipt(c.receipt, requested, self._required)
        return result

    def copy_result(self, requested, destination, *, max_readers=1):
        """Copy under one call_scope() budget; preserve confirmed partial bytes.

        Injected transports must provide call_scope() with a shared deadline
        across its exchanges. The reusable binding is never mutated.
        """
        if type(max_readers) is not int or not 1 <= max_readers <= 4:
            error = JobError("invalid_request", "result readers must be 1..4")
            raise ResultCopyError(0, error) from error
        if max_readers != 1:
            return self._copy_result_parallel(requested, destination, max_readers)
        written, operation, total = 0, None, None
        try:
            scope = getattr(self._transport, "call_scope", None)
            _require(callable(scope), "unsupported_waiting", "copy_result transport requires call_scope")
            scoped = Jobs(scope(), required_guarantees=self._required,
                          _owner=self._owner)
            while True:
                result = scoped.read_result(requested, written, 65536)
                _require(result.outcome == "data", result.outcome, "result copy unavailable")
                c = result.chunk
                if operation is None:
                    operation, total = c.receipt.operation_id, c.total
                _require(c.receipt.operation_id == operation and c.total == total,
                        "invalid_result", "result identity or total changed")
                if c.data:
                    n = destination.write(c.data)
                    _require(type(n) is int and 0 <= n <= len(c.data), "invalid_writer", "invalid write count")
                    written += n
                    _require(n == len(c.data), "short_write", "result writer returned a short write")
                if c.eof:
                    return written
        except Exception as error:
            raise ResultCopyError(written, error) from error

    def _copy_result_parallel(self, requested, destination, max_readers):
        """Copy with a bounded read window and one ordered writer.

        Only the native framed transport and its bindings can opt in: their
        independent views retain the same absolute deadline and server proof.
        """
        written, pool, child = 0, None, None
        active = set()
        handed_off_cleanup = False
        try:
            from abstraction.facade.client import Binding
            _require(type(max_readers) is int and 2 <= max_readers <= 4,
                    "invalid_request", "parallel result readers must be 2..4")
            scope = getattr(self._transport, "call_scope", None)
            _require(callable(scope), "unsupported_waiting", "copy_result transport requires call_scope")
            root = scope()
            _require(type(root) in (FrameTransport, Binding) and root.deadline is not None
                    and (root.cancellation is None or isinstance(root.cancellation, Cancellation)),
                    "unsupported_waiting", "parallel result copy requires a native framed call scope")
            child = root.cancellation.child() if root.cancellation is not None else Cancellation(root.library)

            def reader():
                transport = root.with_waiting(deadline=root.deadline, cancellation=child)
                _require(transport is not root and transport.deadline == root.deadline
                        and transport.cancellation is child and transport.server is root.server
                        and transport.library is root.library and transport.endpoint == root.endpoint
                        and transport.max_frame == root.max_frame and transport.sessions == root.sessions,
                        "unsupported_waiting", "parallel reader lost its waiting policy or server proof")
                return Jobs(transport, required_guarantees=self._required, _owner=self._owner)

            first_reader = reader()
            first = first_reader.read_result(requested, 0, 65536)
            _require(first.outcome == "data", first.outcome, "result copy unavailable")
            chunk = first.chunk
            operation, total = chunk.receipt.operation_id, chunk.total

            def read_range(jobs, start, stop, initial=b""):
                parts = [initial]
                offset = start + len(initial)
                while offset < stop:
                    result = jobs.read_result(requested, offset, stop - offset)
                    _require(result.outcome == "data", result.outcome, "result copy unavailable")
                    c = result.chunk
                    _require(c.receipt.operation_id == operation and c.total == total and c.offset == offset,
                            "invalid_result", "result identity, total or offset changed")
                    _require(0 < len(c.data) <= stop - offset,
                            "invalid_result", "result reader returned no progress or crossed its range")
                    parts.append(c.data)
                    offset += len(c.data)
                return b"".join(parts)

            def write(data):
                nonlocal written
                if data:
                    n = destination.write(data)
                    _require(type(n) is int and 0 <= n <= len(data), "invalid_writer", "invalid write count")
                    written += n
                    _require(n == len(data), "short_write", "result writer returned a short write")

            if total == 0:
                return 0
            first_end = min(65536, total)
            write(read_range(first_reader, 0, first_end, chunk.data))
            if written == total:
                return written

            local = threading.local()
            def worker(start, stop):
                if not hasattr(local, "jobs"):
                    local.jobs = reader()
                return read_range(local.jobs, start, stop)

            pool = ThreadPoolExecutor(max_workers=max_readers)
            pending = []
            next_offset = written
            for _ in range(max_readers):
                if next_offset >= total:
                    break
                stop = min(next_offset + 65536, total)
                future = pool.submit(worker, next_offset, stop)
                active.add(future)
                pending.append((next_offset, stop, future))
                next_offset = stop
            while pending:
                start, stop, future = pending.pop(0)
                data = future.result()
                active.discard(future)
                _require(len(data) == stop - start, "invalid_result", "result range was incomplete")
                write(data)
                # A later range may have failed while this ordered range was
                # in flight. Observe that failure before scheduling more work.
                for other in tuple(active):
                    if other.done():
                        other.result()
                if next_offset < total:
                    stop = min(next_offset + 65536, total)
                    future = pool.submit(worker, next_offset, stop)
                    active.add(future)
                    pending.append((next_offset, stop, future))
                    next_offset = stop
            return written
        except Exception as error:
            if child is not None:
                child.signal()
            if pool is not None:
                pool.shutdown(wait=False, cancel_futures=True)
                _, unfinished = wait(active, timeout=2.0)
                if unfinished:
                    # A native cancellation should drain promptly. Keep the
                    # token alive until late calls finish without waiting past
                    # the bounded cleanup interval on this caller's thread.
                    cleanup_lock = threading.Lock()
                    cleaned = [False]
                    def close_after_drain(completed_future):
                        with cleanup_lock:
                            if not cleaned[0] and all(f.done() for f in active):
                                cleaned[0] = True
                                child.close()
                    for future in unfinished:
                        future.add_done_callback(close_after_drain)
                    handed_off_cleanup = True
            raise ResultCopyError(written, error) from error
        finally:
            if pool is not None:
                pool.shutdown(wait=False, cancel_futures=True)
            if child is not None and not handed_off_cleanup:
                child.close()

def _inventory_observation(call, after, wait_ms):
    """One inventory observation (JOB-N4) held to its outcome's cursor rule.
    An earlier provider's unknown_method raises JobError code unsupported."""
    _require(isinstance(after, str) and len(after.encode("utf-8")) <= 256
            and type(wait_ms) is int and 0 <= wait_ms <= 30000,
            "invalid_observation", "invalid inventory observation bounds")
    try:
        result = call(after, wait_ms)
    except wire.ServiceError as error:
        if not _unknown_method(error):
            raise
        raise JobError("unsupported", "the provider predates inventory observation") from error
    if result.outcome == "changed":
        consistent = bool(result.next) and result.next != after
    elif result.outcome in ("unchanged", "gap"):
        consistent = bool(after) and result.next == after
    else:
        consistent = result.outcome in tuple(wire.InventoryObservationOutcome) and not result.next
    _require(consistent and len(result.next.encode("utf-8")) <= 256,
            "invalid_observation", "inconsistent inventory observation")
    return result

def observe_account_inventory(operator, after, wait_ms):
    """One bounded wait for a change ListAccountWork or ListAccountUnits would
    answer differently (JOB-N4), through resolve_job_operator's client, whose
    binding carries the call budget plus the longest wait. On changed the
    caller lists again; on gap it restarts with an empty after."""
    return _inventory_observation(operator.observe_account_inventory, after, wait_ms)

class Inventory(wire.JobInventory):
    def __init__(self, transport, *, required_guarantees=(), expected_owner="", _owner=None):
        self._binding = Jobs(transport, required_guarantees=required_guarantees,
                             expected_owner=expected_owner, _owner=_owner)
        self._transport = transport

    @property
    def endpoint(self):
        return self._binding.endpoint

    @property
    def owner(self):
        return self._binding.owner

    def with_waiting(self, **waiting):
        binding = self._binding.with_waiting(**waiting)
        return Inventory(binding._transport, required_guarantees=binding._required, _owner=binding._owner)

    def observe_inventory(self, after, wait_ms):
        """One bounded wait for a change ListWork would answer differently for
        this caller (JOB-N4), with FollowWork's budget: the call budget plus
        the wait. On changed the caller lists again; on gap it restarts with an
        empty after. An earlier provider raises JobError code unsupported."""
        client = wire.JobInventoryClient(self._binding._follow_transport(wait_ms if type(wait_ms) is int else 0))
        return _inventory_observation(client.observe_inventory, after, wait_ms)

    def list_work(self, cursor, limit):
        _require(isinstance(cursor, str) and len(cursor.encode("utf-8")) <= 128
                and type(limit) is int and 1 <= limit <= 64,
                "invalid_request", "invalid inventory cursor or limit")
        page = wire.JobInventoryClient(self._transport).list_work(cursor, limit)
        if page.outcome != "page":
            _require(page.outcome in ("gap", "forbidden", "invalid", "unavailable")
                    and not page.snapshots and not page.next and not page.complete,
                    "invalid_inventory", "inconsistent inventory refusal")
            return page
        _require(len(page.snapshots) <= limit and len(page.next.encode("utf-8")) <= 128
                and ((page.complete and not page.next) or
                     (not page.complete and page.next and page.next != cursor)),
                "invalid_inventory", "inconsistent inventory continuation")
        seen, owner = set(), None
        for snapshot in page.snapshots:
            # Inventory negotiation cannot impose new guarantees on older work.
            self._binding._snapshot(snapshot, snapshot.receipt.identity, (), pin=False)
            receipt = snapshot.receipt
            _require(receipt.operation_id not in seen and (owner is None or owner == receipt.logical_owner),
                    "invalid_inventory", "duplicate operation or mixed owners")
            seen.add(receipt.operation_id)
            owner = receipt.logical_owner
        if owner is not None:
            self._binding._owner._bind(owner)
        return page
