"""The generated one-line Python adoption, abstraction.logging.adopt.start
[LOG-S11, LOG-S17, LOG-S18].

start returns at once: it attaches an AdoptedHandler to the root logger and
installs the generated crash hook, and the sink binds in the background. With
no runtime, check raises the facade's resolution error and close reports the
records that were not delivered.
"""
import contextlib
import io
import json
import logging
import os
import py_compile
import re
import sys
import tempfile
import threading
import time
import unittest
from types import SimpleNamespace
from unittest.mock import patch

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "tests"))
from personfolders import setUpModule, tearDownModule  # noqa: E402,F401 (per-user folders in a stand-in)
from abstraction.ipc import FrameError, UNTRUSTED
from abstraction.facade.client import Machine, ResolutionError
from abstraction.facade import Scope
from abstraction.logging.adopt import AdoptedHandler, start
from abstraction.logging.handler import ServiceHandler

SINK, CRASH = "abstraction.logging/sink@1", "abstraction.logging/crash@1"
README = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "abstraction-logging", "README.md")


class Transport:
    """One resolved binding: write_frame for the sink, exchange_frame for the crash service."""

    def __init__(self, contract, frames):
        self.contract, self.frames = contract, frames

    def write_frame(self, frame):
        self.frames.append(json.loads(frame))

    def exchange_frame(self, frame):
        self.frames.append(json.loads(frame))
        return json.dumps({"version": 1, "service": self.contract, "method": "Report", "ok": True,
                           "payload": {"value": "recorded"}}).encode()


class FakeMachine:
    def __init__(self, refuse=()):
        self.frames, self.resolved, self.refuse = [], [], refuse

    def resolve_service(self, contract, *, guarantees=(), scope=Scope.ANY):
        self.resolved.append((contract, scope))
        if contract in self.refuse:
            raise ResolutionError("unavailable", contract.split("/")[0], contract, "the installed runtime")
        return Transport(contract, self.frames)

    def sent(self, contract):
        return [frame["arguments"] for frame in self.frames if frame["service"] == contract]


class SlowMachine(FakeMachine):
    """A stand-in runtime that answers each resolution delay seconds late, as one
    proving a program it has not seen before."""

    def __init__(self, delay):
        super().__init__()
        self.delay = delay

    def resolve_service(self, contract, **options):
        time.sleep(self.delay)
        return super().resolve_service(contract, **options)


