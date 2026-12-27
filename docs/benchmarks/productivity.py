"""Offline aggregate only. Run from any directory with Python 3.11+."""

import argparse
import csv
import json
import re
from collections import Counter, defaultdict
from datetime import datetime
from pathlib import Path
from statistics import median, quantiles

HERE = Path(__file__).resolve().parent
SERIES = {
    "claude-hono-v8": "Hono",
    "claude-hugo-v8": "Hugo",
    "claude-fastapi-v1": "FastAPI",
    "claude-fastapi-v2": "FastAPI",
    "release-0.12.0-final": "Hono",
    "decode-1": "Hono",
}
EDIT = re.compile(r"rename|kwarg|contract|iface|symptom|decode|^bug-|^diag-")
ADMIN = re.compile(
    r"benchmarks?/|compare_(session|mcp|claude)|-ab/|lap\d|ベンチ|ベンチマーク|benchmark|計測|実測",
    re.IGNORECASE,
)


def classify(name, args):
    name = name.split("__")[-1]
    if isinstance(args, dict) and "command" in args:
        args = args["command"]
    s = (name + " " + str(args)).lower()
    if re.search(r"askuserquestion|request_user_input|exitplanmode", name.lower()):
        return "reply"
    if re.search(
        r"apply_patch|rename_symbol|^edit |^write |sed -i|write_text|open\([^)]*, *[\x22\x27]w|cat >|filechange",
        s,
    ):
        return "edit"
    if re.search(
        r"go (test|build|vet)|pytest|pnpm .*test|tsc |check_errors|git (diff|status)|golangci",
        s,
    ):
        return "verify"
    if re.search(
        r"references|incoming_calls|implementations|callers|_test\.go|\.test\.ts", s
    ):
        return "impact"
    if re.search(
        r"\b(cat|sed|head|tail|read|less|get_definition|file_outline|describe_symbol|follow_definition)\b|read_text",
        s,
    ):
        return "read"
    if re.search(r"\b(ls|rg|grep|find|glob|search_symbols|git log)\b", s):
        return "search"
    return "other"


def records(path):
    with path.open(errors="replace") as stream:
        for line in stream:
            if line.startswith("{"):
                try:
                    yield json.loads(line)
                except ValueError:
                    continue


def events(path):
    """Emit chronological markers, never persist arguments or responses."""
    messages = set()
    total = None
    for x in records(path):
        if "event" in x:
            e = x["event"]
            p = e.get("params", {})
            i = p.get("item", {})
            if e.get("method") == "thread/tokenUsage/updated":
                yield None, "usage", p["tokenUsage"]["last"]["totalTokens"]
            if e.get("method") != "item/completed":
                continue
            t = i.get("completedAtMs")
            start = i.get("startedAtMs")
            if i["type"] == "userMessage":
                yield None, "user", ""
            elif i["type"] in ("commandExecution", "fileChange", "mcpToolCall"):
                yield (
                    start and start / 1000,
                    "call",
                    (
                        i["id"],
                        i.get("tool", i["type"]),
                        i.get("command", i.get("arguments", "")),
                    ),
                )
                yield (
                    t and t / 1000,
                    "end",
                    (i["id"], i.get("status") == "failed" or bool(i.get("exitCode"))),
                )
            continue
        if not x.get("timestamp"):
            continue
        t = datetime.fromisoformat(x["timestamp"]).timestamp()
        p = x.get("payload", {})
        k = p.get("type")
        if k == "task_started":
            yield t, "user", ""
        elif k == "message" and p.get("role") == "user":
            yield t, "user", str(p["content"])
        elif k in ("function_call", "custom_tool_call"):
            yield (
                t,
                "call",
                (p["call_id"], p["name"], p.get("arguments", p.get("input"))),
            )
        elif k in ("function_call_output", "custom_tool_call_output"):
            out = str(p["output"])
            failed = re.search(
                r"exit(?:ed with)? code [1-9]|Script failed|Error \([A-Z_]+\)", out
            )
            yield (
                t,
                "end",
                (p["call_id"], True if failed else False if "code 0" in out else None),
            )
        elif k == "token_count" and p.get("info"):
            usage = p["info"]
            current = usage["total_token_usage"]["total_tokens"]
            if current != total:
                yield t, "usage", usage["last_token_usage"]["total_tokens"]
                total = current
        elif x["type"] in ("assistant", "user"):
            m = x["message"]
            blocks = m["content"]
            if x["type"] == "user" and (
                isinstance(blocks, str)
                or not any(b["type"] == "tool_result" for b in blocks)
            ):
                yield t, "user", str(blocks)
            if isinstance(blocks, list):
                for b in blocks:
                    if b["type"] == "tool_use":
                        yield t, "call", (b["id"], b["name"], b["input"])
                    elif b["type"] == "tool_result":
                        yield t, "end", (b["tool_use_id"], b.get("is_error", False))
            if x["type"] == "assistant" and m["id"] not in messages:
                messages.add(m["id"])
                u = m.get("usage", {})
                yield (
                    t,
                    "usage",
                    sum(
                        u.get(key, 0)
                        for key in (
                            "input_tokens",
                            "output_tokens",
                            "cache_read_input_tokens",
                            "cache_creation_input_tokens",
                        )
                    )
                    if u
                    else None,
                )


