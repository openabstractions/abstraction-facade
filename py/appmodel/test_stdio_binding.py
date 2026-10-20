"""UB8 process/stdio receiving against the selected native component."""
import json
import os
from pathlib import Path
import subprocess
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent / "tests"))
from personfolders import setUpModule, tearDownModule  # noqa: E402,F401 (per-user folders in a stand-in)


@unittest.skipUnless(os.environ.get("OA_APPMODEL_TEST_LIBRARY"), "native companion fixture not supplied")
class StdioBindingTest(unittest.TestCase):
    def test_owned_child_roundtrip_and_eof(self):
        fixture = Path(__file__).parent / "testdata" / "fixture_app.py"
        frames = [b'{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}',
                  b'{"jsonrpc":"2.0","id":2,"method":"tools/list"}']
        completed = subprocess.run([sys.executable, "-B", str(fixture)], input=b"\n".join(frames)+b"\n",
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=10, check=False)
        self.assertEqual(completed.returncode, 0, completed.stderr.decode(errors="replace"))
        replies = {row["id"]: row for row in map(json.loads, completed.stdout.splitlines()) if "id" in row}
        self.assertEqual(replies[1]["result"]["protocolVersion"], "2025-06-18")
        self.assertIn("node.set_widget", [tool["name"] for tool in replies[2]["result"]["tools"]])


if __name__ == "__main__":
    unittest.main()
