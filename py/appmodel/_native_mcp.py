"""MCP buffer, callback-thread and transport glue for the common native core.

All envelope parsing, revisions, schemas, tools/resources, subscriptions and
cancellation decisions execute in the facade native component. Host tickets
route replies without inspecting JSON-RPC IDs in this binding.
"""
import copy
import ctypes as C
import json
import queue
import sys
import threading

from ._native_core import Buffer, Bytes, Library
from . import _native_core
from abstraction.facade import appmodel as rec
from abstraction.facade import applications as native


class _Frame(dict):
    pass


def _view(raw):
    value = _Frame(json.loads(raw))
    value._native_bytes, value._native_value = raw, copy.deepcopy(dict(value))
    return value


def _wire(message):
    if type(message) is _Frame:
        if message != message._native_value:
            raise ValueError("native MCP output changed before serialization")
        return message._native_bytes
    return json.dumps(message, ensure_ascii=False, separators=(",", ":"), allow_nan=False).encode("utf-8")


def hints(spec):
    library = Library(_native_core.packaged_library())
    cls = spec if isinstance(spec, str) else str(spec.class_)
    idempotent = False if isinstance(spec, str) else bool(spec.idempotent)
    return json.loads(library.buffer("annotations", Bytes.of(cls), int(idempotent)))


def protocol_versions():
    library = Library(_native_core.packaged_library())
    return tuple(json.loads(library.buffer("protocol_versions")))


