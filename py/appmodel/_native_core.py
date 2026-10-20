"""Scheduling and ownership glue for the facade's application-local core.

The packaged native component owns records, revisions, admission, proposals,
replay and undo. This module retains Python callables and copies ABI buffers.
Application callbacks run on their requesting thread, outside native calls.
"""
import ctypes as C
import json
import queue
import sys
import threading
import time
import weakref
from pathlib import Path

from abstraction.facade import appmodel as rec
from abstraction.facade import applications as native
from abstraction.facade import registration


class Bytes(C.Structure):
    _fields_ = [("data", C.c_char_p), ("size", C.c_size_t)]

    @classmethod
    def of(cls, value):
        raw = value if isinstance(value, bytes) else value.encode("utf-8")
        return cls(raw, len(raw))


class Buffer(C.Structure):
    _fields_ = [("data", C.c_void_p), ("capacity", C.c_size_t), ("size", C.c_size_t)]


class Error(C.Structure):
    _fields_ = [("word", C.c_char_p), ("offset", C.c_size_t)]

class NativeRefusal(ValueError):
    def __init__(self, word, offset):
        self.word, self.offset = word, offset
        super().__init__("%s at byte %d" % (word, offset))


class Projection(C.Structure):
    _fields_ = [("entities", Bytes), ("collections", Bytes)]


class Completion(C.Structure):
    _fields_ = [("outcome", Bytes), ("reason", Bytes), ("summary", Bytes),
                ("effects", Bytes), ("undo", C.c_uint64), ("job", C.c_uint64),
                ("projection", Projection)]


class Event(C.Structure):
    _fields_ = [("kind", C.c_int), ("context", C.c_uint64), ("call", C.c_uint64),
                ("request", C.c_uint64), ("callback", C.c_uint64)]


def _json(value):
    return json.dumps(value, ensure_ascii=False, separators=(",", ":")).encode("utf-8")


def packaged_library():
    """Only the component packaged with this client; no runtime discovery."""
    try:
        from abstraction_facade_native import library_path
        return library_path()
    except (ImportError, OSError) as error:
        raise RuntimeError("AppModel native component unavailable; install abstraction-facade-client[appmodel]") from error


