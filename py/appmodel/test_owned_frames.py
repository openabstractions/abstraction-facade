"""The explicit private carrier joins the shared MCP session and IPC-F1 owner."""
import json
import threading
import unittest
import os

from abstraction.facade import appmodel as rec
from abstraction.facade import applications as native
from abstraction.facade import registration
from abstraction.ipc.stream import read_frame_from, write_frame_to
from appmodel import Registry as NativeRegistry, Server
from appmodel.mcp import _wire
from appmodel._native_mcp import _view

def Registry(*args, **kwargs):
    return NativeRegistry(*args, library=os.environ["OA_APPMODEL_TEST_LIBRARY"], **kwargs)

native_case = unittest.skipUnless(os.environ.get("OA_APPMODEL_TEST_LIBRARY"), "native companion fixture not supplied")


class Pipe:
    def __init__(self):
        self.data, self.closed, self.condition = bytearray(), False, threading.Condition()

    def read(self, size):
        with self.condition:
            if not self.condition.wait_for(lambda: self.data or self.closed, timeout=2):
                raise TimeoutError("fixture pipe read")
            part = bytes(self.data[:size])
            del self.data[:len(part)]
            return part

    def write(self, part):
        with self.condition:
            if self.closed:
                raise OSError("fixture pipe closed")
            self.data.extend(part)
            self.condition.notify_all()
            return len(part)

    def close(self):
        with self.condition:
            self.closed = True
            self.condition.notify_all()


class Driver:
    def __init__(self, server, writer=None):
        self.server, self.input, self.output = server, Pipe(), Pipe()
        self.errors, self.retired, self.writes = [], 0, 0
        self.ended = threading.Event()
        def retire():
            self.retired += 1
            self.input.close()
            self.output.close()
            self.ended.set()
        def write(raw):
            self.writes += 1
            write_frame_to(writer or self.output.write, raw)
        def run():
            try:
                server.serve_owned_frames(lambda: read_frame_from(self.input.read), write, retire)
            except Exception as error:
                self.errors.append(error)
        self.thread = threading.Thread(target=run, daemon=True)
        self.thread.start()

    def send(self, method, params=None, mid=1):
        raw = json.dumps({"jsonrpc": "2.0", "id": mid, "method": method, "params": params or {}}).encode()
        write_frame_to(self.input.write, raw)

    def call(self, raw, meta=None):
        params = b'{"name":"fixture.command","arguments":' + raw
        if meta:
            params += b',"_meta":' + json.dumps(meta).encode()
        write_frame_to(self.input.write, b'{"jsonrpc":"2.0","id":7,"method":"tools/call","params":' + params + b'}}')

    def take(self):
        return json.loads(read_frame_from(self.output.read))

    def end(self):
        self.input.close()
        self.thread.join(2)
        if self.thread.is_alive():
            raise AssertionError("owned mediation did not end")


