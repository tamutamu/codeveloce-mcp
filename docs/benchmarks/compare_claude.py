#!/usr/bin/env python3
"""Compare Claude Code alone with Claude Code plus codeveloce-mcp on Hono, Hugo or FastAPI.

Each (task, lap, arm) is one fresh `claude -p` session on a fresh clone with the
task's planted state. Both arms run with `--setting-sources project
--strict-mcp-config`, so user CLAUDE.md, hooks, plugins and other MCP servers
are excluded; the only difference is the codeveloce server and the usage block
`setup --apply` writes (passed with --append-system-prompt, as it would be read
from ~/.claude/CLAUDE.md). A wrong answer is sent back on the same session
(`--resume`) up to three attempts and all attempts are summed.

Tasks and graders come from hono_tasks.py (the hono-plain-* prompts name no
tool and no answer).

The lsp arm is Claude Code's built-in LSP tool with the official plugin's
server config (docs/benchmarks/lsp-plugins, loaded with --plugin-dir). The
serena arm is Serena set up as its documentation says for Claude Code
(--context claude-code, one project), with the project indexed before the
session; COMPARE_SERENA names its executable. serena-guided adds the sentence
its client page recommends, as the mcp arms get their usage block. A (lap, task, arm) that already
has a result CSV is skipped, so a stopped run resumes.

  COMPARE_MCP=/path/to/codeveloce-mcp python3 docs/benchmarks/compare_claude.py \
      --tasks hono-plain-callers hono-plain-refs --laps 3
  python3 docs/benchmarks/compare_claude.py --summary
"""
from __future__ import annotations

import argparse
import csv
import hashlib
import json
import os
import shutil
import statistics
import subprocess
import sys
import threading
import time
from pathlib import Path

os.environ.setdefault("COMPARE_CORPUS", "hono")
os.environ.setdefault("CLAUDE_AB_OUTPUT", str(Path.home() / ".local/share/agent-ab/claude-v1"))
os.environ["SESSION_OUTPUT"] = os.environ["CLAUDE_AB_OUTPUT"]
sys.path.insert(0, str(Path(__file__).resolve().parent))
import compare_session as cs  # noqa: E402
from freshness import Client  # noqa: E402

# COMPARE_CORPUS=hono (default), hugo or fastapi; compare_session picks the task module.
m = cs.m
# One call that makes the shared daemon load the project before an mcp-warm
# session. It names a file no task uses.
WARM_CALL = {
    "typeorm": ["file_outline", "path=" + cs.m.WARMUP_FILES[0]] if cs.CORPUS == "typeorm" else [],
    "hono": ["find_references", "path=src/compose.ts", "symbol_path=compose"],
    "hugo": ["find_references", "path=markup/rst/convert.go", "symbol_path=Supports"],
    "fastapi": ["find_references", "path=fastapi/background.py", "symbol_path=BackgroundTasks"],
}[cs.CORPUS]

OUT = Path(os.environ["CLAUDE_AB_OUTPUT"]).resolve()
MCP_BIN = os.environ.get("COMPARE_MCP") or str(Path.home() / "bench/bin/codeveloce-mcp")
MCP_ARGS = os.environ.get("COMPARE_MCP_ARGS", "--result-format readable").split()
# The official typescript-lsp / gopls-lsp plugins carry only this server config
# (in the marketplace entry); a local copy loads without user settings.
LSP_PLUGIN = Path(__file__).resolve().parent / "lsp-plugins" / {"typeorm": "typescript-lsp", "hono": "typescript-lsp", "hugo": "gopls-lsp", "fastapi": "pyright-lsp"}[cs.CORPUS]
SERENA_BIN = os.environ.get("COMPARE_SERENA", "serena")
SERENA_LANGUAGE = {"typeorm": "typescript", "hono": "typescript", "hugo": "go", "fastapi": "python"}[cs.CORPUS]
# Serena's client page: "ask the agent to activate your project and read
# Serena's initial instructions". --project already activates it.
SERENA_GUIDANCE = "The project is activated in Serena. Read Serena's initial instructions and use its symbolic tools for semantic code retrieval and refactoring."
MAX_ATTEMPTS = 3
RETRY_PROMPT = "That is not correct yet. Look again and fix it."
FIELDS = ["lap", "task", "arm", "attempts", "passed", "seconds", "api_seconds", "turns", "input_tokens",
          "cache_read_tokens", "cache_creation_tokens", "output_tokens", "cost_usd", "mcp_calls", "lsp_calls", "tools", "error",
          "requests"]