class Library:
    def __init__(self, path):
        try:
            self.dll = C.CDLL(str(path))
        except OSError as error:
            raise RuntimeError("AppModel native component unavailable") from error
        self.gate = threading.RLock()
        p, u, b, err = C.c_void_p, C.c_uint64, Bytes, C.POINTER(Error)
        signatures = {
            "create": ([b, b, b, C.POINTER(p), err], C.c_int),
            "destroy": ([p], C.c_int), "abi_version": ([], C.c_uint32),
            "request_id": ([p], u), "kind": ([p, b, err], C.c_int),
            "pending": ([p], u),
            "command": ([p, b, u, err], C.c_int),
            "declaration_prefix": ([p, b, b, err], C.c_int),
            "context_open": ([p, b, b, Projection, C.POINTER(u), err], C.c_int),
            "context_ref": ([p, u, C.POINTER(Buffer), err], C.c_int),
            "context_entry": ([p, u, C.POINTER(Buffer), err], C.c_int),
            "default_bounds": ([C.POINTER(Buffer)], C.c_int),
            "commit": ([p, u, u, Projection, err], C.c_int),
            "commit_patch": ([p, u, u, Projection, C.POINTER(Buffer), err], C.c_int),
            "replace": ([p, u, Projection, err], C.c_int),
            "select": ([p, u, b, err], C.c_int), "context_close": ([p, u, err], C.c_int),
            "context_release": ([p, u, err], C.c_int),
            "submit": ([p, u, b, b, err], C.c_int),
            "submit_from_call": ([p, u, u, b, b, err], C.c_int),
            "next": ([p, C.POINTER(Event), C.POINTER(Buffer), err], C.c_int),
            "complete": ([p, u, C.POINTER(Completion), err], C.c_int),
            "complete_read": ([p, u, Projection, err], C.c_int),
            "refuse_read": ([p, u, b, err], C.c_int),
            "job_start": ([p, u, C.POINTER(u), C.POINTER(Buffer), err], C.c_int),
            "job_finish": ([p, u, b, b, err], C.c_int),
            "job_release": ([p, u, err], C.c_int),
            "proposal_at": ([p, u, C.c_size_t, C.POINTER(Buffer), C.POINTER(Buffer), C.POINTER(Buffer), err], C.c_int),
            "end_proposal": ([p, u, b, err], C.c_int),
            "end_undo_group": ([p, u, b, err], C.c_int), "close": ([p, err], C.c_int),
            "session_activation": ([p, b, b, u, err], C.c_int),
            "session_tool_kind": ([p, b, C.POINTER(Buffer)], C.c_int),
            "callback_fault": ([p, u, err], C.c_int),
            "complete_activation": ([p, u, b, err], C.c_int),
            "session_create": ([p, b, b, C.POINTER(p)], C.c_int),
            "session_receive": ([p, u, b, C.POINTER(C.c_int)], C.c_int),
            "session_accept": ([p, C.POINTER(Event), b, C.POINTER(C.c_int), C.POINTER(u)], C.c_int),
            "session_next": ([p, C.POINTER(u), C.POINTER(Buffer)], C.c_int),
            "session_retire": ([p], C.c_int), "session_destroy": ([p], C.c_int),
            "annotations": ([b, C.c_int, C.POINTER(Buffer)], C.c_int),
            "protocol_versions": ([C.POINTER(Buffer)], C.c_int),
        }
        try:
            for name, (args, result) in signatures.items():
                function = getattr(self.dll, "oa_appmodel_" + name)
                function.argtypes, function.restype = args, result
                setattr(self, name, function)
        except AttributeError as error:
            raise RuntimeError("AppModel native component unavailable: required export") from error
        if self.abi_version() != 2:
            raise RuntimeError("unsupported packaged AppModel ABI")

    def checked(self, name, *args):
        error = Error()
        with self.gate:
            status = getattr(self, name)(*args, C.byref(error))
        if status != 0:
            if status == 3:
                raise NativeRefusal((error.word or b"invalid").decode(), error.offset)
            raise RuntimeError("AppModel native status %d" % status)

    def simple(self, name, *args):
        with self.gate:
            status = getattr(self, name)(*args)
        if status:
            raise RuntimeError("AppModel native status %d" % status)

    def buffer(self, name, *args, errors=False, empty=False):
        out, error, storage = Buffer(), Error(), None
        while True:
            tail = (C.byref(out), C.byref(error)) if errors else (C.byref(out),)
            with self.gate:
                status = getattr(self, name)(*args, *tail)
            if status == 1 and empty:
                return None
            if status == 2:
                storage = C.create_string_buffer(max(1, out.size))
                out.data, out.capacity = C.cast(storage, C.c_void_p), len(storage)
                continue
            if status == 3 and errors:
                raise NativeRefusal((error.word or b"invalid").decode(), error.offset)
            if status:
                raise RuntimeError("AppModel native status %d" % status)
            return b"" if storage is None else storage.raw[:out.size]


class Refuse(Exception):
    def __init__(self, outcome, reason=""):
        self.outcome, self.reason = str(outcome), reason
        super().__init__(self.outcome + ": " + reason)


class Call:
    def __init__(self, context, handle, invocation, command):
        self.context, self._handle = context, handle
        self.command, self.mode = command, str(invocation.mode)
        self.invocation = invocation
        self.arguments = json.loads(invocation.arguments)
        self.arguments_raw = invocation.arguments
        self.undo = None

    def commit(self):
        return self.context.commit(call=self)


