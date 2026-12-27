#!/usr/bin/env python3
"""Compare Codex alone with Codex plus codeveloce-mcp.

One Codex app-server per arm, lap and group. A throwaway first turn starts gopls
and is not counted. The counted task then runs on a new thread, so the warmup's
tool output is not part of its prompt, while the MCP process and gopls stay up.
A wrong result is sent back ("not correct yet") until it is correct, up to three
attempts, and the cost of all attempts is added. The default groups are one task
each: the prompt states the question and does not name the answer.

Tasks in one group never share a file. The thread keeps its memory across tasks, so
two tasks about one file (for example a rename of Sanitize followed by "who calls
Sanitize") make the second task free, and the comparison stops measuring search.
The planted edit is also not its own commit: `git show` of that commit would be
the bug itself. The warmup task reads a file that no counted task uses.

The corpus supplies tasks and graders. All arms use the same model. The skills
arm installs a local skill. The hint arm adds one line to AGENTS.md, while the
instructions arm puts the skill body directly in AGENTS.md.

Example:
  python3 docs/benchmarks/compare_session.py --laps 1 --tasks impact-absurl
  python3 docs/benchmarks/compare_session.py --summary
"""
from __future__ import annotations

import argparse
import threading
from concurrent.futures import ThreadPoolExecutor
import csv
import json
import os
import select
import re
import shutil
import statistics
import subprocess
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import compare_mcp as hugo  # noqa: E402

# COMPARE_CORPUS=typeorm runs the TypeScript tasks of typeorm_tasks.py. The module
# supplies the same hooks as compare_mcp (TASKS, grade, ...) plus its own file
# lists, groups and warmup, because those name files of one repository.
CORPUS = os.environ.get("COMPARE_CORPUS", "hugo")
if CORPUS == "typeorm":
    import typeorm_tasks as m  # noqa: E402
elif CORPUS == "hono":
    import hono_tasks as m  # noqa: E402
elif CORPUS == "fastapi":
    import fastapi_tasks as m  # noqa: E402
else:
    m = hugo

