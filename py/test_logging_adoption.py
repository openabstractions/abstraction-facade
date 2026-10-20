"""The generated one-line Python adoption, abstraction.logging.adopt.start
[LOG-S11, LOG-S17, LOG-S18].

start resolves the sink and the crash service through the facade, attaches a
ServiceHandler to the root logger and installs the generated crash hook. With
no runtime it raises the facade's resolution error and installs nothing.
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
import unittest
from types import SimpleNamespace
from unittest.mock import patch

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "tests"))
from personfolders import setUpModule, tearDownModule  # noqa: E402,F401 (per-user folders in a stand-in)
from abstraction.ipc import FrameError, UNTRUSTED
from abstraction.facade.client import Machine, ResolutionError
from abstraction.facade import Scope
from abstraction.logging.adopt import start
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

    def test_no_runtime_raises_the_resolution_error_and_installs_nothing(self):
        def refuse(**options):
            raise FrameError(UNTRUSTED, "installed runtime selection failed")
        library = SimpleNamespace(select_runtime=refuse, runtime_endpoint=lambda: "resolver")
        stderr = io.StringIO()
        with patch("abstraction.facade.client.unsupported_platform", return_value=None), \
                contextlib.redirect_stderr(stderr), self.assertRaises(ResolutionError) as caught:
            start("no-runtime", machine=Machine(library=library))
        self.assertEqual((caught.exception.status, caught.exception.contract), ("runtime_unavailable", SINK))
        self.assertEqual(logging.getLogger().handlers, [])
        self.assertEqual(logging.getLogger().level, logging.WARNING)
        self.assertEqual((sys.excepthook, threading.excepthook), self.hooks)
        self.assertEqual(self.exits, [])
        self.assertEqual(stderr.getvalue(), "")

    def test_start_attaches_the_handler_and_installs_the_crash_hook(self):
        machine = FakeMachine()
        handler = start("adopt-test", machine=machine)
        self.assertIsInstance(handler, ServiceHandler)
        self.assertEqual(machine.resolved, [(SINK, Scope.LOCAL), (CRASH, Scope.LOCAL)])
        root = logging.getLogger()
        self.assertEqual((root.handlers, root.level), ([handler], logging.INFO))
        logging.getLogger("adopt-test").info("first record")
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
        self.assertEqual((sys.excepthook, threading.excepthook), self.hooks)
        handler.flush(5)
        [warning] = machine.sent(SINK)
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
