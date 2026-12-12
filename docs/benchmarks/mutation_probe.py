"""Ask the MCP for direct tests of edited Go symbols and challenge them using go test -overlay."""

import argparse
import json
import os
import subprocess
import tempfile
import time
from pathlib import Path

from freshness import ROOT, Client

CONTEXT = "internal/mcpserver/freshness.go"
REVIEW = "internal/tools/review.go"
CASES = [
    (CONTEXT, "history.update", 'changes, "+"+k', 'changes, "-"+k'),
    (CONTEXT, "history.update", 'changes, "-"+k', 'changes, "+"+k'),
    (CONTEXT, "history.update", 'changes, "~"+k', 'changes, "+"+k'),
    (CONTEXT, "history.update", "n > 5", "n > 6"),
    (
        CONTEXT,
        "history.update",
        "current.answer = next",
        "current.answer = prev.answer",
    ),
    (CONTEXT, "history.remember", "historyLimit-1", "historyLimit"),
    (CONTEXT, "answerDigest", "|| meta.SourceTruncated", "|| false"),
    (CONTEXT, "answerDigest", "[]byte(strings.TrimSpace(loc.Preview))", '[]byte("")'),
    (REVIEW, "reviewDeclarations", 'id.Name + "." + key', 'id.Name + "_" + key'),
    (REVIEW, "reviewDeclarations", "pos.Line, len", "pos.Line+1, len"),
]


def run(package, tests, overlay=None):
    cmd = [
        "go",
        "test",
        "-json",
        "-count=1",
        "-run",
        "^(" + "|".join(tests or []) + ")$",
        "./" + package,
    ]
    if tests is None:
        del cmd[4:6]
    if overlay:
        cmd.insert(2, "-overlay=" + str(overlay))
    result = subprocess.run(
        cmd,
        cwd=ROOT,
        text=True,
        capture_output=True,
        check=False,
        timeout=90,
        env={**os.environ, "CODEVELOCE_REAL_LSP": ""},
    )
    outcomes = {}
    for line in result.stdout.splitlines():
        event = json.loads(line)
        if (
            event.get("Test")
            and (tests is None or event["Test"] in tests)
            and event["Action"] in ("pass", "fail", "skip")
        ):
            outcomes[event["Test"]] = event["Action"]
    if (
        not outcomes
        or (
            tests is not None
            and (set(outcomes) != set(tests) or "skip" in outcomes.values())
        )
        or (result.returncode != 0) != ("fail" in outcomes.values())
    ):
        raise RuntimeError(
            f"invalid run for {package}: {outcomes} {result.stderr[:250]}"
        )
    return sorted(k for k, v in outcomes.items() if v == "fail")


def measure(client, tmp, compare, original):
    packages = set()
    cache = {}
    for i, (file, symbol, old, new) in enumerate(CASES, 1):
        src = ROOT / file
        text = src.read_text()
        if text.count(old) != 1:
            raise ValueError(f"mutation {i} no longer unique")
        package = str(Path(file).parent)
        if compare and package not in packages:
            if run(package, None):
                raise RuntimeError(f"failing package {package}")
            packages.add(package)
        if (file, symbol) not in cache:
            result = json.loads(
                client.call("get_incoming_calls", path=file, symbol_path=symbol)
            )
            if not result["meta"]["complete"]:
                raise ValueError("incomplete calls")
            tests = sorted(
                {
                    c["name"].split(".")[-1]
                    for c in result["calls"]
                    if c["path"].endswith("_test.go")
                    and not (
                        original and c["path"].endswith("/freshness_delta_test.go")
                    )
                    and str(Path(c["path"]).parent) == package
                    and c["name"].split(".")[-1].startswith("Test")
                }
            )
            if not tests or run(package, tests):
                raise RuntimeError(f"no green baseline for {symbol}")
            cache[file, symbol] = tests
        tests = cache[file, symbol]
        mutant = tmp / "mutant.go"
        mutant.write_text(text.replace(old, new))
        overlay = tmp / "overlay.json"
        overlay.write_text(json.dumps({"Replace": {str(src): str(mutant)}}))
        modes = ["selected", "package"] if compare else ["selected"]
        measurements = {}
        for mode in modes if i % 2 else reversed(modes):
            start = time.monotonic()
            failed = run(package, tests if mode == "selected" else None, overlay)
            measurements[mode] = {
                "failed": failed,
                "seconds": round(time.monotonic() - start, 3),
            }
        print(
            json.dumps(
                {
                    "id": i,
                    "symbol": symbol,
                    "selected": tests,
                    "results": measurements,
                }
            ),
            flush=True,
        )


def main():
    parser = argparse.ArgumentParser()
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--compare", action="store_true")
    mode.add_argument(
        "--original",
        action="store_true",
        help="Exclude the three regression tests added after the initial probe",
    )
    args = parser.parse_args()
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "server"
        subprocess.run(
            ["go", "build", "-o", binary, "./cmd/codeveloce-mcp"], cwd=ROOT, check=True
        )
        with subprocess.Popen(
            [binary, "--workspace", ROOT, "--result-format", "text"],
            cwd=ROOT,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
        ) as process:
            try:
                measure(Client(process), Path(tmp), args.compare, args.original)
            finally:
                process.stdin.close()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    raise


if __name__ == "__main__":
    main()