def guidance() -> str:
    return subprocess.run([MCP_BIN, "guidance"], capture_output=True, text=True, check=True).stdout


def warm_daemon(work: Path) -> float:
    """mcp-warm arm: start the shared daemon and load the project first, as a
    second session in a repository the user already works in would find it."""
    env = m.go_env(OUT / "cache")
    start = time.monotonic()
    with subprocess.Popen(
        [MCP_BIN, "--workspace", str(work), "--shared", "--result-format", "readable"],
        cwd=work, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL, text=True,
    ) as process:
        timer = threading.Timer(300, process.kill)
        timer.start()
        try:
            tool, *pairs = WARM_CALL
            result = Client(process).send("tools/call", {"name": tool, "arguments": dict(pair.split("=", 1) for pair in pairs)})
            if result.get("isError"):
                raise RuntimeError(result["content"])
        finally:
            process.stdin.close()
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
            timer.cancel()
    # Background work the daemon started (Pyright's workspace analysis takes
    # about 45 s on FastAPI) would long be done in a repository the user
    # already works in; wait until the language servers are idle.
    wait_servers_idle(work)
    return time.monotonic() - start


def serena_env() -> dict:
    """The task's environment with a private Serena home, so the user's own
    Serena settings and project list stay out of the run."""
    env = m.go_env(OUT / "cache")
    env["SERENA_HOME"] = str(OUT / "serena-home")
    env["MCP_TIMEOUT"] = "60000"  # Serena's documentation recommends it
    return env


def index_serena(work: Path) -> float:
    """serena arm: what `serena project index` prepares once per project."""
    start = time.monotonic()
    exclude = work / ".git/info/exclude"
    exclude.parent.mkdir(exist_ok=True)
    with exclude.open("a") as f:
        f.write("\n.serena/\n")
    # Without --ls it asks which of the detected servers to enable.
    subprocess.run([SERENA_BIN, "project", "index", "--ls", SERENA_LANGUAGE, "--log-level", "ERROR", str(work)], cwd=work, env=serena_env(),
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=600, check=True)
    return time.monotonic() - start


def servers_cpu(work: Path) -> float:
    """CPU seconds used so far by the processes started in work (the daemon)
    and their descendants (the language servers; Pyright changes its cwd)."""
    tick = os.sysconf("SC_CLK_TCK")
    procs: dict[int, tuple[int, float, bool]] = {}
    for proc in Path("/proc").iterdir():
        if not proc.name.isdigit():
            continue
        try:
            fields = (proc / "stat").read_text().rsplit(")", 1)[1].split()
            inside = Path(os.readlink(proc / "cwd")).is_relative_to(work)
        except OSError:
            continue
        procs[int(proc.name)] = (int(fields[1]), (int(fields[11]) + int(fields[12])) / tick, inside)
    def counted(pid: int) -> bool:
        while pid in procs:
            parent, _, inside = procs[pid]
            if inside:
                return True
            pid = parent
        return False
    return sum(cpu for pid, (_, cpu, _) in procs.items() if counted(pid))


def wait_servers_idle(work: Path, quiet: float = 3.0, limit: float = 180.0) -> None:
    deadline = time.monotonic() + limit
    last, since = servers_cpu(work), time.monotonic()
    while time.monotonic() < deadline:
        time.sleep(0.5)
        now = servers_cpu(work)
        if now - last > 0.05:
            last, since = now, time.monotonic()
        elif time.monotonic() - since >= quiet:
            return