OUT = Path(os.environ.get("SESSION_OUTPUT", Path.home() / ".local/share/codeveloce-ab/session-v1")).resolve()
# One group is one conversation. Files listed here are the ones a task must read,
# so sharing a file between two tasks in a group leaks the later answer.
TASK_FILES = {
    "bug-totalwords": ["helpers/content.go"],
    "search-wordcount": ["helpers/content.go"],
    "bug-sanitize": ["common/paths/path.go"],
    "rename-path-sanitize": ["common/paths/path.go"],
    "callers-sanitize": ["common/paths/path.go"],
    "rename-logger": ["common/loggers/logger.go"],
    "rename-method": ["cache/dynacache/dynacache.go"],
    "rename-method-plain": ["cache/dynacache/dynacache.go"],
    "rename-logger-plain": ["common/loggers/logger.go"],
    "refs-getorcreate": ["cache/dynacache/dynacache.go"],
    "feature-bytecount": ["helpers/general.go"],
    "search-bytesize": ["helpers/general.go"],
    "feature-distinct": ["helpers/general.go"],
    "rename-uniquestrings": ["helpers/general.go"],
    "signature-firstupper": ["helpers/general.go"],
    "impact-absurl": ["helpers/url.go"],
    "iface-filewatcher": ["watcher/filenotify/filenotify.go"],
    "impl-permalinker": [
        "hugolib/permalinker.go", "hugolib/page.go", "hugolib/page__data.go", "hugolib/page__output.go",
        "hugolib/page__per_output.go", "hugolib/shortcode_page.go", "resources/image.go", "resources/page/page.go",
        "resources/page/page_nop.go", "resources/page/page_outputformat.go", "resources/page/weighted.go",
        "resources/postpub/postpub.go", "resources/resource.go", "resources/transform.go",
    ],
    "def-lang": ["hugolib/hugo_sites.go", "hugolib/site.go", "deps/deps.go", "helpers/pathspec.go", "hugolib/paths/paths.go"],
    "callers-lang": [
        "hugolib/paths/paths.go", "helpers/pathspec.go", "hugolib/content_map_page.go", "hugolib/hugo_sites.go",
        "hugolib/page__meta.go", "hugolib/page__ref.go", "hugolib/site.go", "resources/image_cache.go", "resources/resource.go",
    ],
    "hover-converter": ["hugolib/page__meta.go", "hugolib/site.go", "deps/deps.go", "helpers/content.go", "markup/markup.go"],
    "bug-pathparser": ["common/paths/pathparser.go"],
    "diag-collections": ["tpl/collections/where.go", "tpl/collections/merge.go"],
}
# Older groups kept so previous sessions can be summarized. Do not use them for
# a new measurement: several prompts already named the answer, and tasks shared
# a thread, so a later task inherited the earlier search.
# sem-*: one task, one session. The prompt states the question and not the answer.
#   impl: types that implement Permalinker, including through embedding
#   def: which declaration the call s.Lang() at a given line resolves to
#   callers: callers of paths.Paths.Lang, excluding other Lang methods
#   rename: the function paths.Sanitize only, not methods that share the name
#   bigrename: loggers.NewDefault, 51 calls in 32 files, beside hugofs.NewDefault
#   method: Partition.GetOrCreate, 26 of 53 `.GetOrCreate(` calls; three other types share the name
# overhead: the test command names the package; the fault is one local line.
GROUPS = {
    "lsp": ["impact-absurl", "callers-sanitize", "rename-uniquestrings", "iface-filewatcher"],
    "control": ["search-wordcount", "bug-sanitize", "signature-firstupper"],
    "tools-a": ["impl-permalinker", "def-lang"],
    "tools-b": ["callers-lang", "diag-collections"],
    "tools-c": ["hover-converter", "bug-pathparser"],
    "sem-impl": ["impl-permalinker"],
    "sem-def": ["def-lang"],
    "sem-callers": ["callers-lang"],
    "sem-rename": ["rename-path-sanitize"],
    "sem-bigrename": ["rename-logger"],
    "sem-method": ["rename-method"],
    "sem-refs": ["refs-getorcreate"],
    "overhead": ["bug-sanitize"],
}
WARMUP_FILES = ["markup/rst/convert.go"]
MAX_ATTEMPTS = 3
WARMUP_PROMPT = (
    "Use get_definition on the name Supports in markup/rst/convert.go. "
    "Reply with the file and line of that declaration only. Do not modify any file."
)
# Only the MCP arm has a language server to start. Without get_definition the
# baseline agent searched for the answer and spent up to 400k tokens that are
# not counted but drain the usage limit.
BASELINE_WARMUP_PROMPT = "Reply with the word ready. Do not run any command and do not modify any file."
if CORPUS in ("typeorm", "hono", "fastapi"):
    TASK_FILES, GROUPS = m.TASK_FILES, m.GROUPS
    WARMUP_FILES, WARMUP_PROMPT = m.WARMUP_FILES, m.WARMUP_PROMPT
RETRY_PROMPT = "That is not correct yet. Look again and fix it."
# The harness resets the tree between tasks; without saying so, the agent trusts
# its memory of earlier edits (e.g. a finished rename) instead of the files.
WARMUP = True
# --guidance: the MCP arm also gets the usage block setup --apply installs.
GUIDANCE = False
TASK_PREFIX = "New task. The working tree was reset to a clean commit, so changes from earlier tasks are gone.\n\n"
FIELDS = ["group", "lap", "position", "task", "arm", "attempts", "passed", "seconds", "input_tokens", "cached_input_tokens",
          "noncached_input_tokens", "output_tokens", "mcp_calls", "tools", "model_requests", "profile", "error",
          "first_mcp_seconds"]


def used_cli(command):
    return bool(re.search(r"\bcodeveloce\s+(search|def|refs|callers|impl|describe|outline|follow|rename|imports|refactor|check|review|call)\b", command or ""))


