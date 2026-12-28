#!/usr/bin/env python3
"""Would review_changes help on pull requests? Replay merged commits.

Two questions, asked of real commits of Hono (TypeScript) and Hugo (Go):

noise     The commit as merged, against its parent. It was reviewed and it
          compiles, so a new error is a false positive and every other finding
          is something a reviewer reads for nothing.
omission  The same commit with one of its files put back to the parent's
          version, i.e. a file the author forgot. Only files that depend on
          the rest of the commit: a reverted line names a top-level function,
          method or type whose own first line another file of the commit
          changed (and, in TypeScript, the file imports that name).
          `compiles` says whether the build alone would have caught it.

followup  A commit that broke a caller it did not touch, paired with the later
          commit that repaired that caller (--pair A:B). Detected when the
          review of A points at the lines B had to change.

Each trial gets its own server, so no state carries over between commits.

  python3 review_prs.py --mcp BIN --repo DIR --lang go --mode noise --out F.jsonl
  python3 review_prs.py --summary F.jsonl...
"""
from __future__ import annotations

import argparse
import concurrent.futures as cf
import json
import re
import shutil
import statistics
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from freshness import Client  # noqa: E402

LANG = {
    "go": {
        "ext": (".go",),
        "test": re.compile(r"_test\.go$|/testdata/|testlib|integrationtest"),
        "decl": re.compile(r"^(?:func\s+(?:\([^)]*\)\s*)?|type\s+)([A-Za-z_]\w*)"),
        "imports": False,
        "build": ["go", "build", "-trimpath", "./..."],
    },
    "ts": {
        "ext": (".ts", ".tsx"),
        "test": re.compile(r"\.test\.tsx?$|\.spec\.tsx?$|^runtime-tests/|^benchmarks/|^perf-measures/|\.d\.ts$"),
        "decl": re.compile(r"^export\s+(?:default\s+)?(?:abstract\s+)?(?:async\s+)?(?:function\*?|class|interface|type|enum|const|let)\s+([A-Za-z_$][\w$]*)"),
        "imports": True,
        # What Hono's own test script checks; its tsconfig.json lists no files.
        "build": ["sh", "-c", "exec node_modules/.bin/tsc --noEmit -p $(ls tsconfig.spec.json 2>/dev/null || echo tsconfig.json)"],
    },
}
HUNK = re.compile(r"^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@")
WORD = re.compile(r"[A-Za-z_$][\w$]*")


def git(repo, *args):
    return subprocess.run(["git", "-C", str(repo), *args], capture_output=True, text=True, check=True).stdout


def hunks(repo, commit, lang):
    """path -> [(old start, old end, old lines, new lines)] for modified source files."""
    out, path = {}, None
    for line in git(repo, "diff", "-U0", "--no-renames", "--diff-filter=M", commit + "^", commit).splitlines():
        if line.startswith("+++ "):
            path = line[6:]
            if not path.endswith(lang["ext"]) or lang["test"].search(path):
                path = None
        elif path and (m := HUNK.match(line)):
            start, count = int(m[1]), int(m[2] or 1)
            out.setdefault(path, []).append([start, start + max(count, 1) - 1, [], []])
        elif path and path in out and line[:1] in "+-" and not line.startswith("--- "):
            out[path][-1][2 if line[0] == "-" else 3].append(line[1:])
    return out


def declared(lang, blocks):
    names = set()
    for _, _, old, new in blocks:
        for text in old + new:
            if m := lang["decl"].match(text):
                names.add(m[1])
    return names


