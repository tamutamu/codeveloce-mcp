"""Revert one migrated use at a time, checking semantic and behavioral detection."""

import subprocess
import tempfile
import unittest
from pathlib import Path

from agent_freshness import FILES, LATE, ORACLE
from freshness import ROOT, Client


class MigrationMutants(unittest.TestCase):
    def test_missing_use(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "shop"
            binary = Path(tmp) / "server"
            subprocess.run(
                ["go", "build", "-o", binary, "./cmd/codeveloce-mcp"],
                cwd=ROOT,
                check=True,
            )
            for name, content in {**FILES, "settlement.go": LATE}.items():
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text(content)
            with subprocess.Popen(
                [binary, "--workspace", root, "--result-format", "readable"],
                cwd=root,
                text=True,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
            ) as process:
                try:
                    self.exercise(root, Client(process))
                finally:
                    process.stdin.close()
                    try:
                        process.wait(timeout=10)
                    except subprocess.TimeoutExpired:
                        process.kill()
                        raise

    def exercise(self, root, client):
        def test():
            return subprocess.run(
                ["go", "test", "-count=1", "."],
                check=False,
                cwd=root,
                timeout=30,
                text=True,
                capture_output=True,
            )

        args = {"path": "billing/total.go", "symbol_path": "Total"}
        client.call(
            "rename_symbol", **args, new_name="InvoiceTotal", uses_only=True, apply=True
        )
        oracle = root / "oracle_test.go"
        oracle.write_text(ORACLE)
        self.assertEqual(test().returncode, 0)
        for name in ["shop.go", "export.go", "quote.go", "settlement.go"]:
            with self.subTest(name=name):
                path = root / name
                clean = path.read_text()
                self.assertEqual(clean.count(".InvoiceTotal"), 1)
                client.call("find_references", **args)
                self.assertNotIn(
                    "Context changed", client.call("check_errors", paths=[name])
                )
                path.write_text(clean.replace(".InvoiceTotal", ".Total"))
                try:
                    message = client.call("check_errors", paths=[name])
                    self.assertIn("0 error(s)", message)
                    self.assertIn("+" + name + ":", message)
                    oracle.write_text(ORACLE.replace("1,4,5,6,14,15,26,10005", "10,20"))
                    self.assertEqual(test().returncode, 0)
                    oracle.write_text(ORACLE)
                    result = test()
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("missed migration", result.stdout)
                finally:
                    path.write_text(clean)

        # A stale-reference check alone cannot establish behavior.
        api = root / args["path"]
        clean = api.read_text()
        client.call("find_references", **args)
        for offset in (4, 6):
            with self.subTest(offset=offset):
                api.write_text(clean.replace("mills + 5", f"mills + {offset}"))
                try:
                    message = client.call("check_errors", paths=[args["path"]])
                    self.assertIn("0 error(s)", message)
                    self.assertNotIn("Context changed", message)
                    result = test()
                    self.assertNotEqual(result.returncode, 0)
                    self.assertIn("missed migration", result.stdout)
                finally:
                    api.write_text(clean)