class Session:
    """One long-lived codex app-server with one thread."""

    def __init__(self, work: Path, arm: str, log_dir: Path, env: dict, cache: Path):
        log_dir.mkdir(parents=True, exist_ok=True)
        # The Go build cache lives outside the workspace. Without this writable root the
        # sandbox makes every `go test` fail with "read-only file system".
        roots = [str(cache)]
        roots += [str(path) for path in getattr(m, "WRITABLE_ROOTS", [])]
        command = [m.CODEX, "app-server", "--stdio",
                   "-c", "sandbox_workspace_write.network_access=false",
                   "-c", "sandbox_workspace_write.writable_roots=[" + ",".join(json.dumps(path) for path in roots) + "]",
                   "-c", f'model_reasoning_effort="{m.EFFORT}"']
        if arm == "mcp":
            command += [
                "-c", f'mcp_servers.codeveloce.command="{m.MCP}"',
                "-c", 'mcp_servers.codeveloce.args=["--workspace","' + str(work) + '","--result-format","readable"]',
                "-c", 'mcp_servers.codeveloce.default_tools_approval_mode="approve"',
            ]
        if arm in ("skills", "instructions", "hint"):
            # The workspace-write sandbox denies Unix socket creation.
            env = dict(env, CODEVELOCE_IN_PROCESS="1")
        self.work = work
        self.trace = (log_dir / "trace.jsonl").open("w")
        self.errs = (log_dir / "stderr.txt").open("w")
        self.proc = subprocess.Popen(command, cwd=work, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=self.errs, bufsize=0)
        self.rid = 0
        self.events: list[dict] = []
        self.prev_total: dict = {}
        self.thread = ""
        deadline = time.monotonic() + 120
        self.wait_id(self.send("initialize", {"clientInfo": {"name": "compare-session", "version": "1"}}), deadline)
        self.send("initialized", notification=True)
        self.open_thread()

    def open_thread(self) -> None:
        """Start a thread with an empty transcript. Token totals belong to that thread.

        The warmup turn stays on the first thread. The counted task uses a new
        thread so the warmup's tool output is not part of the measured prompt.
        The app-server, and therefore the MCP process and gopls, keep running.
        """
        deadline = time.monotonic() + 120
        reply = self.wait_id(self.send("thread/start", {
            "cwd": str(self.work), "model": m.MODEL, "ephemeral": True,
            "approvalPolicy": "never", "sandbox": "workspace-write",
        }), deadline)
        self.thread = reply["thread"]["id"]
        self.prev_total = {}

    def send(self, method: str, params: dict | None = None, notification: bool = False) -> int:
        self.rid += 1
        packet: dict = {"jsonrpc": "2.0", "method": method}
        if not notification:
            packet["id"] = self.rid
        if params is not None:
            packet["params"] = params
        assert self.proc.stdin is not None
        self.proc.stdin.write((json.dumps(packet) + "\n").encode())
        self.proc.stdin.flush()
        return self.rid

    def recv(self, deadline: float) -> dict:
        while time.monotonic() < deadline:
            if self.proc.poll() is not None:
                raise RuntimeError(f"codex exited {self.proc.returncode}")
            ready, _, _ = select.select([self.proc.stdout], [], [], 0.5)
            if not ready:
                continue
            assert self.proc.stdout is not None
            line = self.proc.stdout.readline()
            if not line:
                raise RuntimeError("codex pipe closed")
            try:
                event = json.loads(line)
            except json.JSONDecodeError:
                continue
            self.trace.write(json.dumps({"event": event}) + "\n")
            self.trace.flush()
            self.events.append(event)
            method = event.get("method", "")
            assert self.proc.stdin is not None
            if "id" in event and method == "mcpServer/elicitation/request":
                self.proc.stdin.write((json.dumps({"jsonrpc": "2.0", "id": event["id"], "result": {"action": "accept", "content": {}}}) + "\n").encode())
                self.proc.stdin.flush()
            elif "id" in event and str(method).endswith("requestApproval"):
                self.proc.stdin.write((json.dumps({"jsonrpc": "2.0", "id": event["id"], "result": {"decision": "decline"}}) + "\n").encode())
                self.proc.stdin.flush()
            return event
        raise TimeoutError("app-server event timed out")

    def wait_id(self, request_id: int, deadline: float) -> dict:
        for _ in range(5000):
            event = self.recv(deadline)
            if event.get("id") == request_id:
                if event.get("error"):
                    raise RuntimeError(str(event["error"])[:600])
                return event.get("result") or {}
        raise TimeoutError("response not found")

    def turn(self, prompt: str, timeout: int) -> dict:
        """Send one prompt and return time and the token increase for this turn only."""
        start = len(self.events)
        deadline = time.monotonic() + timeout
        reply = self.wait_id(self.send("turn/start", {
            "threadId": self.thread, "input": [{"type": "text", "text": prompt}], "effort": m.EFFORT,
        }), deadline)
        turn_id = reply["turn"]["id"]
        begin = time.monotonic()
        deadline = begin + timeout
        status = "timeout"
        for _ in range(20000):
            event = self.recv(deadline)
            info = event.get("params", {}).get("turn", {})
            if info.get("id") != turn_id:
                continue
            if event.get("method") == "turn/completed":
                status = info.get("status") or "completed"
                break
            if event.get("method") == "turn/failed":
                status = "failed"
                break
        seconds = time.monotonic() - begin
        total = dict(self.prev_total)
        calls = 0
        tools: list[str] = []
        requests = 0
        answer = ""
        usage_limited = False
        first_mcp: float | None = None
        for event in self.events[start:]:
            method = event.get("method")
            params = event.get("params", {})
            err = params.get("error") or params.get("turn", {}).get("error") or {}
            if isinstance(err, dict) and err.get("codexErrorInfo") == "usageLimitExceeded":
                usage_limited = True
            if method == "thread/tokenUsage/updated" and params.get("threadId") == self.thread:
                total = params.get("tokenUsage", {}).get("total", {}) or total
                requests += 1
            item = params.get("item", {})
            if method == "item/completed" and item.get("type") == "mcpToolCall":
                # Cold start shows up as the first call's duration: Codex
                # starts a new MCP process for every thread.
                if calls == 0 and item.get("durationMs") is not None:
                    first_mcp = float(item["durationMs"]) / 1000
                calls += 1
                name = str(item.get("tool") or "?")
                if item.get("error") or item.get("status") not in (None, "completed"):
                    name += "!"
                tools.append(name)
            if method == "item/completed" and item.get("type") == "commandExecution" and used_cli(item.get("command")):
                tools.append("codeveloce-cli")
            if method == "item/completed" and item.get("type") == "agentMessage":
                answer = str(item.get("text") or answer)

        def delta(key: str) -> int:
            return int(total.get(key) or 0) - int(self.prev_total.get(key) or 0)

        result = {
            "status": status, "seconds": seconds, "answer": answer, "usage_limited": usage_limited,
            "mcp_calls": calls, "tools": ",".join(tools), "first_mcp_seconds": first_mcp,
            "model_requests": requests,
            "input_tokens": delta("inputTokens"), "cached_input_tokens": delta("cachedInputTokens"),
            "output_tokens": delta("outputTokens"),
        }
        self.prev_total = total
        return result

    def close(self) -> None:
        self.proc.terminate()
        try:
            self.proc.wait(timeout=5)
        except subprocess.TimeoutExpired:
            self.proc.kill()
        self.trace.close()
        self.errs.close()