def stop_daemons() -> None:
    subprocess.run([MCP_BIN, "shared", "stop"], capture_output=True, text=True, timeout=60)


def run_claude(work: Path, arm: str, prompt: str, model: str, timeout: int, log: Path,
               resume: str | None) -> dict:
    env = m.go_env(OUT / "cache")
    servers = {}
    if arm == "mcp":
        servers["codeveloce"] = {"command": MCP_BIN, "args": ["--workspace", str(work), *MCP_ARGS]}
    elif arm == "mcp-warm":
        servers["codeveloce"] = {"command": MCP_BIN, "args": ["--workspace", str(work), "--result-format", "readable", "--shared"]}
    elif arm in ("serena", "serena-guided"):
        env = serena_env()
        servers["serena"] = {"command": SERENA_BIN, "args": ["start-mcp-server", "--context", "claude-code", "--project", str(work),
                                                             "--enable-web-dashboard", "false"],
                             "env": {"SERENA_HOME": env["SERENA_HOME"]}}
    argv = ["claude", "-p", prompt, "--model", model, "--output-format", "stream-json", "--verbose",
            "--setting-sources", "project", "--strict-mcp-config", "--mcp-config", json.dumps({"mcpServers": servers}),
            "--dangerously-skip-permissions"]
    if arm in ("mcp", "mcp-warm") and not os.environ.get("COMPARE_NO_GUIDANCE"):
        argv += ["--append-system-prompt", guidance()]
    elif arm == "serena-guided":
        argv += ["--append-system-prompt", SERENA_GUIDANCE]
    elif arm == "lsp":
        argv += ["--plugin-dir", str(LSP_PLUGIN)]
    if resume:
        argv += ["--resume", resume]
    start = time.monotonic()
    with log.open("a") as trace:
        try:
            proc = subprocess.run(argv, cwd=work, env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                                  text=True, timeout=timeout, stdin=subprocess.DEVNULL)
            out, err, timed_out = proc.stdout, proc.stderr, False
        except subprocess.TimeoutExpired as exc:
            out = exc.stdout.decode() if isinstance(exc.stdout, bytes) else (exc.stdout or "")
            err, timed_out = "timeout", True
        trace.write(out)
        if err:
            trace.write(json.dumps({"stderr": err[-2000:]}) + "\n")
    seconds = time.monotonic() - start
    tools: list[str] = []
    result: dict = {}
    session_id = resume
    # num_turns counts each tool call of a parallel batch; requests counts
    # the model calls (one per request_id), what the context is resent for.
    request_ids: set[str] = set()
    for line in out.splitlines():
        try:
            event = json.loads(line)
        except json.JSONDecodeError:
            continue
        session_id = event.get("session_id") or session_id
        if event.get("type") == "assistant":
            request_ids.add(event.get("request_id") or event.get("message", {}).get("id") or "")
            for block in event.get("message", {}).get("content", []):
                if block.get("type") == "tool_use":
                    tools.append(block.get("name", ""))
                    if block.get("name") == "Bash" and cs.used_cli(block.get("input", {}).get("command")):
                        tools.append("codeveloce-cli")
        elif event.get("type") == "result":
            result = event
    usage = result.get("usage", {})
    return {
        "seconds": seconds,
        "api_seconds": (result.get("duration_api_ms") or 0) / 1000,
        "turns": result.get("num_turns") or 0,
        "requests": len(request_ids - {""}),
        "input_tokens": usage.get("input_tokens", 0),
        "cache_read_tokens": usage.get("cache_read_input_tokens", 0),
        "cache_creation_tokens": usage.get("cache_creation_input_tokens", 0),
        "output_tokens": usage.get("output_tokens", 0),
        "cost_usd": result.get("total_cost_usd") or 0.0,
        "tools": tools,
        "answer": result.get("result") or "",
        "session_id": session_id,
        "error": "timeout" if timed_out else ("" if result and not result.get("is_error") else (result.get("subtype") or "no result")),
    }


