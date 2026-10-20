"""UB9 complete shared-source accounting; semantics live in cpp/test/appmodel.

The old public collection is retained in Git at f9df8694a and in the scoped
79-case receipt. Its meaningful assertions moved to the one common corpus.
"""
import hashlib
from pathlib import Path
import re
import unittest


class BudgetTest(unittest.TestCase):
    def test_core_and_binding_within_their_budgets(self):
        facade = Path(__file__).resolve().parents[2]
        groups = {
            "common": sorted(p for p in (facade / "cpp/src").iterdir() if p.suffix in {".cpp", ".hpp", ".h"}),
            "headers": sorted((facade / "cpp/include/abstraction/facade").glob("appmodel*.h")),
            "python": sorted(p for p in (facade / "py/appmodel").glob("*.py") if not p.name.startswith("test_") and p.name != "personfolders.py"),
            "component_loader": sorted((facade / "py-native/abstraction_facade_native").rglob("*.py")),
            "javascript": sorted(p for p in (facade / "javascript/appmodel").iterdir() if p.suffix in {".mjs", ".mts", ".cpp", ".hpp", ".h"}),
            "build": [facade / "cpp/CMakeLists.txt"],
        }
        files = {p.relative_to(facade).as_posix(): p for rows in groups.values() for p in rows}
        required = {"cpp/src/appmodel.cpp", "cpp/src/appmodel_json.hpp", "cpp/src/appmodel_lifetime.hpp",
                    "cpp/src/appmodel_mcp.cpp", "cpp/src/appmodel_session.cpp",
                    "cpp/include/abstraction/facade/appmodel.h", "cpp/include/abstraction/facade/appmodel_mcp.h",
                    "py/appmodel/__init__.py", "py/appmodel/core.py", "py/appmodel/mcp.py", "py/appmodel/_native_core.py", "py/appmodel/_native_mcp.py",
                    "py-native/abstraction_facade_native/__init__.py", "javascript/appmodel/addon.cpp",
                    "javascript/appmodel/index.mjs", "javascript/appmodel/index.d.mts", "javascript/appmodel/mcp.mjs",
                    "javascript/appmodel/native.mjs", "cpp/CMakeLists.txt"}
        self.assertFalse(required - files.keys(), "missing runtime modules: " + str(required - files.keys()))
        counts = {name: len(path.read_text(encoding="utf-8").splitlines()) for name, path in files.items()}
        root_cmake = facade.parents[1] / "CMakeLists.txt"
        if root_cmake.is_file():
            body = root_cmake.read_text(encoding="utf-8")
            block = re.search(r'if\(ABSTRACTION_BUILD_TESTS\)\n    # The canonical application-local semantics.*?endif\(\)\n\n?', body, re.S)
            self.assertIsNotNone(block, "canonical native test owner omitted")
            counts["workspace AppModel CMake block"] = len(block[0].splitlines())
        declarations = {name: counts[name] for name in (
            "cpp/include/abstraction/facade/appmodel.h",
            "cpp/include/abstraction/facade/appmodel_mcp.h",
            "cpp/src/appmodel_lifetime.hpp")}
        owned = sum(counts.values())
        declaration_lines = sum(declarations.values())
        other = owned - declaration_lines
        external = facade.parent / "abstraction-identity/javascript/windows_delay_load.cpp"
        external_lines = 0
        if external.is_file():
            self.assertEqual(hashlib.sha256(external.read_bytes()).hexdigest(), "686162c8174b0e2edc9ae22b54c5db1c2bcf0a84870e1adb0db89e30dc2bf337", "shared dependency changed; re-evaluate ownership")
            external_lines = len(external.read_text(encoding="utf-8").splitlines())
        print("FAC-M31 declarations", declaration_lines, "/300", declarations, "; other", other,
              "/3748; complete owned", owned, "/4048; external", {"path":str(external), "lines":external_lines,
              "sha256":hashlib.sha256(external.read_bytes()).hexdigest() if external.is_file() else None},
              "; listed", owned + external_lines, "; old owned 3246", counts)
        self.assertLessEqual(declaration_lines, 300)
        self.assertLessEqual(other, 3748)
        self.assertLessEqual(owned, 4048)


if __name__ == "__main__":
    unittest.main()