def git(work: Path, *args: str, ok: bool = False) -> str:
    env = os.environ.copy()
    env.update(GIT_AUTHOR_DATE="2000-01-01T00:00:00+00:00", GIT_COMMITTER_DATE="2000-01-01T00:00:00+00:00")
    proc = subprocess.run(["git", "-c", "user.name=Benchmark", "-c", "user.email=bench@example.invalid", *args],
                          cwd=work, env=env, capture_output=True, text=True, timeout=180)
    if proc.returncode and not ok:
        raise RuntimeError(f"git {' '.join(args)}: {proc.stderr[-400:]}")
    return proc.stdout.strip()


def seal_tree(work: Path) -> None:
    """Leave one commit whose patch is the whole tree, not the planted edit.

    A normal commit of the mutation makes `git show` or `git log -1 -p` print
    the bug. Detach, drop every branch and the origin, then commit an orphan.
    """
    git(work, "checkout", "--detach", "-q")
    for name in git(work, "for-each-ref", "--format=%(refname:short)", "refs/heads").splitlines():
        git(work, "branch", "-D", name)
    git(work, "checkout", "--orphan", "sealed")
    git(work, "add", "-A")
    git(work, "commit", "-qm", "base")
    git(work, "remote", "remove", "origin", ok=True)
    # Tags and remote-tracking refs still point at the original history. Diffing
    # against one of them prints the planted edit on its own.
    for ref in git(work, "for-each-ref", "--format=%(refname)").splitlines():
        if ref != "refs/heads/sealed":
            git(work, "update-ref", "-d", ref)
    git(work, "reflog", "expire", "--expire=now", "--all")


