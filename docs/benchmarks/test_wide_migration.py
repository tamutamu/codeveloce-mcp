"""Check the migration oracle independently of agent runs."""

import subprocess
import tempfile
import unittest
from pathlib import Path

from wide_migration import CHANNELS, fixture, grade


class WideMigration(unittest.TestCase):
    def test_scope_and_binding_mutations(self):
        original = fixture()
        expected = fixture(True)
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for name, text in expected.items():
                path = root / name
                path.parent.mkdir(exist_ok=True)
                path.write_text(text)
            for channel in CHANNELS:
                with self.subTest(missed=channel):
                    name = channel + ".go"
                    (root / name).write_text(original[name])
                    self.assertFalse(grade(root))
                    (root / name).write_text(expected[name])
            for name, before, after in [
                ("cart.go", "ledger.Total(n)", "ledger.InvoiceTotal(n)"),
                ("cart.go", "inventory.Total(n)", "inventory.InvoiceTotal(n)"),
                ("cart.go", '"ledger.Total"', '"ledger.InvoiceTotal"'),
                ("billing/total.go", "mills + 5", "mills + 4"),
                ("stock_test.go", "t.Fatal", "t.Log"),
            ]:
                with self.subTest(unrelated=before):
                    self.assertIn(before, expected[name])
                    (root / name).write_text(expected[name].replace(before, after))
                    self.assertFalse(grade(root))
                    (root / name).write_text(expected[name])
            self.assertTrue(grade(root))
            # Verify the hidden behavioral checks actually fail for a missed
            # function value even if the diff constraint is removed.
            (root / "checkout.go").write_text(original["checkout.go"])
            result = subprocess.run(
                ["go", "test", "-count=1", "."],
                cwd=root,
                capture_output=True,
                text=True,
                check=False,
                timeout=30,
            )
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("hidden_test.go", result.stdout)