class Job:
    def __init__(self, context):
        self.context, self._registry = context, context.registry
        handle = C.c_uint64()
        storage = C.create_string_buffer(128)
        out = Buffer(C.cast(storage, C.c_void_p), len(storage), 0)
        self._registry._lib.checked("job_start", self._registry._handle, context._handle, C.byref(handle), C.byref(out))
        self._handle, self.id = handle.value, storage.raw[:out.size].decode()

    def finish(self, effects=None):
        self._registry._lib.checked("job_finish", self._registry._handle, self._handle, Bytes.of(_json(effects or {})), Bytes.of(""))

    def fail(self, reason):
        self._registry._lib.checked("job_finish", self._registry._handle, self._handle, Bytes.of("{}"), Bytes.of(reason))

    def __del__(self):
        registry = getattr(self, "_registry", None)
        if registry is not None and registry._handle.value and hasattr(self, "_handle"):
            try:
                registry._lib.checked("job_release", registry._handle, self._handle)
            except Exception:
                pass


class Context:
    def __init__(self, registry, name, read, title):
        self.registry, self.name, self.title = registry, name, title
        self._read_state, self.closed = read, False
        handle = C.c_uint64()
        try:
            registry._lib.checked("context_open", registry._handle, Bytes.of(name), Bytes.of(title), self._projection(), C.byref(handle))
        except NativeRefusal as error:
            raise ValueError("%s:%s" % (error.word, name)) from error
        self._handle = handle.value

    def _projection(self):
        entities, collections = self._read_state()
        rows = [rec.Entity(id=e["id"], kind=e["kind"], label=e.get("label", ""),
                           parent=e.get("parent", ""), properties=_json(e.get("properties", {}))) for e in entities]
        cols = [rec.Collection(parent=parent, kind=kind, ids=list(ids))
                for parent, kinds in (collections or {}).items() for kind, ids in kinds.items()]
        return Projection(Bytes.of(b"[" + b",".join(rec.to_json(e) for e in rows) + b"]"),
                          Bytes.of(b"[" + b",".join(rec.to_json(c) for c in cols) + b"]"))

    def ref(self):
        return rec.from_json(rec.ContextRef, self.registry._buffer("context_ref", self._handle))

    @property
    def epoch(self):
        return self.ref().epoch

    @property
    def revision(self):
        return rec.from_json(rec.ContextEntry, self.registry._buffer("context_entry", self._handle)).revision

    def commit(self, call=None):
        if call is None:
            call = getattr(self.registry._thread, "call", None)
            if call is not None and call.context is not self:
                call = None
        raw = self.registry._buffer("commit_patch", self._handle, call._handle if call else 0, self._projection())
        self.registry._pump()
        return json.loads(raw) if raw else None

    def replace(self):
        self.registry._lib.checked("replace", self.registry._handle, self._handle, self._projection())
        self.registry._pump()

    def select(self, view, entities, focus=""):
        raw = rec.to_json(rec.Selection(view=view, entities=list(entities), focus=focus))
        self.registry._lib.checked("select", self.registry._handle, self._handle, Bytes.of(raw))

    def end_proposal(self, proposal):
        self.registry._lib.checked("end_proposal", self.registry._handle, self._handle, Bytes.of(proposal))

    def end_undo_group(self, group):
        self.registry._lib.checked("end_undo_group", self.registry._handle, self._handle, Bytes.of(group))
        self.registry._pump()

    def start_job(self):
        return Job(self)

    def close(self):
        self.registry._lib.checked("context_close", self.registry._handle, self._handle)
        self.closed = True
        self.registry._pump()

    def __del__(self):
        registry = getattr(self, "registry", None)
        if registry is not None and registry._handle.value and getattr(self, "closed", False) and hasattr(self, "_handle"):
            try:
                registry._lib.checked("context_release", registry._handle, self._handle)
            except Exception:
                pass