def validate_group(tasks: list[str]) -> None:
    """Refuse a group where one task's file would teach a later task the answer."""
    owner: dict[str, str] = {}
    for task in tasks:
        if task not in m.TASKS:
            raise SystemExit(f"unknown task {task}")
        if task not in TASK_FILES:
            raise SystemExit(f"{task} has no file list; add one before it can share a session")
        for path in TASK_FILES[task]:
            if path in WARMUP_FILES:
                raise SystemExit(f"{task} reads {path}, which the warmup task also reads")
            previous = owner.get(path)
            if previous:
                raise SystemExit(f"{previous} and {task} both read {path}; they cannot share a session")
            owner[path] = task


def make_workspace(name: str, arm: str = "baseline", *, claude=False) -> tuple[Path, str]:
    dest = OUT / "work" / name
    suffix = 1
    while dest.exists():
        suffix += 1
        dest = OUT / "work" / f"{name}-{suffix}"
    if CORPUS in ("typeorm", "hono", "fastapi"):
        m.make_workspace(dest)
    else:
        head = m.run(["git", "rev-parse", "HEAD"], m.HUGO).stdout.strip()
        if head != m.HUGO_COMMIT:
            raise RuntimeError(f"hugo is {head}, want {m.HUGO_COMMIT}")
        proc = m.run(["git", "clone", "--local", "--quiet", str(m.HUGO), str(dest)], m.HUGO, timeout=180)
        if proc.returncode:
            raise RuntimeError(proc.stderr[-400:])
        (dest / "AGENTS.md").write_text(m.AGENTS)
    if arm in ("skills", "instructions", "hint"):
        source = Path(__file__).resolve().parents[2] / "skills/codeveloce"
        if arm in ("skills", "hint"):
            root = ".claude" if claude else ".agents"
            shutil.copytree(source, dest / root / "skills/codeveloce")
            if arm == "hint":
                with (dest / "AGENTS.md").open("a") as rules:
                    rules.write("\nFor symbol references and callers, use the codeveloce skill.\n")
        else:
            with (dest / "AGENTS.md").open("a") as rules:
                rules.write("\n" + (source / "SKILL.md").read_text().split("---", 2)[2])
            shutil.copytree(source / "references", dest / "references")
    if arm == "mcp" and GUIDANCE:
        # What `codeveloce-mcp setup --apply` writes to ~/.codex/AGENTS.md;
        # Codex reads the global and the project AGENTS.md together.
        block = subprocess.run([m.MCP, "guidance"], capture_output=True, text=True, check=True).stdout
        agents = dest / "AGENTS.md"
        agents.write_text(agents.read_text().rstrip("\n") + "\n\n" + block)
    git(dest, "add", "-A")
    git(dest, "commit", "-qm", "base")
    return dest, git(dest, "rev-parse", "HEAD")