def run_one(task_id: str, lap: int, arm: str, model: str, timeout: int) -> dict:
    name = f"lap{lap}-{task_id}-{arm}"
    # The agent sees its working directory. A path naming the arm or the
    # product made the baseline search for codeveloce tools (31 December), so
    # keep CLAUDE_AB_OUTPUT neutral as well.
    work, base = cs.make_workspace("s" + hashlib.sha256(name.encode()).hexdigest()[:10], arm, claude=True)
    # Claude Code reads CLAUDE.md, not the AGENTS.md the workspace already has.
    agents = work / "AGENTS.md"
    (work / "CLAUDE.md").write_text(agents.read_text() if agents.exists() else "")
    cs.git(work, "add", "-A")
    cs.git(work, "commit", "-qm", "claude rules")
    base = cs.git(work, "rev-parse", "HEAD")
    log_dir = OUT / "logs" / name
    log_dir.mkdir(parents=True, exist_ok=True)
    cache = OUT / "cache"
    total = {k: 0 for k in ("seconds", "api_seconds", "turns", "requests", "input_tokens", "cache_read_tokens",
                            "cache_creation_tokens", "output_tokens", "cost_usd")}
    tools: list[str] = []
    attempts, passed, error, session = 0, False, "", None
    try:
        # Same build-cache warm-up compare_session does, for both arms, on the
        # clean tree: a planted compile error must not fail it.
        m.prebuild(task_id, work, m.go_env(cache))
        cs.setup_task(task_id, work, base)
        if arm == "mcp-warm":
            print(f"  warmed daemon in {warm_daemon(work):.1f}s", flush=True)
        elif arm in ("serena", "serena-guided"):
            print(f"  indexed for Serena in {index_serena(work):.1f}s", flush=True)
        prompt = m.TASKS[task_id]["prompt"]
        while attempts < MAX_ATTEMPTS:
            attempts += 1
            r = run_claude(work, arm, prompt, model, timeout, log_dir / "trace.jsonl", session)
            for k in total:
                total[k] += r[k]
            tools.extend(r["tools"])
            session = r["session_id"]
            if r["error"]:
                error = r["error"]
                break
            graded = m.grade(task_id, work, r["answer"], cache)
            cs.remove_hidden_tests(task_id, work)
            (log_dir / f"grade-{attempts}.json").write_text(json.dumps(graded, ensure_ascii=False, indent=2))
            if graded["passed"]:
                passed = True
                break
            prompt = RETRY_PROMPT
    finally:
        if arm == "mcp-warm":
            stop_daemons()
        (log_dir / "final.diff").write_text(cs.git(work, "diff", "HEAD", ok=True))
        shutil.rmtree(work, ignore_errors=True)
    row = {"lap": lap, "task": task_id, "arm": arm, "attempts": attempts, "passed": passed, "error": error,
           "mcp_calls": sum(1 for t in tools if t.startswith("mcp__")),
           "lsp_calls": sum(1 for t in tools if t == "LSP"), "tools": " ".join(tools)}
    row.update({k: round(v, 4) if isinstance(v, float) else v for k, v in total.items()})
    return row


