import json
import tempfile
import unittest
from pathlib import Path

from productivity import analyze, compare, events


class ProductivityTests(unittest.TestCase):
    def test_overlapping_calls_and_idle(self):
        counts = analyze(
            [
                (0, "user", "fix"),
                (1, "call", ("a", "Bash", "rg needle")),
                (2, "call", ("b", "Read", "private")),
                (5, "end", ("b", False)),
                (6, "end", ("a", None)),
                (307, "usage", None),
                (320, "user", "benchmark"),
                (323, "call", ("c", "Edit", "private")),
            ],
            daily=True,
        )
        self.assertEqual(sum(r["seconds"] for r in counts.values()), 323)
        self.assertEqual(counts["reply"]["seconds"], 13)
        self.assertEqual(counts["admin"]["seconds"], 3)
        self.assertEqual(counts["idle"]["seconds"], 301)
        self.assertNotIn("tokens", counts["search"])
        self.assertNotIn("known", counts["search"])
        self.assertNotIn("private", json.dumps(counts))

    def test_repair_until_success(self):
        counts = analyze(
            [
                (0, "call", ("a", "Bash", "go test")),
                (1, "end", ("a", True)),
                (2, "call", ("b", "Edit", "")),
                (3, "end", ("b", False)),
                (4, "call", ("c", "Bash", "go test")),
                (5, "end", ("c", False)),
                (6, "call", ("d", "Read", "")),
            ]
        )
        self.assertEqual(counts["verify"]["failed"], 1)
        self.assertEqual(counts["rework"]["tools"], 2)
        self.assertEqual(counts["read"]["tools"], 1)

    def test_usage_once_per_message(self):
        record = {
            "type": "assistant",
            "timestamp": "2026-01-01T00:00:00Z",
            "message": {
                "id": "one",
                "content": [],
                "usage": {
                    "input_tokens": 2,
                    "cache_read_input_tokens": 3,
                    "output_tokens": 1,
                },
            },
        }
        with tempfile.TemporaryDirectory() as folder:
            path = Path(folder) / "trace.jsonl"
            path.write_text((json.dumps(record) + "\n") * 2)
            self.assertEqual(analyze(events(path))["other"]["tokens"], 6)

    def test_failure_affects_accuracy_only_in_paired_summary(self):
        row = {
            "first": True,
            "pass": True,
            "seconds": 10,
            "tokens": 20,
            "usd": None,
            "used": False,
        }
        result = compare(
            {
                "baseline": {1: row, 2: row},
                "mcp": {
                    1: {**row, "seconds": 5, "tokens": 10},
                    2: {**row, "first": False, "pass": False},
                },
            }
        )
        self.assertEqual(result["baseline"]["first_lost"], 1)
        self.assertEqual(result["baseline"]["both_pass"], 1)
        self.assertEqual(result["baseline"]["seconds_change_pct"][0], -50)
        self.assertNotIn("usd", result["baseline"])