def analyze(stream, daily=False):
    rows = defaultdict(Counter)
    pending = {}
    seen = set()
    previous = None
    last = None
    stage = "other"
    admin = repair = False
    for t, kind, value in stream:
        if kind == "user":
            admin = daily and bool(ADMIN.search(value))
            repair = False
            stage = "other"
            previous = None
            seen.clear()
            pending.clear()
        elif kind == "call":
            key, name, args = value
            raw = classify(name, args)
            stage = "admin" if daily and (admin or ADMIN.search(str(args))) else raw
            if repair and stage not in ("admin", "reply"):
                stage = "rework"
            pending[key] = stage, raw
            r = rows[stage]
            r["tools"] += 1
            if stage == previous and stage in ("read", "search", "edit"):
                r["consecutive"] += 1
            if (
                stage != "admin"
                and stage != "reply"
                and previous in ("read", "impact", "search")
                and stage in ("read", "impact", "search")
            ):
                r["navigation_chain"] += 1
            previous = stage
            fingerprint = (
                name,
                str(args.get("command", args) if isinstance(args, dict) else args),
            )
            if raw in ("search", "read") and fingerprint in seen:
                r["repeat"] += 1
            seen.add(fingerprint)
            if raw == "edit" and re.search(
                r"interface|implements|インターフェース", str(args)
            ):
                r["interface"] += 1
            if raw == "edit" and re.search(
                r"signature|引数|戻り値|parameter", str(args)
            ):
                r["signature"] += 1
            if raw == "impact" and re.search(r"_test\.go|\.test\.ts", str(args)):
                r["tests"] += 1
        elif kind == "end":
            key, failed = value
            stage, raw = pending.pop(key, (stage, "other"))
            if failed is not None:
                rows[stage]["known"] += 1
                if failed:
                    rows[stage]["failed"] += 1
                    rows[stage]["fail_" + raw] += 1
                if (
                    stage != "admin"
                    and raw in ("verify", "edit")
                    and (failed or raw == "verify")
                ):
                    repair = failed
        elif kind == "usage":
            rows[stage]["models"] += 1
            if value is not None:
                rows[stage]["tokens"] += value
        if t is not None:
            if last is not None and t > last:
                bucket = (
                    "reply"
                    if kind == "user" or stage == "reply"
                    else "idle"
                    if daily and t - last > 300
                    else stage
                )
                rows[bucket]["seconds"] += t - last
            last = max(last or t, t)
    return rows


def spread(values):
    q = quantiles(values, n=4, method="inclusive") if len(values) > 1 else values * 3
    return [round(x, 3) for x in (median(values), q[0], q[2])]


def compare(group):
    arms = {}
    for arm, runs in sorted(group.items()):
        rows = list(runs.values())
        a = arms[arm] = {
            "n": len(rows),
            "first": sum(r["first"] for r in rows),
            "passed": sum(r["pass"] for r in rows),
            "adopted": sum(r["used"] for r in rows),
        }
        for key in ("seconds", "tokens", "usd"):
            if all(r[key] is not None for r in rows):
                a[key] = spread([r[key] for r in rows])
        if arm.startswith("mcp"):
            continue
        mcp = group.get("mcp-warm", group.get("mcp", {}))
        pairs = [(r, mcp[k]) for k, r in runs.items() if k in mcp]
        a["pairs"] = len(pairs)
        a["all_joint_first_wins"] = sum(
            m["first"] and m["seconds"] < b["seconds"] and m["tokens"] < b["tokens"]
            for b, m in pairs
        )
        a["first_gained"] = sum(m["first"] and not b["first"] for b, m in pairs)
        a["first_lost"] = sum(b["first"] and not m["first"] for b, m in pairs)
        ok = [(b, m) for b, m in pairs if b["pass"] and m["pass"]]
        a["both_pass"] = len(ok)
        a["joint_wins"] = sum(
            m["seconds"] < b["seconds"] and m["tokens"] < b["tokens"] for b, m in ok
        )
        for key in ("seconds", "tokens", "usd"):
            if ok and all(b[key] and m[key] is not None for b, m in ok):
                a[key + "_change_pct"] = spread(
                    [100 * (m[key] / b[key] - 1) for b, m in ok]
                )
    return arms


