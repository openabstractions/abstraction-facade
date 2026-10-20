"""serve_owned announces, leases and withdraws as Go appmodelhost.ServeOwned does
(rulings 2026-11-24 appmodel-abi, 5)."""
import io
import json
import os
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from unittest.mock import patch

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "tests"))
from personfolders import setUpModule, tearDownModule  # noqa: E402,F401 (per-user folders in a stand-in)

import abstraction.facade as wire  # noqa: E402
from abstraction.facade import Scope  # noqa: E402
from appmodel import _native_mcp, serve_owned  # noqa: E402

native_case = unittest.skipUnless(os.environ.get("OA_APPMODEL_TEST_LIBRARY"), "native companion fixture not supplied")


class Binding:
    def with_waiting(self, *, deadline=None, cancellation=None):
        return self


class Machine:
    def __init__(self):
        self.resolved = []

    def resolve_service(self, contract, *, guarantees=(), scope=Scope.ANY):
        self.resolved.append((contract, scope))
        return Binding()


class Applications:
    """The applications@3 owner: records every Announce and Withdraw."""

    def __init__(self, answer):
        self.answer, self.announced, self.withdrawn = answer, [], []

    def client(self, transport):
        owner = self

        class Client:
            def announce(self, key, presence):
                owner.announced.append((key, presence))
                return owner.answer(presence)

            def withdraw(self, application, instance):
                owner.withdrawn.append((application, instance))
                return wire.ApplicationChange(outcome=wire.ApplicationOutcome.APPLIED, instance=instance)
        return Client()