class AdoptionTests(unittest.TestCase):
    def setUp(self):
        root = logging.getLogger()
        saved = list(root.handlers), root.level, sys.excepthook, threading.excepthook

        def restore():
            for handler in list(root.handlers):
                if handler not in saved[0]:
                    root.removeHandler(handler)
                    handler.close()
            root.handlers[:] = saved[0]
            root.setLevel(saved[1])
            sys.excepthook, threading.excepthook = saved[2], saved[3]
        self.addCleanup(restore)
        root.handlers[:] = []
        root.setLevel(logging.WARNING)
        self.earlier = []
        sys.excepthook = lambda *info: self.earlier.append(info)
        self.hooks = sys.excepthook, threading.excepthook
        self.exits = []
        registered = patch("atexit.register", side_effect=self.exits.append)
        registered.start()
        self.addCleanup(registered.stop)

    def test_no_runtime_start_returns_and_close_reports_the_record(self):
        def refuse(**options):
            raise FrameError(UNTRUSTED, "installed runtime selection failed")
        library = SimpleNamespace(select_runtime=refuse, runtime_endpoint=lambda: "resolver")
        stderr = io.StringIO()
        with patch("abstraction.facade.client.unsupported_platform", return_value=None), \
                contextlib.redirect_stderr(stderr):
            began = time.monotonic()
            handler = start("no-runtime", machine=Machine(library=library))
            self.assertLess(time.monotonic() - began, 1)
            self.assertEqual(logging.getLogger().handlers, [handler])
            self.assertNotEqual((sys.excepthook, threading.excepthook), self.hooks)
            logging.getLogger("no-runtime").info("first record")
            with self.assertRaises(ResolutionError) as caught:
                handler.check()
            self.assertEqual((caught.exception.status, caught.exception.contract), ("runtime_unavailable", SINK))
            counts = handler.close()
        self.assertEqual((counts.failed, counts.written, counts.queued), (1, 0, 0))
        self.assertIn("abstraction.logging: 1 records not delivered: service resolution: runtime_unavailable",
                      stderr.getvalue())

    def test_a_runtime_that_answers_late_receives_the_first_record(self):
        machine = SlowMachine(delay=5)
        began = time.monotonic()
        handler = start("first-run", machine=machine)
        logging.getLogger("first-run").info("first record")
        self.assertLess(time.monotonic() - began, 1)
        stderr = io.StringIO()
        with contextlib.redirect_stderr(stderr):
            counts = handler.close()
        self.assertGreaterEqual(time.monotonic() - began, 5)
        self.assertEqual((counts.written, counts.failed), (1, 0))
        [written] = machine.sent(SINK)
        self.assertEqual(written["record"]["msg"], "first record")
        self.assertNotIn("service unreachable", stderr.getvalue())

    def test_start_attaches_the_handler_and_installs_the_crash_hook(self):
        machine = FakeMachine()
        handler = start("adopt-test", machine=machine)
        self.assertIsInstance(handler, ServiceHandler)
        self.assertIsInstance(handler, AdoptedHandler)
        root = logging.getLogger()
        self.assertEqual((root.handlers, root.level), ([handler], logging.INFO))
        logging.getLogger("adopt-test").info("first record")
        handler.check()
        try:
            raise ValueError("forced")
        except ValueError:
            info = sys.exc_info()
        sys.excepthook(*info)
        # The crash hook delivers the queued record before it reports.
        self.assertEqual([frame["service"] for frame in machine.frames], [SINK, CRASH])
        [written] = machine.sent(SINK)
        self.assertEqual((written["record"]["msg"], written["record"]["level"]), ("first record", 0))
        self.assertEqual(written["record"]["identity"][0]["program"], "adopt-test")
        [crash] = machine.sent(CRASH)
        self.assertEqual((crash["crash"]["kind"], crash["crash"]["value"], crash["crash"]["program"]),
                         ("exception", "ValueError: forced", "adopt-test"))
        self.assertEqual(self.earlier, [info])
        self.assertEqual(len(self.exits), 1)
        self.exits[0]()
        self.assertEqual(root.handlers, [])
        self.assertEqual(handler.counts().written, 1)

    def test_a_root_with_handlers_keeps_its_level(self):
        own = logging.NullHandler()
        logging.getLogger().addHandler(own)
        handler = start("adopt-test", machine=FakeMachine())
        self.assertEqual(logging.getLogger().handlers, [own, handler])
        self.assertEqual(logging.getLogger().level, logging.WARNING)

    def test_a_runtime_without_the_crash_service_keeps_the_sink(self):
        machine = FakeMachine(refuse=(CRASH,))
        handler = start("adopt-test", machine=machine)
        self.assertEqual(logging.getLogger().handlers, [handler])
        logging.getLogger("adopt-test").info("first record")
        handler.check(5)
        deadline = time.monotonic() + 5
        while len(machine.sent(SINK)) < 2 and time.monotonic() < deadline:
            handler.flush(1)
        first, warning = machine.sent(SINK)
        self.assertEqual(first["record"]["msg"], "first record")
        self.assertEqual((warning["record"]["msg"], warning["record"]["level"]),
                         (CRASH + " not offered (unavailable); crashes are not reported", 4))

    def test_readme_python_snippet_compiles(self):
        with open(README, encoding="utf-8") as readme:
            text = readme.read()
        found = re.search(r"<!-- adoption: python -->\s*```python\n(.*?)```", text, re.S)
        self.assertIsNotNone(found, "README.md has no python adoption block")
        snippet = found.group(1)
        with tempfile.TemporaryDirectory(prefix="adoption-") as folder:
            path = os.path.join(folder, "snippet.py")
            with open(path, "w", encoding="utf-8") as out:
                out.write(snippet)
            py_compile.compile(path, cfile=os.path.join(folder, "snippet.pyc"), doraise=True)
        self.assertIn("from abstraction.logging.adopt import start", snippet)
        statements = [line for line in snippet.splitlines() if line and not line.startswith(("import ", "from "))]
        self.assertEqual(statements[0], 'start("my-app")')


if __name__ == "__main__":
    unittest.main()
