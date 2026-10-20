"""FFI ownership controls; native semantic scenarios live in the common corpus."""
import ctypes
import os
import sys
import threading
import unittest
from unittest.mock import patch

from abstraction.facade import appmodel as rec
from abstraction.facade import applications as applications
from abstraction.facade import registration
from appmodel import Registry, Server
from appmodel import _native_core
native_case = unittest.skipUnless(os.environ.get("OA_APPMODEL_TEST_LIBRARY"), "native companion fixture not supplied")


class BindingControls(unittest.TestCase):
    @native_case
    def test_fault_completion_and_partial_construction_release_only_local_tokens(self):
        registry = Registry("callback-fixture", extensions=("undo",), library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
        registry.kind("item")
        def config(names):
            return {"application":"fixture", "verbs":[registration.ActivationVerb(name=name, class_="reveal", input_schema=b"{}") for name in names],
                    "handlers":{name:lambda raw: applications.HostActivationResult(outcome="applied") for name in names}}
        keeper = Server(registry, activation=config(["open"]))
        baseline = len(registry._callbacks)
        for _ in range(16):
            with self.assertRaises(ValueError):
                Server(registry, activation=config(["open", "Bad"]))
            self.assertEqual((len(registry._callbacks), len(registry._sessions)), (baseline, 1))
        context = registry.context("document", lambda: ([], {}))
        registry._read_callback = lambda ctx: rec.ContextSnapshot(context=ctx.ref(), outcome="exhausted", entities=[rec.Entity(id="x", kind="item", properties=b"{}")])
        with self.assertRaisesRegex(RuntimeError, "callback failed"):
            registry.read(rec.ReadRequest(context=context.ref(), limit=1024))
        self.assertEqual(registry._lib.pending(registry._handle), 0)
        entered = []
        def apply(call):
            entered.append(True)
            call.undo = lambda: None
            context._read_state = lambda: (_ for _ in ()).throw(ValueError("projection fixture"))
            return {}
        registry.command("item.edit", apply, "edit", undoable=True)
        baseline = len(registry._callbacks)
        with self.assertRaisesRegex(RuntimeError, "callback failed"):
            registry.call("item.edit", rec.Invocation(context=context.ref(), arguments=b"{}", mode="apply", expected_revision=context.revision, idempotency_key="fault"))
        self.assertEqual(entered, [True])
        self.assertEqual((len(registry._callbacks), len(registry._undo_owners)), (baseline, 0))
        keeper.retire()
        registry._pump()
        context.close()
        registry.close()
        registry.dispose()

    def test_missing_optional_component_is_explicit_and_does_not_load(self):
        with patch.dict(sys.modules, {"abstraction_facade_native": None}), patch("ctypes.CDLL", side_effect=AssertionError("native load")):
            with self.assertRaisesRegex(RuntimeError, "native component unavailable"):
                Registry("fixture")

    def test_wrong_component_abi_refuses_before_instance_creation(self):
        class Function:
            def __init__(self, value): self.value = value
            def __call__(self, *args): return self.value
        class WrongLibrary:
            def __getattr__(self, name):
                if name == "oa_appmodel_create":
                    return Function(99)
                return Function(1 if name == "oa_appmodel_abi_version" else 0)
        with patch("ctypes.CDLL", return_value=WrongLibrary()):
            with self.assertRaisesRegex(RuntimeError, "unsupported packaged AppModel ABI"):
                _native_core.Library("explicit-fixture")

    @native_case
    def test_callback_runs_on_requesting_thread_and_keeps_exact_argument_span(self):
        registry = Registry("ffi-fixture", library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
        state = {"value": 0}
        seen = []
        registry.kind("item", {"type":"object", "properties":{"value":{"type":"integer"}}})
        def apply(call):
            seen.append((threading.get_ident(), call.arguments_raw))
            state["value"] = call.arguments["value"]
            call.commit()
        registry.command("item.edit", apply, "edit", {"type":"object", "properties":{"value":{"type":"integer"}}})
        context = registry.context("document", lambda: ([{"id":"one", "kind":"item", "properties":dict(state)}], {}))
        answer = []
        def request():
            answer.append(registry.call("item.edit", rec.Invocation(context=context.ref(), arguments=b'{ "value" : 1.0 }',
                mode=rec.InvokeMode.APPLY, expected_revision=context.revision, idempotency_key="one")))
        worker = threading.Thread(target=request)
        worker.start()
        worker.join(2)
        self.assertFalse(worker.is_alive())
        self.assertEqual(str(answer[0].outcome), "applied")
        self.assertEqual(seen, [(worker.ident, b'{ "value" : 1.0 }')])
        context.close()
        registry.close()
        registry.dispose()

    @native_case
    def test_idle_outstanding_request_waits_on_the_handle_without_polling(self):
        """ABI3: a request waits on the core's wait handle. While an
        app_changes wait is outstanding and idle the binding calls next only
        a bounded number of times, and a commit or the deadline wakes it."""
        import time
        registry = Registry("wait-fixture", library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
        registry.kind("item")
        state = {"value": 0}
        context = registry.context("document", lambda: ([{"id": "one", "kind": "item", "properties": dict(state)}], {}))
        calls = []
        native_next = registry._lib.next
        def counted(*args):
            calls.append(threading.get_ident())
            return native_next(*args)
        registry._lib.next = counted
        revision = context.revision
        answer = []
        def wait(ms, after):
            answer.append(registry.changes(rec.ChangesRequest(context=context.ref(), after_revision=after, wait_ms=ms)))
        worker = threading.Thread(target=wait, args=(20000, revision))
        cpu = time.process_time()
        worker.start()
        worker.join(0.5)  # product wait: the idle window in which a 10 ms poll would call next about fifty times
        self.assertTrue(worker.is_alive())
        waiting = [ident for ident in calls if ident == worker.ident]
        # A 10 ms poll would call next about fifty times here.
        self.assertLessEqual(len(waiting), 4, waiting)
        self.assertLess(time.process_time() - cpu, 0.2)
        state["value"] = 1
        started = time.monotonic()
        context.commit()
        worker.join()
        self.assertFalse(worker.is_alive())
        self.assertLess(time.monotonic() - started, 1)
        self.assertEqual(len(answer[0].changes), 1)
        started = time.monotonic()
        quiet = threading.Thread(target=wait, args=(100, context.revision))
        quiet.start()
        quiet.join()
        self.assertFalse(quiet.is_alive())
        self.assertGreaterEqual(time.monotonic() - started, 0.09)
        self.assertEqual(len(answer[1].changes), 0)
        context.close()
        registry.close()
        registry.dispose()

    @native_case
    def test_accepted_job_refuses_disposal_until_reporting_finishes(self):
        registry = Registry("job-fixture", extensions=("async",), library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
        registry.kind("item")
        jobs = []
        def start(call):
            job = call.context.start_job()
            jobs.append(job)
            return job
        registry.command("item.start", start, "spend", long_running=True)
        context = registry.context("document", lambda: ([], {}))
        answer = registry.call("item.start", rec.Invocation(context=context.ref(), arguments=b"{}",
            mode=rec.InvokeMode.APPLY, idempotency_key="job"))
        self.assertEqual(str(answer.outcome), "accepted")
        registry.close()
        with self.assertRaisesRegex(RuntimeError, "still owned"):
            registry.dispose()
        jobs[0].finish({"done": True})
        context.close()
        registry.dispose()

    @native_case
    def test_native_proposal_notice_delivers_the_existing_application_hook(self):
        registry = Registry("proposal-fixture", extensions=("proposal",), library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
        registry.kind("item")
        registry.command("item.edit", lambda call: "Preview" if call.mode == "propose" else {}, "edit", proposable=True)
        context = registry.context("document", lambda: ([], {}))
        shown = []
        registry.on_proposal = lambda *values: shown.append(values)
        server = Server(registry)
        invocation = rec.to_json(rec.Invocation(context=context.ref(), arguments=b'{ "value" : 1 }', mode=rec.InvokeMode.PROPOSE))
        answer = server.handle(b'{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"item.edit","arguments":' + invocation + b'}}')
        result = answer["result"]["structuredContent"]
        self.assertEqual(result["outcome"], "proposed")
        self.assertEqual(shown, [(context, result["proposal"], "item.edit", {"value":1}, "Preview")])
        context.close()
        registry.close()
        registry.dispose()

    @native_case
    def test_public_constructor_prefix_and_commit_result_are_native_projections(self):
        registry = Registry("public-fixture", library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
        registry.kind("item")
        for name, expected in (("Bad", "name:Bad"), ("absent.x", "kind:absent.x"), ("item.x", "class:item.x")):
            with self.subTest(name=name), self.assertRaisesRegex(ValueError, "^" + expected + "$"):
                registry.command(name, lambda call: {}, "unknown")
        state = {"value":0}
        context = registry.context("document", lambda: ([{"id":"one","kind":"item","properties":dict(state)}], {}))
        self.assertIsNone(context.commit())
        state["value"] = 1
        self.assertIsInstance(context.commit(), list)
        self.assertIsNone(context.commit())
        server = Server(registry)
        self.assertIsInstance(server.call_tool("app_describe", b"{}"), rec.DescriptionResult)
        registry.command("item.echo", lambda call: {"unicode":"雪🙂", "exact":9007199254740993}, "read")
        answer = server.call_tool("item.echo", rec.to_json(rec.Invocation(context=context.ref(), arguments=b"{}", mode="apply", expected_revision=context.revision)))
        self.assertEqual(answer.effects, '{"unicode":"雪🙂","exact":9007199254740993}'.encode("utf-8"))
        activated = applications.HostActivationResult(outcome="applied", reason="")
        seen = []
        activation = {"application":"fixture", "verbs":[registration.ActivationVerb(name="open", class_="reveal", input_schema=b"{}")],
                      "handlers":{"open":lambda raw: seen.append(raw) or activated}}
        carrier = Server(registry, activation=activation)
        payload = '{ "unicode":"雪🙂" }'.encode("utf-8")
        self.assertEqual(carrier.call_tool("open", payload), activated)
        self.assertEqual(seen, [payload])
        context.close()
        registry.close()
        registry.dispose()


if __name__ == "__main__":
    unittest.main()