def setup_task(task_id: str, work: Path, base: str) -> None:
    """Reset the shared workspace and apply this task's planted fault, if any."""
    git(work, "reset", "--hard", "-q", base)
    git(work, "clean", "-fdq")
    task = m.TASKS[task_id]
    for rel, before, after in m.mutations(task):
        path = work / rel
        text = path.read_text()
        if text.count(before) != 1:
            raise RuntimeError(f"mutation not unique in {rel}")
        path.write_text(text.replace(before, after, 1))
    if "add" in task:
        planted = task["add"]
        adds = list(planted) if isinstance(planted, list) and planted and isinstance(planted[0], (tuple, list)) else [planted]
        for rel, contents in adds:
            path = work / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(contents)
    seal_tree(work)


def remove_hidden_tests(task_id: str, work: Path) -> None:
    """The grader writes its own tests; the agent must not see them on a retry."""
    task = m.TASKS[task_id]
    paths = []
    if task.get("hidden_test"):
        paths.append(task["hidden_test"][0])
    if task["kind"] == "signature":
        paths.append("helpers/firstupper_hidden_test.go")
    for rel in paths:
        (work / rel).unlink(missing_ok=True)


def run_session(group: str, lap: int, arm: str, order: list[str], timeout: int) -> None:
    """Rows are saved after every task to a .partial file, renamed once the session finishes.

    An interrupted session is rerun from the start, because a new session would not
    have the same conversation history."""
    name = f"lap{lap}-{group}-{arm}"
    sessions = OUT / "sessions"
    sessions.mkdir(parents=True, exist_ok=True)
    partial = sessions / f"{name}.partial.csv"
    work, base = make_workspace(name, arm)
    cache = OUT / "gocache" / "shared"
    env = m.go_env(cache)
    for task_id in order:
        m.prebuild(task_id, work, env)
    log_dir = OUT / "logs" / name
    if log_dir.exists():
        log_dir = log_dir.with_name(f"{name}-{int(time.time())}")
    session = Session(work, arm, log_dir, env, cache)
    handle = partial.open("w", newline="")
    writer = csv.DictWriter(handle, fieldnames=FIELDS)
    writer.writeheader()
    complete = False
    try:
        if WARMUP:
            warm = session.turn(WARMUP_PROMPT if arm == "mcp" else BASELINE_WARMUP_PROMPT, timeout)
            print(f"warmup {group} {arm}: {warm['seconds']:.0f}s input={warm['input_tokens']} mcp={warm['mcp_calls']} tools={warm['tools']}", flush=True)
        # Counted turns run on a clean thread. gopls stays up in the MCP process.
        session.open_thread()
        git(work, "reset", "--hard", "-q", base)
        for position, task_id in enumerate(order, 1):
            setup_task(task_id, work, base)
            prompt = TASK_PREFIX + m.TASKS[task_id]["prompt"]
            total = {"seconds": 0.0, "input_tokens": 0, "cached_input_tokens": 0, "output_tokens": 0, "mcp_calls": 0, "model_requests": 0}
            tool_names: list[str] = []
            first_mcp = None
            attempts = 0
            passed = False
            error = ""
            while attempts < MAX_ATTEMPTS:
                attempts += 1
                try:
                    result = session.turn(prompt, timeout)
                except (TimeoutError, RuntimeError) as exc:
                    error = str(exc)[:200]
                    break
                if result.get("usage_limited"):
                    print(f"usage limit reached during {task_id}; this attempt is not graded", flush=True)
                    raise SystemExit(3)
                for key in total:
                    total[key] += result[key]
                tool_names.extend(part for part in str(result.get("tools") or "").split(",") if part)
                if first_mcp is None and result.get("first_mcp_seconds") is not None:
                    first_mcp = result["first_mcp_seconds"]
                graded = m.grade(task_id, work, result["answer"], cache)
                remove_hidden_tests(task_id, work)
                (log_dir / f"grade-{position}-{task_id}-{attempts}.json").write_text(json.dumps(graded, ensure_ascii=False, indent=2))
                if graded["passed"]:
                    passed = True
                    break
                if result["status"] != "completed":
                    error = result["status"]
                    break
                prompt = RETRY_PROMPT
            writer.writerow({
                "group": group, "lap": lap, "position": position, "task": task_id, "arm": arm, "attempts": attempts, "passed": passed,
                "seconds": round(total["seconds"], 1), "input_tokens": total["input_tokens"],
                "cached_input_tokens": total["cached_input_tokens"],
                "noncached_input_tokens": total["input_tokens"] - total["cached_input_tokens"],
                "output_tokens": total["output_tokens"], "mcp_calls": total["mcp_calls"],
                "tools": " ".join(tool_names),
                "model_requests": total["model_requests"], "profile": "", "error": error,
                "first_mcp_seconds": "" if first_mcp is None else round(first_mcp, 2),
            })
            handle.flush()
            print(f"lap {lap} {group} {arm} {task_id}: attempts={attempts} passed={passed} {total['seconds']:.0f}s mcp_calls={total['mcp_calls']} tools={','.join(tool_names)}", flush=True)
            if error:
                break
        else:
            complete = True
    finally:
        session.close()
        handle.close()
        # Keep the agent's diff, then drop the tree: every workspace hard-links the
        # corpus node_modules, and ext4 allows 65000 links per file.
        diff = git(work, "diff", base, ok=True)
        log_dir.mkdir(parents=True, exist_ok=True)
        (log_dir / "final.diff").write_text(diff)
        shutil.rmtree(work, ignore_errors=True)
    if complete:
        partial.rename(sessions / f"{name}.csv")