class ServeOwned(unittest.TestCase):
    @native_case
    def test_service_issued_instance_declares_serves_and_withdraws(self):
        owner = Applications(lambda p: wire.ApplicationChange(outcome=wire.ApplicationOutcome.APPLIED, instance="service-issued"))
        machine, declared = Machine(), []

        def declare(registry):
            declared.append(registry.instance)
            registry.kind("item")
            registry.command("item.set", lambda call: {}, "edit")
            registry.context("document", lambda: ([], {}))
        stdin = io.BytesIO(b'{"jsonrpc":"2.0","id":1,"method":"tools/list"}\n\n')
        stdout = io.BytesIO()
        stdout.close = lambda: None
        with patch.object(_native_mcp.native, "ApplicationsClient", owner.client):
            serve_owned(machine, "fixture", "0", declare, stdin=stdin, stdout=stdout,
                        library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
        self.assertEqual(machine.resolved, [("abstraction.facade/applications@3", Scope.LOCAL)])
        self.assertEqual(len(owner.announced), 1)
        key, presence = owner.announced[0]
        self.assertTrue(key.startswith("a3."))
        self.assertEqual((presence.application, presence.instance, presence.lease_ms, presence.interfaces, presence.contexts),
                         ("fixture", "", 30000, [], []))
        self.assertEqual(declared, ["service-issued"])
        self.assertEqual(owner.withdrawn, [("fixture", "service-issued")])
        answer = json.loads(stdout.getvalue().splitlines()[0])
        self.assertIn("item.set", [tool["name"] for tool in answer["result"]["tools"]])

    def test_refused_or_uncertain_announcement_creates_no_host(self):
        for refused in (True, False):
            lost = ConnectionError("lost initial reply")

            def answer(presence):
                if refused:
                    return wire.ApplicationChange(outcome=wire.ApplicationOutcome.FORBIDDEN, reason="proof")
                raise lost
            owner = Applications(answer)
            with patch.object(_native_mcp.native, "ApplicationsClient", owner.client), \
                    patch.object(_native_mcp, "Registry", side_effect=AssertionError("host created")):
                with self.assertRaises(Exception) as caught:
                    serve_owned(Machine(), "fixture", "0", None, stdin=io.BytesIO(b""), stdout=io.BytesIO())
            self.assertEqual((len(owner.announced), owner.withdrawn), (1, []))
            if not refused:
                self.assertIs(caught.exception, lost)

    @native_case
    def test_failed_renewal_retires_the_host_and_withdraws(self):
        calls = []

        def answer(presence):
            calls.append(presence.instance)
            if presence.instance:
                return wire.ApplicationChange(outcome=wire.ApplicationOutcome.STALE)
            return wire.ApplicationChange(outcome=wire.ApplicationOutcome.APPLIED, instance="kept")
        owner = Applications(answer)
        read, write = os.pipe()
        stdin = os.fdopen(read, "rb")
        stdout = io.BytesIO()
        done = []
        with patch.object(_native_mcp.native, "ApplicationsClient", owner.client), \
                patch.object(_native_mcp, "_RENEW_SECONDS", .05):
            worker = threading.Thread(target=lambda: done.append(self._serve(owner, stdin, stdout)))
            worker.start()
            worker.join(10)
        os.close(write)
        self.assertFalse(worker.is_alive())
        self.assertEqual(calls, ["", "kept"])
        self.assertIsInstance(done[0], RuntimeError)
        self.assertEqual(owner.withdrawn, [("fixture", "kept")])

    def test_shared_interpreter_refusal_names_the_host_kit_and_serves_nothing(self):
        owner = Applications(lambda p: wire.ApplicationChange(outcome=wire.ApplicationOutcome.FORBIDDEN, reason="script_host"))
        with patch.object(_native_mcp.native, "ApplicationsClient", owner.client), \
                patch.object(_native_mcp, "Registry", side_effect=AssertionError("host created")):
            with self.assertRaisesRegex(RuntimeError, "script_host.*host kit"):
                serve_owned(Machine(), "fixture", "0", None, stdin=io.BytesIO(b"{}\n"), stdout=io.BytesIO())
        self.assertEqual((len(owner.announced), owner.withdrawn), (1, []))

    def _serve(self, owner, stdin, stdout):
        try:
            serve_owned(Machine(), "fixture", "0", None, stdin=stdin, stdout=stdout,
                        library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
        except Exception as error:
            return error
        return None


# A child that serves one command through the given runtime and prints the
# refusal it gets. It runs under the interpreter the test names.
_CHILD = r"""
import os, sys
from abstraction.facade.client import Machine
from abstraction.ipc import ServerExpectation
from appmodel import serve_owned

def declare(registry):
    registry.kind("item")
    registry.command("item.set", lambda call: {}, "edit")
    registry.context("document", lambda: ([], {}))

machine = Machine(os.environ["OA_TEST_ENDPOINT"], server=ServerExpectation.current_account(os.environ["OA_TEST_RUNTIME"]))
try:
    serve_owned(machine, "appmodel-python-fixture", "0", declare, stdin=open(os.devnull, "rb"),
                stdout=sys.stdout.buffer, library=os.environ["OA_APPMODEL_TEST_LIBRARY"])
except Exception as error:
    print("REFUSED " + str(error), flush=True)
else:
    print("SERVED", flush=True)
"""


@unittest.skipUnless(sys.platform == "win32" and os.environ.get("OA_APPMODEL_TEST_RUNTIME")
                     and os.environ.get("OA_APPMODEL_TEST_LIBRARY") and os.environ.get("ABSTRACTION_IPC_LIBRARY"),
                     "production runtime, App Model library and IPC library not supplied")
class ProductionRuntimeOnWindows(unittest.TestCase):
    """Through the production runtime, serve_owned from a venv or base
    interpreter is refused at Announce with the shared-interpreter refusal,
    and no instance appears (rulings 2026-11-24 generated-only-3, 11)."""

    def setUp(self):
        self.home = tempfile.TemporaryDirectory(prefix="oa-appmodel-runtime-")
        runtime = os.environ["OA_APPMODEL_TEST_RUNTIME"]
        state = os.path.join(self.home.name, "private")
        self.runtime = subprocess.Popen(
            [runtime, "serve", "runtime", "--isolated", "appmodel-%d-%d" % (os.getpid(), time.monotonic_ns()), "--state-dir", state],
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.endpoint, self.lines = None, []
        deadline = time.monotonic() + 60
        while time.monotonic() < deadline and self.runtime.poll() is None:
            line = self.runtime.stdout.readline().decode("utf-8", "replace").strip()
            self.lines.append(line)
            if line.startswith("ABSTRACTION_RUNTIME_ENDPOINT="):
                self.endpoint = line.split("=", 1)[1]
                break
        if self.endpoint is None:
            self.tearDown()
            self.fail("isolated runtime did not start:\n" + "\n".join(self.lines))
        threading.Thread(target=self.runtime.stdout.read, daemon=True).start()

    def tearDown(self):
        if self.runtime.poll() is None:
            # This test owns this exact child and its private state: stop its
            # process tree by the PID it started.
            subprocess.run(["taskkill", "/PID", str(self.runtime.pid), "/T", "/F"], capture_output=True)
            self.runtime.wait(30)
        self.runtime.stdout.close()
        self.home.cleanup()

    def serve(self, interpreter):
        environment = dict(os.environ, OA_TEST_ENDPOINT=self.endpoint)
        environment["OA_TEST_RUNTIME"] = os.environ["OA_APPMODEL_TEST_RUNTIME"]
        result = subprocess.run([interpreter, "-c", _CHILD], env=environment, capture_output=True, timeout=120)
        return result.stdout.decode("utf-8", "replace") + result.stderr.decode("utf-8", "replace")

    def test_base_and_venv_interpreters_are_refused_at_announce(self):
        venv = os.path.join(self.home.name, "venv")
        subprocess.run([sys.executable, "-m", "venv", "--without-pip", venv], check=True, capture_output=True)
        for interpreter in (sys.executable, os.path.join(venv, "Scripts", "python.exe")):
            output = self.serve(interpreter)
            self.assertIn("REFUSED native announcement: forbidden script_host", output, interpreter)
            self.assertIn("host kit", output, interpreter)
            self.assertNotIn("SERVED", output, interpreter)


if __name__ == "__main__":
    unittest.main()
