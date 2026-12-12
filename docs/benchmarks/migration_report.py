"""Generate a table from wide migration trials. Missing usage is never zero cost."""

import argparse
import json
from pathlib import Path
from statistics import median, quantiles


def summary(values, digits):
    if None in values:
        return "—"
    q1, mid, q3 = quantiles(values, n=4, method="inclusive")
    return f"{mid:.{digits}f} ({q1:.{digits}f}–{q3:.{digits}f})"


def report(rows):
    print("|実行環境|条件|成功|意味解析使用|移行適用|秒|総 tokens|USD|ツール数|")
    print("|---|---|---:|---:|---:|---:|---:|---:|---:|")
    changes = []
    seen = set()
    for agent in ("codex", "claude"):
        groups = {}
        for arm in ("baseline", "release", "lsp", "on"):
            if arm == "lsp" and agent == "codex":
                continue
            trials = sorted(
                (r for r in rows if r["arm"] == arm and r["agent"] == agent),
                key=lambda r: r["lap"],
            )
            if len(trials) < 5 or [r["lap"] for r in trials] != list(
                range(1, len(trials) + 1)
            ):
                raise ValueError((agent, arm, "missing or duplicate laps"))
            for r in trials:
                if (
                    r["case"] != "wide"
                    or r["invalid"]
                    or r["injected"]
                    or (r["passed"] and r["timeout"])
                ):
                    raise ValueError("invalid trial")
                seen.add((agent, arm, r["lap"]))
            groups[arm] = trials
            counts = [
                f"{sum(bool(t[k]) for t in trials)}/{len(trials)}"
                for k in ("passed", "semantic", "migrated")
            ]
            metrics = [
                summary([r[k] for r in trials], digits)
                for k, digits in (
                    ("seconds", 2),
                    ("tokens", 0),
                    ("usd", 3),
                    ("tools", 0),
                )
            ]
            print("|" + "|".join([agent, arm, *counts, *metrics]) + "|")
        for control in ("baseline", "release", "lsp"):
            if control not in groups:
                continue
            pairs = list(zip(groups[control], groups["on"], strict=True))
            changes.append(
                (
                    agent,
                    control,
                    *[delta(pairs, key) for key in ("seconds", "tokens", "usd")],
                    sum(
                        a["passed"]
                        and b["passed"]
                        and a["seconds"] > b["seconds"]
                        and a["tokens"]
                        and b["tokens"]
                        and a["tokens"] > b["tokens"]
                        for a, b in pairs
                    ),
                )
            )
    if len(seen) != len(rows):
        raise ValueError("unexpected trials")
    print("\n|環境|比較対象|時間|総 tokens|USD|両方成功し時間と tokens が減少した組数|")
    print("|---|---|---:|---:|---:|---:|")
    for change in changes:
        print("|" + "|".join(map(str, change)) + "|")


def delta(pairs, key):
    if not all(a[key] and b[key] for a, b in pairs):
        return "—"
    return f"{median(100 * (b[key] / a[key] - 1) for a, b in pairs):+.1f}%"


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("files", nargs="+", type=Path)
    args = parser.parse_args()
    report(
        [
            json.loads(line)
            for path in args.files
            for line in path.read_text().splitlines()
        ]
    )