def summarize() -> None:
    rows = []
    for f in sorted((OUT / "results").glob("*.csv")):
        rows += list(csv.DictReader(f.open()))
    if not rows:
        print("no results")
        return
    by = {}
    for r in rows:
        by.setdefault((r["task"], r["arm"]), []).append(r)
    calls = lambda r: r["tools"].split().count("codeveloce-cli") + int(r["mcp_calls"] or 0) + int(r.get("lsp_calls") or 0)
    first = lambda rs: sum(1 for r in rs if r["passed"] == "True" and r["attempts"] == "1")
    print(f"{'task':28} {'arm':8} {'n':>2} {'pass':>5} {'1st':>4} {'sec':>7} {'cost$':>7} {'out_tok':>8} {'turns':>5} {'reqs':>5} {'calls':>5}")
    for (task, arm), rs in sorted(by.items()):
        med = lambda k: statistics.median(float(r.get(k) or 0) for r in rs)
        print(f"{task:28} {arm:8} {len(rs):>2} {sum(r['passed'] == 'True' for r in rs):>5} {first(rs):>4} "
              f"{med('seconds'):>7.1f} {med('cost_usd'):>7.3f} {med('output_tokens'):>8.0f} {med('turns'):>5.0f} {med('requests'):>5.0f} {sum(calls(r) for r in rs):>5}")
    # Totals per arm: every session's time and cost summed, and in how many
    # sessions the agent called the MCP or the LSP tool at all.
    print()
    for arm in sorted({r["arm"] for r in rows}):
        rs = [r for r in rows if r["arm"] == arm]
        print(f"{arm:8} sessions={len(rs)} time={sum(float(r['seconds']) for r in rs):.0f}s cost=${sum(float(r['cost_usd']) for r in rs):.2f} "
              f"first_try={first(rs)} passed={sum(r['passed'] == 'True' for r in rs)} "
              f"tool_calls={sum(calls(r) for r in rs)} sessions_calling={sum(1 for r in rs if calls(r) > 0)}")


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--tasks", nargs="*", default=[])
    ap.add_argument("--laps", type=int, default=1)
    ap.add_argument("--first-lap", type=int, default=1)
    ap.add_argument("--model", default="claude-sonnet-5-5")
    ap.add_argument("--timeout", type=int, default=600)
    ap.add_argument("--arms", nargs="*", default=["baseline", "mcp"])
    ap.add_argument("--summary", action="store_true")
    args = ap.parse_args()
    if args.summary:
        summarize()
        return
    if any(word in str(OUT).lower() for word in ("codeveloce", "serena", "lsp", "mcp")):
        raise SystemExit(f"CLAUDE_AB_OUTPUT is visible to the agent; use a path that names no tool: {OUT}")
    for t in args.tasks:
        if t not in m.TASKS:
            raise SystemExit(f"unknown task {t}")
    (OUT / "results").mkdir(parents=True, exist_ok=True)
    try:
        run_laps(args)
    finally:
        # Every session builds Hugo from its own clone path, so the shared
        # GOCACHE never reuses an entry and grew to 40-68 GB per run.
        remove_cache(OUT / "cache")


def remove_cache(cache: Path) -> None:
    if not cache.exists():
        return
    for p in cache.rglob("*"):
        try:
            p.chmod(0o700 if p.is_dir() else 0o600)
        except OSError:
            pass
    shutil.rmtree(cache, ignore_errors=True)


def run_laps(args) -> None:
    for lap in range(args.first_lap, args.first_lap + args.laps):
        for task_id in args.tasks:
            # Alternate which arm goes first so drift does not favor one arm.
            arms = args.arms if lap % 2 else list(reversed(args.arms))
            for arm in arms:
                path = OUT / "results" / f"lap{lap}-{task_id}-{arm}.csv"
                if path.exists():
                    continue
                row = run_one(task_id, lap, arm, args.model, args.timeout)
                with path.open("w", newline="") as fh:
                    w = csv.DictWriter(fh, fieldnames=FIELDS)
                    w.writeheader()
                    w.writerow({k: row.get(k, "") for k in FIELDS})
                print(f"lap {lap} {task_id} {arm}: passed={row['passed']} attempts={row['attempts']} "
                      f"{row['seconds']:.0f}s ${row['cost_usd']:.3f} mcp={row['mcp_calls']} lsp={row['lsp_calls']} err={row['error']}", flush=True)


if __name__ == "__main__":
    main()