def commits(repo, lang, since, count):
    listed = git(repo, "log", "--no-merges", f"--since={since}", "--format=%H %P", "--", *["*" + e for e in lang["ext"]]).splitlines()
    listed = [line.split()[0] for line in listed if " " in line.strip()]  # a shallow clone's first commits have no parent
    usable = [c for c in listed if 0 < len(hunks(repo, c, lang)) <= 40]
    step = max(1, len(usable) // count)
    return usable[::step][:count]


def omissions(repo, lang, commit, per_commit=2):
    changed = hunks(repo, commit, lang)
    found = []
    for path, blocks in changed.items():
        elsewhere = set().union(*[declared(lang, b) for p, b in changed.items() if p != path] or [set()])
        if lang["imports"]:
            head = git(repo, "show", f"{commit}^:{path}")
            elsewhere &= {w for clause in re.findall(r"import\s+(?:type\s+)?\{([^}]*)\}", head) for w in WORD.findall(clause)}
        hits = [(a, b) for a, b, old, _ in blocks if elsewhere & {w for text in old if not text.startswith("import") for w in WORD.findall(text)}]
        if hits:
            found.append((path, hits))
    return found[:per_commit]


def review(mcp, tree):
    started = time.monotonic()
    with subprocess.Popen([mcp, "--workspace", str(tree), "--result-format", "text", "--request-timeout", "120s", "--prewarm=false", "--log-level", "error"],
                          stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True) as process:
        timer = threading.Timer(600, process.kill)
        timer.start()
        try:
            result = Client(process).send("tools/call", {"name": "review_changes", "arguments": {"limit": 200}})
        finally:
            timer.cancel()
            process.stdin.close()
            try:
                process.wait(10)
            except subprocess.TimeoutExpired:
                process.kill()
    if result.get("isError"):
        raise RuntimeError(result["content"][0]["text"][:300])
    return json.loads(result["content"][0]["text"]), time.monotonic() - started


def followup(repo, lang, pair):
    """(A, repaired file, its lines as A left them) for each file only B touched."""
    first, second = pair.split(":")
    first = git(repo, "rev-parse", first).strip()
    touched = hunks(repo, first, lang)
    out = []
    for path, blocks in hunks(repo, second, lang).items():
        if path in touched:
            continue
        after = git(repo, "show", f"{first}:{path}").splitlines()
        lines = [i + 1 for _, _, old, _ in blocks for text in old if text.strip() for i, have in enumerate(after) if have == text]
        out.append((first, path, [(n, n) for n in lines]))
    return out


def trial(args, lang, trees, commit, path, spans):
    tree = trees.pop()
    row = {"repo": args.repo.name, "commit": commit[:10], "subject": git(args.repo, "log", "-1", "--format=%s", commit).strip(), "reverted": path}
    try:
        git(tree, "checkout", "-qf", "--detach", commit)
        git(tree, "reset", "-q", "--soft", commit + "^")
        if path and args.mode == "omission":
            git(tree, "checkout", "-q", commit + "^", "--", path)
        if path:
            build = subprocess.run(lang["build"], cwd=tree, capture_output=True, text=True)
            row["compiles"] = build.returncode == 0
        out, row["seconds"] = review(args.mcp, tree)
        found = out["findings"] or []  # null before 0.22
        row["counts"] = {k: sum(f["kind"] == k for f in found) for k in sorted({f["kind"] for f in found})}
        row["total"], row["warnings"] = out["total"], out["meta"].get("warnings") or []
        row["errors"] = [f"{f['path']}:{f['line']} {f['reason']}" for f in found if f["kind"] not in ("use", "implementation", "test")][:5]
        if path:
            near = [f for f in found if f["path"] == path and any(a - 1 <= f["line"] <= b + 1 for a, b in spans)]
            row["detected"] = bool(near)
            row["rank"] = min((found.index(f) + 1 for f in near), default=None)
            row["by"] = sorted({f["kind"] for f in near})
    except Exception as exc:  # recorded, not hidden: a crash counts as a miss
        row["failure"] = str(exc)[:300]
    finally:
        trees.append(tree)
    return row


def run(args):
    lang = LANG[args.lang]
    picked = [git(args.repo, "rev-parse", p.split(":")[0]).strip() for p in args.pair] or commits(args.repo, lang, args.since, args.commits)
    jobs = [j for p in args.pair for j in followup(args.repo, lang, p)] if args.mode == "followup" else [(c, None, None) for c in picked] if args.mode == "noise" else [(c, p, s) for c in picked for p, s in omissions(args.repo, lang, c)]
    if args.limit and len(jobs) > args.limit:
        jobs = [jobs[i * len(jobs) // args.limit] for i in range(args.limit)]
    done = {(r["commit"], r["reverted"]) for r in map(json.loads, args.out.read_text().splitlines())} if args.out.exists() else set()
    jobs = [j for j in jobs if (j[0][:10], j[1]) not in done]
    print(len(jobs), "trials", flush=True)
    base = Path(tempfile.mkdtemp(prefix="review-prs-", dir=args.work))
    trees = []
    try:
        for i in range(args.jobs):
            tree = base / f"w{i}"
            git(args.repo, "worktree", "add", "-q", "--detach", str(tree), picked[0])
            if args.modules:
                (tree / "node_modules").symlink_to(args.modules)
                (Path(git(tree, "rev-parse", "--git-path", "info/exclude").strip())).parent.mkdir(parents=True, exist_ok=True)
            trees.append(tree)
        with cf.ThreadPoolExecutor(args.jobs) as pool, args.out.open("a") as out:
            for row in pool.map(lambda j: trial(args, lang, trees, *j), jobs):
                print(json.dumps(row), file=out, flush=True)
                print(row["commit"], row.get("failure") or (row["counts"], round(row["seconds"]), row.get("compiles"), row.get("detected")), flush=True)
    finally:
        for tree in base.glob("w*"):
            subprocess.run(["git", "-C", str(args.repo), "worktree", "remove", "--force", str(tree)], capture_output=True)
        shutil.rmtree(base, ignore_errors=True)


def summary(files):
    for file in files:
        rows = [json.loads(l) for l in Path(file).read_text().splitlines()]
        ok = [r for r in rows if "failure" not in r]
        print(f"\n{Path(file).stem}: {len(rows)} trials, {len(rows) - len(ok)} failed")
        if not ok:
            continue
        print(f"  seconds median {statistics.median(r['seconds'] for r in ok):.0f}, max {max(r['seconds'] for r in ok):.0f}; incomplete {sum(bool(r['warnings']) for r in ok)}")
        if "compiles" in ok[0]:
            for label, group in (("all", rows), ("build fails", [r for r in ok if not r["compiles"]]), ("still compiles", [r for r in ok if r["compiles"]])):
                print(f"  {label}: detected {sum(bool(r.get('detected')) for r in group)}/{len(group)}; median rank {statistics.median([r['rank'] for r in group if r.get('rank')] or [0]):.0f}")
        else:
            code = sorted(r["counts"].get("use", 0) + r["counts"].get("implementation", 0) for r in ok)
            tests = sorted(r["counts"].get("test", 0) for r in ok)
            quarter = lambda v: v[min(len(v) - 1, int(len(v) * 0.75))]
            print(f"  commits with a new_error {sum('new_error' in r['counts'] for r in ok)}/{len(ok)}; with an error in a file that already had some (current_error) {sum('current_error' in r['counts'] for r in ok)}/{len(ok)}")
            print(f"  uses+implementations per commit: median {statistics.median(code):.0f}, p75 {quarter(code)}, max {code[-1]}; tests median {statistics.median(tests):.0f}, p75 {quarter(tests)}")


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--summary", nargs="+")
    ap.add_argument("--mcp")
    ap.add_argument("--repo", type=Path)
    ap.add_argument("--lang", choices=LANG)
    ap.add_argument("--mode", choices=["noise", "omission", "followup"])
    ap.add_argument("--pair", action="append", default=[], metavar="A:B")
    ap.add_argument("--since", default="2025-06-01")
    ap.add_argument("--commits", type=int, default=30)
    ap.add_argument("--limit", type=int)
    ap.add_argument("--jobs", type=int, default=3)
    ap.add_argument("--modules", help="node_modules to link into each worktree")
    ap.add_argument("--work", help="folder for the worktrees")
    ap.add_argument("--out", type=Path)
    args = ap.parse_args()
    summary(args.summary) if args.summary else run(args)


if __name__ == "__main__":
    main()