class Server:
    def __init__(self, registry, name="appmodel", version="0", send=None, activation=None):
        self.registry, self.send = registry, send or (lambda message: None)
        self._lib, self._handle = registry._lib, C.c_void_p()
        self._lock, self._output_lock = threading.RLock(), threading.Lock()
        self._requests, self._retired = {}, False
        self._lib.simple("session_create", registry._handle, Bytes.of(name), Bytes.of(version), C.byref(self._handle))
        try:
            if activation is not None:
                registry._activation(self._handle, activation["application"], activation["verbs"], activation["handlers"])
        except Exception:
            self._lib.simple("session_destroy", self._handle)
            self._handle.value = None
            registry._pump()
            raise
        with registry._lock:
            registry._sessions.append(self)

    def _target(self, ticket):
        with self._lock:
            return self._requests.get(ticket)

    def _has_waiters(self):
        with self._lock:
            return bool(self._requests)

    def _accept(self, event, body):
        if not self._handle.value:
            return False, 0
        consumed, ticket = C.c_int(), C.c_uint64()
        self._lib.simple("session_accept", self._handle, C.byref(event), Bytes.of(body), C.byref(consumed), C.byref(ticket))
        return bool(consumed.value), ticket.value

    def _flush(self):
        notifications = []
        with self._output_lock:
            if not self._handle.value:
                return
            while True:
                ticket = C.c_uint64()
                raw = self._lib.buffer("session_next", self._handle, C.byref(ticket), empty=True)
                if raw is None:
                    break
                if ticket.value:
                    target = self._target(ticket.value)
                    if target is None:
                        raise RuntimeError("unowned native MCP completion")
                    target.put(raw if raw else None)
                elif raw:
                    notifications.append(_view(raw))
        for message in notifications:
            self.send(message)

    def _begin(self, frame):
        if isinstance(frame, str):
            frame = frame.encode("utf-8")
        if not isinstance(frame, bytes):
            raise TypeError("MCP input is UTF-8 bytes")
        with self._lock:
            if self._retired:
                return None
            with self._lib.gate:
                ticket = self._lib.request_id(self.registry._handle)
            target = self._requests[ticket] = queue.Queue()
            responding = C.c_int()
            try:
                self._lib.simple("session_receive", self._handle, ticket, Bytes.of(frame), C.byref(responding))
            except Exception:
                self._requests.pop(ticket, None)
                raise
            if not responding.value:
                self._requests.pop(ticket, None)
                ticket = None
        self.registry._pump()
        return (ticket, target) if ticket is not None else None

    def _wait(self, owned):
        if owned is None:
            return None
        ticket, target = owned
        try:
            while True:
                self.registry._pump()
                try:
                    item = target.get(timeout=.01)
                except queue.Empty:
                    continue
                if isinstance(item, tuple):
                    self.registry._dispatch_callback(*item)
                else:
                    return None if item is None else _view(item)
        finally:
            with self._lock:
                self._requests.pop(ticket, None)

    def handle(self, frame):
        return self._wait(self._begin(frame))

    def call_tool(self, name, arguments):
        kind = self._lib.buffer("session_tool_kind", self._handle, Bytes.of(name)).decode()
        frame = b'{"jsonrpc":"2.0","id":0,"method":"tools/call","params":{"name":' + json.dumps(name).encode() + b',"arguments":' + (arguments.encode() if isinstance(arguments, str) else arguments) + b'}}'
        answer = self.handle(frame)
        if "error" in answer:
            raise RuntimeError("native AppModel callback failed")
        codec = native if kind == "HostActivationResult" else rec
        return codec.from_json(getattr(codec, kind), answer["result"]["content"][0]["text"].encode("utf-8"))

    def tools(self):
        return self.handle(b'{"jsonrpc":"2.0","id":0,"method":"tools/list"}')["result"]["tools"]

    def retire(self):
        with self._lock:
            if not self._retired:
                self._lib.simple("session_retire", self._handle)
                self._retired = True
        self._flush()

    def _dispose(self):
        with self._lock:
            if self._handle.value:
                self._lib.simple("session_destroy", self._handle)
                self._handle.value = None

    def serve(self, stdin=None, stdout=None):
        stdin, stdout = stdin or sys.stdin.buffer, stdout or sys.stdout.buffer
        def write(raw):
            stdout.write(raw + b"\n")
            stdout.flush()
        self._serve((line for line in stdin if line.strip()), write)

    def serve_owned_frames(self, read_frame, write_frame, retire):
        if not all(callable(fn) for fn in (read_frame, write_frame, retire)):
            raise TypeError("native MCP requires frame I/O and retirement callbacks")
        self._serve(iter(read_frame, None), write_frame, retire)

    def _serve(self, messages, write, retire=None):
        writer_lock, workers, failures = threading.Lock(), [], []
        ended = threading.Event()
        def finish():
            if not ended.is_set():
                ended.set()
                self.retire()
                if retire is not None:
                    retire()
        def send(message):
            if message is None:
                return
            with writer_lock:
                if ended.is_set():
                    return
                try:
                    raw = _wire(message)
                    if retire is not None and len(raw) > 1 << 20:
                        raise ValueError("native MCP complete reply exceeds bound")
                    write(raw)
                except Exception as error:
                    failures.append(error)
            if failures:
                finish()
        self.send = send
        def complete(owned):
            try:
                send(self._wait(owned))
            except Exception as error:
                failures.append(error)
                finish()
        try:
            for frame in messages:
                if ended.is_set():
                    break
                if retire is not None and (not isinstance(frame, bytes) or len(frame) > 1 << 20):
                    raise ValueError("native MCP frame exceeds bound or is not bytes")
                owned = self._begin(frame)
                if owned is not None:
                    thread = threading.Thread(target=complete, args=(owned,), daemon=retire is not None)
                    thread.start()
                    if retire is None:
                        workers.append(thread)
        finally:
            if retire is not None:
                finish()
        if retire is None:
            for thread in workers:
                thread.join()
            self.registry.close()
        if failures:
            raise failures[0]


def serve(registry, name="appmodel", version="0"):
    Server(registry, name, version).serve()


def serve_owned_frames(registry, read_frame, write_frame, retire, **options):
    Server(registry, **options).serve_owned_frames(read_frame, write_frame, retire)