@native_case
class OwnedFramesTest(unittest.TestCase):
    def test_revisions_preserve_raw_arguments_canonical_text_and_notifications(self):
        opaque = '{\n\r\t"text":"<>& 雪🙂\u2028","escape":"\\\\\\\"","n":9007199254740993}'.encode()
        for version in ("2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28"):
            with self.subTest(version=version):
                registry, seen = Registry("i1"), []
                registry.kind("fixture")
                context = registry.context("board", lambda: ([], {}))
                def call(invocation):
                    seen.append(invocation.arguments_raw)
                    return {"text": "<>& 雪🙂"}
                registry.command("fixture.command", call, "spend")
                answer = rec.CommandResult(outcome="applied", revision=context.revision, effects='{"text":"<>& 雪🙂"}'.encode())
                driver = Driver(Server(registry))
                try:
                    modern = version == "2026-07-28"
                    meta = {"io.modelcontextprotocol/protocolVersion": version, "io.modelcontextprotocol/clientCapabilities": {}}
                    if modern:
                        driver.send("server/discover", {"_meta": meta})
                        self.assertIn(version, driver.take()["result"]["supportedVersions"])
                        driver.send("subscriptions/listen", {"_meta": meta, "notifications": {"toolsListChanged": True}}, mid="listen")
                        self.assertEqual(driver.take()["method"], "notifications/subscriptions/acknowledged")
                    else:
                        driver.send("initialize", {"protocolVersion": version})
                        self.assertEqual(driver.take()["result"]["protocolVersion"], version)
                    invocation = rec.Invocation(context=context.ref(), arguments=opaque,
                                                mode="apply", expected_revision=context.revision, idempotency_key="original-key")
                    driver.call(rec.to_json(invocation), meta if modern else None)
                    result = driver.take()["result"]
                    self.assertEqual(result["content"][0]["text"].encode(), rec.to_json(answer))
                    self.assertEqual(json.loads(rec.from_json(rec.CommandResult, result["content"][0]["text"].encode()).effects), {"text":"<>& 雪🙂"})
                    self.assertEqual(seen, [opaque])
                    if modern:
                        self.assertEqual(result["resultType"], "complete")
                    registry.kind("layer")
                    self.assertEqual(driver.take()["method"], "notifications/tools/list_changed")
                finally:
                    driver.end()
                self.assertEqual((driver.errors, driver.retired, registry.closed, registry.listeners), ([], 1, False, []))

    def test_eof_preserves_accepted_job_and_application(self):
        registry, jobs = Registry("i1", extensions=("async",)), []
        registry.kind("fixture")
        context = registry.context("board", lambda: ([], {}))
        def accept(call):
            job = context.start_job()
            jobs.append(job)
            return job
        registry.command("fixture.command", accept, "spend", long_running=True)
        driver = Driver(Server(registry))
        invocation = rec.Invocation(context=context.ref(), arguments=b"{}", mode="apply", idempotency_key="job-key")
        try:
            driver.call(rec.to_json(invocation))
            result = rec.from_json(rec.CommandResult, driver.take()["result"]["content"][0]["text"].encode())
            self.assertEqual(str(result.outcome), "accepted")
        finally:
            driver.end()
        self.assertFalse(registry.closed)
        jobs[0].finish({"finished": True})
        self.assertEqual(str(registry.job(rec.JobRequest(instance="i1", job=result.job)).outcome), "applied")
        self.assertEqual((driver.errors, driver.retired, registry.listeners), ([], 1, []))

    def test_complete_wrapper_overflow_and_partial_write_retire_without_retry(self):
        for mode in ("oversize", "partial"):
            with self.subTest(mode=mode):
                registry = Registry("i1")
                registry.kind("fixture")
                context = registry.context("board", lambda: ([], {}))
                registry.command("fixture.command", lambda call: {}, "spend")
                server, calls = Server(registry), []
                if mode == "oversize":
                    # Synthetic complete-frame injection at the carrier seam;
                    # the real native request still completes first.
                    wait = server._wait
                    def oversized(owned):
                        answer = wait(owned)
                        return _view(_wire(answer)[:-1] + b',"fixture_padding":"' + b'x' * (1 << 20) + b'"}')
                    server._wait = oversized
                def partial(part):
                    calls.append(bytes(part))
                    if len(calls) == 1:
                        return 2
                    raise OSError("partial fixture write")
                driver = Driver(server, partial)
                driver.call(rec.to_json(rec.Invocation(context=context.ref(), arguments=b"{}", mode="apply", idempotency_key="write")))
                self.assertTrue(driver.ended.wait(2))
                driver.end()
                self.assertEqual(driver.retired, 1)
                self.assertFalse(registry.closed)
                self.assertEqual(len(driver.errors), 1)
                self.assertEqual(len(calls), 0 if mode == "oversize" else 2)
                self.assertIn("complete reply" if mode == "oversize" else "partial fixture write", str(driver.errors[0]))

    def test_callback_input_bound_and_partial_wire_end_mediation(self):
        registry, writes, retired = Registry("i1"), [], []
        server = Server(registry)
        with self.assertRaises(TypeError):
            server.serve_owned_frames(lambda: None, writes.append, None)
        self.assertFalse(registry.closed)
        with self.assertRaises(ValueError):
            server.serve_owned_frames(lambda: b"x" * ((1 << 20) + 1), writes.append, lambda: retired.append(True))
        self.assertEqual((writes, retired, registry.closed), ([], [True], False))
        driver = Driver(Server(registry))
        driver.input.write(b"\0\0")
        driver.end()
        self.assertEqual((len(driver.errors), driver.retired, registry.closed), (1, 1, False))