class Registry:
    _command_event = 2
    def __init__(self, instance, extensions=(), bounds=None, *, library=None):
        self._lib = Library(packaged_library() if library is None else library)
        self._handle = C.c_void_p()
        defaults = rec.from_json(rec.ContextBounds, self._lib.buffer("default_bounds"))
        merged = dict(vars(defaults), **(bounds or {}))
        self.bounds = rec.ContextBounds(**merged)
        self._lib.checked("create", Bytes.of(instance), Bytes.of(rec.to_json(self.bounds)),
                          Bytes.of(_json(list(extensions))), C.byref(self._handle))
        self.instance, self.extensions, self.closed = instance, list(extensions), False
        self.kinds, self.commands, self.contexts, self.jobs = {}, {}, {}, {}
        self.listeners, self.on_proposal, self.on_reveal = [], None, None
        self._callbacks, self._callback_names, self._undo_owners = {}, {}, {}
        self._requests, self._context_handles = {}, weakref.WeakValueDictionary()
        self._native_contexts = {}
        self._sessions = []
        self._next_callback = 1
        self._pump_lock, self._lock = threading.Lock(), threading.RLock()
        self._thread = threading.local()

    def _callback(self, fn):
        with self._lock:
            value = self._next_callback
            self._next_callback += 1
            self._callbacks[value] = fn
            return value

    def _buffer(self, method, *args):
        return self._lib.buffer(method, self._handle, *args, errors=True)

    def kind(self, name, schema=None, title="", secret=(), derived=(), ephemeral=()):
        fields = [rec.KindField(name=f, role=rec.FieldRole(role))
                  for role, names in (("secret", secret), ("derived", derived), ("ephemeral", ephemeral)) for f in names]
        value = rec.Kind(name=name, title=title or name, schema=_json({"type":"object"} if schema is None else schema), fields=fields)
        try:
            self._lib.checked("kind", self._handle, Bytes.of(rec.to_json(value)))
        except NativeRefusal as error:
            raise ValueError("%s:%s" % (error.word, name)) from error
        self.kinds[name] = value
        self._pump()

    def command(self, name, handler, cls, input_schema=None, output_schema=None, title="", description="",
                targets=(), proposable=False, undoable=False, idempotent=False, long_running=False):
        try:
            self._lib.checked("declaration_prefix", self._handle, Bytes.of(name), Bytes.of(str(cls)))
        except NativeRefusal as error:
            raise ValueError("%s:%s" % (error.word, name)) from error
        schema = {"type":"object"} if input_schema is None else input_schema
        spec = rec.CommandSpec(name=name, title=title or name, description=description, class_=rec.CommandClass(str(cls)),
                               input_schema=_json(schema), output_schema=_json({"type":"object"} if output_schema is None else output_schema),
                               targets=list(targets), proposable=proposable, undoable=undoable,
                               idempotent=idempotent, long_running=long_running)
        token = self._callback(handler)
        try:
            self._lib.checked("command", self._handle, Bytes.of(rec.to_json(spec)), token)
        except Exception as error:
            self._callbacks.pop(token, None)
            if isinstance(error, NativeRefusal):
                raise ValueError("%s:%s" % (error.word, name)) from error
            raise
        self.commands[name] = (spec, handler, schema)
        self._callback_names[token] = name
        self._pump()

    def context(self, name, read, title=""):
        context = Context(self, name, read, title)
        self.contexts[name] = context
        self._context_handles[context._handle] = context
        self._native_contexts[context._handle] = context
        self._pump()
        return context

    def _pump(self):
        notifications = []
        with self._pump_lock:
            while True:
                event = Event()
                body = self._lib.buffer("next", self._handle, C.byref(event), errors=True, empty=True)
                if body is None:
                    break
                consumed, callback_target = False, None
                with self._lock:
                    sessions = list(self._sessions)
                for session in sessions:
                    used, ticket = session._accept(event, body)
                    if used:
                        consumed = True
                        break
                    if ticket:
                        callback_target = session._target(ticket)
                if consumed:
                    continue
                if event.kind in (1, 2, 3, 4, 9, 11, 13):
                    with self._lock:
                        target = callback_target or self._requests.get(event.request)
                    if target is None:
                        raise RuntimeError("unowned AppModel event")
                    target.put((event, body))
                elif event.kind == 8:
                    self._callbacks.pop(event.callback, None)
                    self._callback_names.pop(event.callback, None)
                    self._undo_owners.pop(event.callback, None)
                elif event.kind == 12:
                    self._native_contexts.pop(event.context, None)
                else:
                    notifications.append((event, body))
        for event, _ in notifications:
            what = {5: "updated", 6: "contexts", 7: "tools"}.get(event.kind)
            if what:
                for listener in list(self.listeners):
                    listener(what, self._context_handles.get(event.context))
        if self.on_proposal:
            for event, raw in notifications:
                if event.kind == 10 and raw:
                    answer = rec.from_json(rec.CommandResult, raw)
                    context = self._context_handles.get(event.context)
                    if context is not None:
                        for index in range(self.bounds.pending_proposals):
                            stores = [C.create_string_buffer(n) for n in (256, 1048576, 4096)]
                            outputs = [Buffer(C.cast(store, C.c_void_p), len(store), 0) for store in stores]
                            with self._lib.gate:
                                status = self._lib.proposal_at(self._handle, event.context, index, *(C.byref(out) for out in outputs), None)
                            if status == 1:
                                break
                            if status:
                                raise RuntimeError("native proposal projection status %d" % status)
                            retained = rec.from_json(rec.CommandResult, stores[2].raw[:outputs[2].size])
                            if retained.proposal == answer.proposal:
                                invocation = rec.from_json(rec.Invocation, stores[1].raw[:outputs[1].size])
                                self.on_proposal(context, answer.proposal, stores[0].raw[:outputs[0].size].decode(),
                                                 json.loads(invocation.arguments), answer.summary)
                                break
        with self._lock:
            sessions = list(self._sessions)
        for session in sessions:
            session._flush()

    def _dispatch_callback(self, event, raw):
        owned = []
        try:
            self._complete_callback(event, raw, owned)
        except Exception:
            for token in owned:
                self._callbacks.pop(token, None)
                self._undo_owners.pop(token, None)
            self._lib.checked("callback_fault", self._handle, event.call)

    def _complete_callback(self, event, raw, owned):
        if event.kind == 9:
            answer = self._callbacks[event.callback](raw)
            self._lib.checked("complete_activation", self._handle, event.call, Bytes.of(native.to_json(answer)))
            return
        context = self._context_handles[event.context]
        if event.kind == 11:
            projection = self._read_callback(context)
            if isinstance(projection, rec.ContextSnapshot):
                self._lib.checked("refuse_read", self._handle, event.call, Bytes.of(rec.to_json(projection)))
                return
            self._lib.checked("complete_read", self._handle, event.call, projection)
            return
        completion, previous = Completion(), getattr(self._thread, "call", None)
        call, undo_owner, undo_handle = None, None, None
        try:
            if event.kind == 2:
                invocation = rec.from_json(rec.Invocation, raw)
                command = self._callback_names[event.callback]
                call = Call(context, event.call, invocation, command)
                self._thread.call = call
                answer = self._callbacks[event.callback](call)
            elif event.kind == 4:
                undo_owner = self._undo_owners[event.callback]
                undo_handle, undo_owner._handle = undo_owner._handle, event.call
                self._thread.call = undo_owner
                self._callbacks[event.callback]()
                answer = None
            else:
                reveal = rec.from_json(rec.Reveal, raw)
                answer = self._reveal_callback(context, reveal)
                if isinstance(answer, rec.CommandResult):
                    completion.outcome, completion.reason = Bytes.of(str(answer.outcome)), Bytes.of(answer.reason)
            if call and call.mode == "propose":
                completion.summary = Bytes.of("" if answer is None else str(answer))
            elif isinstance(answer, Job):
                completion.job = answer._handle
            else:
                completion.effects = Bytes.of(_json(answer if isinstance(answer, dict) else {}))
            if call and callable(call.undo):
                completion.undo = self._callback(call.undo)
                self._undo_owners[completion.undo] = call
                owned.append(completion.undo)
        except Refuse as refused:
            completion.outcome, completion.reason = Bytes.of(refused.outcome), Bytes.of(refused.reason)
        finally:
            self._thread.call = previous
            if undo_owner is not None:
                undo_owner._handle = undo_handle
        completion.projection = context._projection()
        self._lib.checked("complete", self._handle, event.call, C.byref(completion))
        owned.clear()

    def _read_callback(self, context):
        return context._projection()

    def _reveal_callback(self, context, request):
        if self.on_reveal:
            self.on_reveal(context, list(request.entities), str(request.style))

    def _request(self, method, raw, kind):
        target = queue.Queue()
        with self._lock:
            with self._lib.gate:
                request = self._lib.request_id(self._handle)
            if not request:
                raise RuntimeError("AppModel instance disposed")
            self._requests[request] = target
        try:
            parent = getattr(self._thread, "call", None)
            if parent is not None and method in self.commands:
                self._lib.checked("submit_from_call", self._handle, parent._handle, request, Bytes.of(method), Bytes.of(raw))
            else:
                self._lib.checked("submit", self._handle, request, Bytes.of(method), Bytes.of(raw))
            while True:
                self._pump()
                try:
                    event, body = target.get(timeout=.01)
                except queue.Empty:
                    continue
                if event.kind == 1:
                    return rec.from_json(kind, body)
                if event.kind == 13:
                    raise RuntimeError("native AppModel callback failed")
                self._dispatch_callback(event, body)
        finally:
            with self._lock:
                self._requests.pop(request, None)

    def describe(self):
        return self._request("app_describe", b"{}", rec.DescriptionResult)

    def list_contexts(self):
        return self._request("app_contexts", b"{}", rec.ContextPage)

    def read(self, request):
        return self._request("app_read", rec.to_json(request), rec.ContextSnapshot)

    def changes(self, request):
        return self._request("app_changes", rec.to_json(request), rec.ChangeBatch)

    def call(self, command, invocation):
        return self._request(command, rec.to_json(invocation), rec.CommandResult)

    def reveal(self, request):
        return self._request("app_reveal", rec.to_json(request), rec.CommandResult)

    def undo(self, request):
        return self._request("app_undo", rec.to_json(request), rec.CommandResult)

    def job(self, request):
        return self._request("app_job", rec.to_json(request), rec.CommandResult)

    def close(self):
        self._lib.checked("close", self._handle)
        self.closed = True
        self._pump()

    def _activation(self, session, application, verbs, handlers):
        if set(handlers) != {v.name for v in verbs} or any(not callable(fn) for fn in handlers.values()):
            raise ValueError("native activation handlers differ from declarations")
        for verb in verbs:
            token = self._callback(handlers[verb.name])
            try:
                self._lib.checked("session_activation", session, Bytes.of(application), Bytes.of(registration.to_json(verb)), token)
            except Exception:
                self._callbacks.pop(token, None)
                raise
        self._pump()

    def dispose(self):
        """Release native storage after binding-owned calls have retired.

        App-owned work keeps its Job/Registry reference. Unfinished reporting
        handles refuse disposal; closing mediation never
        stops that work or invokes an undo. Settled bounded history does not
        prevent disposal.
        """
        with self._lock:
            if self._requests or any(session._has_waiters() for session in self._sessions):
                raise RuntimeError("AppModel callbacks or waits still owned")
            with self._lib.gate:
                if self._lib.pending(self._handle):
                    raise RuntimeError("AppModel native requests still owned")
                for session in self._sessions:
                    session._dispose()
                self._sessions.clear()
                status = self._lib.destroy(self._handle)
                if status:
                    raise RuntimeError("AppModel native storage still owned")
                self._handle.value = None
            self._callbacks.clear()
            self._undo_owners.clear()

    def __del__(self):
        library, handle = getattr(self, "_lib", None), getattr(self, "_handle", None)
        if library is not None and handle is not None and handle.value:
            # A request/callback stack retains Registry. At ordinary collection
            # no foreign execution remains. BUSY preserves native storage if a
            # malformed caller abandoned an operation; it is never force-freed.
            with library.gate:
                if library.pending(handle) == 0:
                    for session in getattr(self, "_sessions", ()):
                        session._dispose()
                if library.destroy(handle) == 0:
                    handle.value = None
