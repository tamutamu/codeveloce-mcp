"""Plan, run or summarize isolated four-arm trials. No agents start without --run."""
import argparse
import csv
import os
from pathlib import Path
import shutil
from statistics import median
import subprocess
import sys

HERE = Path(__file__).resolve().parent
ARMS = ["baseline", "mcp", "skills", "instructions"]
TASKS = {
    "hono": "hono-plain-refs hono-plain-rename hono-plain-iface hono-plain-symptom hono-plain-contract",
    "typeorm": "ts-plain-refs ts-plain-rename ts-plain-iface ts-bug-snakecase ts-rename-method",
    "hugo": "refs-getorcreate rename-method-plain iface-filewatcher bug-pathparser signature-firstupper",
    "fastapi": "fastapi-refs fastapi-rename fastapi-kwarg fastapi-field-rename fastapi-field-deps",
}


def summarize(root, laps):
    rows = []
    for path in root.rglob("*.csv"):
        if path.parent.name in ("sessions", "results") and ".partial." not in path.name:
            with path.open() as f:
                rows.extend(csv.DictReader(f))
    metrics = {}
    for arm in ARMS:
        trials = [r for r in rows if r["arm"] == arm]
        if {int(r["lap"]) for r in trials} != set(range(1, laps + 1)) or len(trials) != laps:
            print(root, arm, "incomplete", len(trials))
            return
        def total(key):
            return sum(float(r[key]) for r in trials)
        cached = total("cache_read_tokens" if "cache_read_tokens" in trials[0] else "cached_input_tokens")
        created = total("cache_creation_tokens") if "cache_creation_tokens" in trials[0] else None
        regular = total("input_tokens") if created is not None else total("noncached_input_tokens")
        times = [float(r["seconds"]) for r in trials]
        metrics[arm] = dict(
            success=sum(r["passed"] == "True" for r in trials) / laps,
            input=regular + cached + (created or 0), regular=regular, read=cached, created=created,
            output=total("output_tokens"), cost=total("cost_usd") if "cost_usd" in trials[0] else None,
            seconds=median(times), spread=(min(times), max(times)),
            adoption=sum("codeveloce-cli" in r["tools"].split() or int(r["mcp_calls"]) > 0 for r in trials) / laps,
        )
        print(root, arm, metrics[arm])
    old, new = metrics["mcp"], metrics["skills"]
    print("Targets", dict(success=new["success"] >= old["success"], input=new["input"] <= .9 * old["input"],
                          output=new["output"] <= old["output"], seconds=new["seconds"] <= old["seconds"],
                          adoption=new["adoption"] >= .9,
                          cost=None if old["cost"] is None else new["cost"] <= .95 * old["cost"]))


def main():
    parser = argparse.ArgumentParser()
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--run", action="store_true")
    mode.add_argument("--summary", action="store_true")
    parser.add_argument("--out", type=Path, required=True)
    parser.add_argument("--laps", type=int, default=5)
    parser.add_argument("--corpus", nargs="+", choices=TASKS)
    parser.add_argument("--agent", choices=["codex", "claude"])
    args = parser.parse_args()
    if args.laps < 1:
        parser.error("use at least one lap")
    for corpus, tasks in TASKS.items():
        if args.corpus and corpus not in args.corpus:
            continue
        for task in tasks.split():
            for agent in ([args.agent] if args.agent else ("codex", "claude")):
                root = args.out.resolve() / corpus / task / agent
                if args.summary:
                    summarize(root, args.laps)
                    continue
                env = dict(os.environ, COMPARE_CORPUS=corpus, SESSION_OUTPUT=str(root), CLAUDE_AB_OUTPUT=str(root))
                env.setdefault("COMPARE_CODEX", shutil.which("codex") or "codex")
                env.setdefault("COMPARE_MCP", shutil.which("codeveloce-mcp") or "codeveloce-mcp")
                runner = "compare_session.py" if agent == "codex" else "compare_claude.py"
                flags = [",".join(ARMS), "--guidance", "--no-warmup"] if agent == "codex" else ARMS
                cmd = [sys.executable, str(HERE / runner), "--tasks", task, "--laps", str(args.laps), "--arms", *flags]
                print(corpus, agent, task, len(ARMS) * args.laps, "trials", flush=True)
                if args.run:
                    subprocess.run(cmd, env=env, check=True)


if __name__ == "__main__":
    main()