@native_case
class NativeActivationTest(unittest.TestCase):
    def config(self, handler):
        verb = registration.ActivationVerb(name="open", class_=rec.CommandClass.REVEAL,
            input_schema=b'{"type":"object","required":["page"],"properties":{"page":{"type":"string"}},"additionalProperties":false}')
        return {"application": "panel-host", "verbs": [verb], "handlers": {"open": handler}}

    def test_canonical_activation_all_revisions_and_raw_payload(self):
        raw = b'{\n\r\t"page":"credentials <>& \\u2028 \\u96ea"}'
        for version in ("2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25", "2026-07-28"):
            seen = []
            answer = native.HostActivationResult(outcome=native.HostActivationOutcome.APPLIED, reason="")
            server = Server(Registry("directory-handle"), activation=self.config(lambda payload: seen.append(payload) or answer))
            meta = {"io.modelcontextprotocol/protocolVersion": version, "io.modelcontextprotocol/clientCapabilities": {}}
            suffix = b',"_meta":' + json.dumps(meta).encode() if version == "2026-07-28" else b""
            request = b'{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"open","arguments":' + raw + suffix + b'}}'
            reply = server.handle(request)
            canonical = native.to_json(answer)
            self.assertEqual(seen, [raw])
            self.assertEqual(reply["result"]["content"], [{"type": "text", "text": canonical.decode()}])
            self.assertEqual(native.from_json(native.HostActivationResult, reply["result"]["content"][0]["text"].encode()), answer)
            self.assertNotIn("revision", json.loads(_wire(reply))["result"]["structuredContent"])
            self.assertFalse(reply["result"]["isError"])
            self.assertEqual(server.tools()[-1]["name"], "open")
            driver = Driver(server)
            try:
                write_frame_to(driver.input.write, request)
                self.assertEqual(driver.take()["result"]["content"][0]["text"].encode(), canonical)
            finally:
                driver.end()
            self.assertEqual((driver.errors, driver.retired, seen), ([], 1, [raw, raw]))
        self.assertNotIn("open", [t["name"] for t in Server(Registry("standalone")).tools()])

    def test_activation_refusals_and_no_dispatch_on_bad_payload(self):
        seen = []
        server = Server(Registry("i"), activation=self.config(lambda payload: seen.append(payload)))
        for raw in (b'{"page":"x","page":"y"}', b'{"page":1}', b'[]', b'{"page":"x","extra":true}'):
            request = b'{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"open","arguments":' + raw + b'}}'
            self.assertEqual(server.handle(request)["error"]["code"], -32602)
        self.assertEqual(seen, [])
        for outcome in (native.HostActivationOutcome.REFUSED, native.HostActivationOutcome.UNAVAILABLE):
            result = native.HostActivationResult(outcome=outcome, reason="owning UI refused")
            server = Server(Registry("i"), activation=self.config(lambda payload: result))
            reply = server.handle(b'{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"open","arguments":{"page":"x"}}}')
            self.assertTrue(reply["result"]["isError"])
            self.assertEqual(reply["result"]["content"][0]["text"].encode(), native.to_json(result))
        for name in ("app_read", "Open", "a.b"):
            config = self.config(lambda payload: None)
            config["verbs"][0].name = name
            config["handlers"] = {name: lambda payload: None}
            with self.assertRaises(ValueError):
                Server(Registry("i"), activation=config)
        config = self.config(lambda payload: None)
        config["handlers"]["undeclared"] = lambda payload: None
        with self.assertRaises(ValueError):
            Server(Registry("i"), activation=config)
        bad = native.HostActivationResult(outcome=native.HostActivationOutcome.APPLIED, reason="unfinished")
        server = Server(Registry("i"), activation=self.config(lambda payload: bad))
        with self.assertRaisesRegex(RuntimeError, "callback failed"):
            server.call_tool("open", b'{"page":"credentials"}')
        server = Server(Registry("i"), activation=self.config(lambda payload: rec.CommandResult(outcome="applied")))
        with self.assertRaisesRegex(RuntimeError, "callback failed"):
            server.call_tool("open", b'{"page":"credentials"}')


if __name__ == "__main__":
    unittest.main()