def report(home, before=None):
    phases = defaultdict(Counter)
    groups = defaultdict(lambda: defaultdict(dict))
    files = Counter()

    def add(label, path, daily=False):
        if not path.exists():
            files["missing"] += 1
            return
        files[label] += 1
        for stage, counts in analyze(events(path), daily).items():
            phases[label + "/" + stage].update(counts)

    repo = HERE.parents[1]
    for path in sorted((home / ".codex/sessions").glob("**/*.jsonl")):
        if before and path.name[8:27] >= before:
            continue
        with path.open(errors="replace") as f:
            try:
                cwd = json.loads(f.readline()).get("payload", {}).get("cwd")
            except ValueError:
                continue
        if cwd == str(repo):
            add("daily/codex", path, True)
    for path in sorted(
        (home / ".claude/projects" / str(repo).replace("/", "-")).glob("*.jsonl")
    ):
        add("daily/claude", path, True)
    for series, project in SERIES.items():
        base = home / ".local/share/codeveloce-ab" / series
        claude = series.startswith("claude")
        label = ("claude/" if claude else "codex/") + project
        for path in sorted(
            (base / ("results" if claude else "sessions")).glob("*.csv")
        ):
            if path.name.endswith(".partial.csv"):
                continue
            with path.open() as f:
                for r in csv.DictReader(f):
                    task, arm = r["task"], r["arm"]
                    category = "edit" if EDIT.search(task) else "lookup"
                    passed = r["passed"] == "True"
                    keys = ["input_tokens", "output_tokens"]
                    if claude:
                        keys += ["cache_read_tokens", "cache_creation_tokens"]
                    if any(not r.get(key) for key in keys + ["seconds"]):
                        raise ValueError("Missing time or usage in benchmark CSV")
                    row = dict(
                        first=passed and r["attempts"] == "1",
                        **{"pass": passed},
                        used=int(
                            r.get("lsp_calls" if arm == "lsp" else "mcp_calls") or 0
                        )
                        > 0,
                        tokens=sum(int(r[k]) for k in keys),
                        seconds=float(r["seconds"]),
                        usd=float(r["cost_usd"])
                        if float(r.get("cost_usd") or 0) > 0
                        else None,
                    )
                    for suffix in (category, task):
                        groups[label + "/" + suffix][arm][series, task, r["lap"]] = row
                    trace = base / "logs" / path.stem / "trace.jsonl"
                    if not trace.exists() and series == "release-0.12.0-final":
                        original = (
                            base.parent / "release-0.12.0" / "sessions" / path.name
                        )
                        if (
                            original.exists()
                            and original.read_bytes() == path.read_bytes()
                        ):
                            trace = (
                                original.parent.parent
                                / "logs"
                                / path.stem
                                / "trace.jsonl"
                            )
                    add(label + "/" + category + "/" + arm, trace)
    return {
        "files": files,
        "phases": {
            k: {field: round(n, 2) for field, n in v.items()} for k, v in phases.items()
        },
        "results": {k: compare(g) for k, g in groups.items()},
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--home", type=Path, default=Path.home())
    parser.add_argument("--table", type=Path, help="Export aggregate comparison CSV")
    parser.add_argument(
        "--codex-before", help="Only daily rollouts started before YYYY-MM-DDTHH-MM-SS"
    )
    args = parser.parse_args()
    data = report(args.home, args.codex_before)
    if args.table:
        with args.table.open("w", newline="") as f:
            writer = csv.writer(f, lineterminator="\n")
            metrics = [
                "seconds",
                "tokens",
                "usd",
                "seconds_change_pct",
                "tokens_change_pct",
                "usd_change_pct",
            ]
            counts = [
                "n",
                "first",
                "passed",
                "adopted",
                "pairs",
                "first_gained",
                "first_lost",
                "both_pass",
                "joint_wins",
                "all_joint_first_wins",
            ]
            writer.writerow(
                [
                    "agent",
                    "project",
                    "scope",
                    "arm",
                    *counts,
                    *[m + "_" + q for m in metrics for q in ("median", "q1", "q3")],
                ]
            )
            for label, arms in sorted(data["results"].items()):
                for arm, values in arms.items():
                    writer.writerow(
                        [
                            *label.split("/"),
                            arm,
                            *[values.get(k) for k in counts],
                            *[n for k in metrics for n in values.get(k, [None] * 3)],
                        ]
                    )
    print(json.dumps(data, indent=2, sort_keys=True))