def summarize() -> None:
    rows = []
    for path in sorted((OUT / "sessions").glob("*.csv")):
        if not path.name.endswith(".partial.csv"):
            rows += list(csv.DictReader(path.open()))
    if not rows:
        print("no complete sessions")
        return
    def med(xs: list[dict], key: str) -> float:
        return statistics.median(float(x[key]) for x in xs)

    groups = []
    for row in rows:
        group = row.get("group") or ""
        if group not in groups:
            groups.append(group)
    for group in groups:
        grouped = [x for x in rows if (x.get("group") or "") == group]
        tasks = []
        for row in grouped:
            if row["task"] not in tasks:
                tasks.append(row["task"])
        label = group or "session"
        print(f"\n[{label}]")
        for row in grouped:
            print(f"lap {row['lap']} {row['arm']:9} {row['task']:22} {float(row['seconds']):>6.0f}s "
                  f"in={float(row['input_tokens']) / 1000:.0f}k unc={float(row['noncached_input_tokens']) / 1000:.1f}k "
                  f"att={row['attempts']} pass={row['passed']} mcp={row['mcp_calls']} {row.get('tools') or ''}")
        print(f"{'task':22} {'arm':9} {'n':>2} {'correct':>8} {'sec min/med/max':>16} {'input k':>8} {'uncached k':>10} calls")
        sums = {arm: [0.0] * 3 for arm in ("baseline", "mcp", "skills", "instructions", "hint")}
        for task in tasks:
            for arm in ("baseline", "mcp", "skills", "instructions", "hint"):
                xs = [x for x in grouped if x["task"] == task and x["arm"] == arm]
                if not xs:
                    continue
                ok = sum(x["passed"] == "True" for x in xs)
                secs = [float(x["seconds"]) for x in xs]
                calls = ",".join(str(int(float(x["mcp_calls"])) + x["tools"].split().count("codeveloce-cli")) for x in xs)
                print(f"{task:22} {arm:9} {len(xs):>2} {ok:>4}/{len(xs):<3} "
                      f"{min(secs):>5.0f}/{statistics.median(secs):>4.0f}/{max(secs):>4.0f} "
                      f"{med(xs, 'input_tokens') / 1000:>8.0f} {med(xs, 'noncached_input_tokens') / 1000:>10.1f} {calls}")
                sums[arm][0] += med(xs, "seconds")
                sums[arm][1] += med(xs, "input_tokens")
                sums[arm][2] += med(xs, "noncached_input_tokens")
        b, x = sums["baseline"], sums["mcp"]
        if b[0] and x[0]:
            print(f"sum of per-task medians: time {b[0]:.0f}s -> {x[0]:.0f}s ({(x[0] / b[0] - 1) * 100:+.0f}%), "
                  f"input {b[1] / 1000:.0f}k -> {x[1] / 1000:.0f}k ({(x[1] / b[1] - 1) * 100:+.0f}%), "
                  f"uncached {b[2] / 1000:.0f}k -> {x[2] / 1000:.0f}k ({(x[2] / b[2] - 1) * 100:+.0f}%)")


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--tasks", default="", help="one disjoint group; overrides --groups")
    parser.add_argument("--groups", default="sem-impl,sem-def,sem-callers,sem-rename,overhead")
    parser.add_argument("--arms", default="baseline,mcp", help="comma-separated: baseline,mcp,skills,instructions,hint")
    parser.add_argument("--laps", type=int, default=2)
    parser.add_argument("--timeout", type=int, default=600)
    parser.add_argument("--summary", action="store_true")
    parser.add_argument("--no-warmup", action="store_true", help="skip the uncounted first turn (the MCP prewarms on its own)")
    parser.add_argument("--jobs", type=int, default=1, help="sessions run in parallel; each has its own workspace")
    parser.add_argument("--guidance", action="store_true", help="MCP arm: add the setup --apply usage block to AGENTS.md")
    parser.add_argument("--check", action="store_true", help="check that every group is disjoint and exit")
    args = parser.parse_args()
    missing = sorted(set(m.TASKS) - set(TASK_FILES))
    if missing:
        raise SystemExit(f"tasks missing from TASK_FILES: {', '.join(missing)}")
    if args.tasks:
        groups = {"tasks": args.tasks.split(",")}
    else:
        groups = {name: GROUPS[name] for name in args.groups.split(",")}
    for name, tasks in groups.items():
        validate_group(tasks)
    if args.check:
        for name, tasks in groups.items():
            print(f"{name}: {', '.join(tasks)}")
        return
    OUT.mkdir(parents=True, exist_ok=True)
    if args.summary:
        summarize()
        return
    global WARMUP, GUIDANCE
    WARMUP = not args.no_warmup
    GUIDANCE = args.guidance
    runs = []
    for lap in range(1, args.laps + 1):
        selected = [arm for arm in args.arms.split(",") if arm]
        arms = selected if lap % 2 else selected[::-1]
        for group, tasks in groups.items():
            shift = (lap - 1) % len(tasks)
            order = tasks[shift:] + tasks[:shift]
            for arm in arms:
                if (OUT / "sessions" / f"lap{lap}-{group}-{arm}.csv").exists():
                    continue
                runs.append((group, lap, arm, order))

    stop = threading.Event()

    def run(spec: tuple) -> None:
        group, lap, arm, order = spec
        if stop.is_set():
            return
        print(f"== lap {lap} {group} {arm}: {', '.join(order)}", flush=True)
        try:
            run_session(group, lap, arm, order, args.timeout)
        except SystemExit:  # usage limit: start no further sessions
            stop.set()
        except Exception as exc:  # one failed session must not stop the others
            print(f"session lap{lap}-{group}-{arm} failed: {exc}", flush=True)

    with ThreadPoolExecutor(max_workers=max(1, args.jobs)) as pool:
        for future in [pool.submit(run, spec) for spec in runs]:
            future.result()
    summarize()


if __name__ == "__main__":
    main()
