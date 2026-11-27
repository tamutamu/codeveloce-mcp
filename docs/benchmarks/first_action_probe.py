#!/usr/bin/env python3
"""Record the first action Codex takes on each Hono task, with the MCP attached.

A full A/B lap costs minutes per task. Whether the scene tool is chosen is
decided by the first action, so this stops each run there. It is a screening
step only; conclusions still come from compare_session.py.
"""
from __future__ import annotations

import argparse
import json
import os
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path

sys.path.insert(0, str(Path(__file__).parent))
os.environ.setdefault("COMPARE_CORPUS", "hono")
import hono_tasks as m  # noqa: E402

PREFIX = "New task. The working tree was reset to a clean commit, so changes from earlier tasks are gone.\n\n"
GROUP_TASK = {g: ids[0] for g, ids in m.GROUPS.items()}


def first_action(task_id: str, work: Path, mcp: str) -> str:
    command = [m.CODEX, "exec", "--json", "--skip-git-repo-check", "-s", "read-only",
               "-c", f'model_reasoning_effort="{m.EFFORT}"',
               "-c", f'mcp_servers.simple-lsp.command="{mcp}"',
               "-c", 'mcp_servers.simple-lsp.args=["--workspace","' + str(work) + '","--result-format","readable"]',
               "-c", 'mcp_servers.simple-lsp.default_tools_approval_mode="approve"',
               PREFIX + m.TASKS[task_id]["prompt"]]
    proc = subprocess.Popen(command, cwd=work, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                            stderr=subprocess.DEVNULL, text=True)
    found = "none"
    try:
        for line in proc.stdout:
            try:
                event = json.loads(line)
            except json.JSONDecodeError:
                continue
            item = event.get("item") or {}
            kind = item.get("type") or item.get("item_type") or ""
            if event.get("type") != "item.started" and event.get("type") != "item.completed":
                continue
            if kind == "mcp_tool_call":
                found = "mcp:" + str(item.get("tool"))
                break
            if kind == "command_execution":
                found = "cmd:" + str(item.get("command"))[:120]
                break
    finally:
        proc.kill()
        proc.wait()
    return found


def main() -> None:
    parser = argparse.ArgumentParser()
    parser.add_argument("--groups", default="impl,def,refs,rename")
    parser.add_argument("--samples", type=int, default=2)
    parser.add_argument("--work", default="/tmp/hono-probe")
    parser.add_argument("--mcp", default=m.MCP)
    args = parser.parse_args()
    jobs = [(g, i) for g in args.groups.split(",") for i in range(args.samples)]
    with ThreadPoolExecutor(max_workers=4) as pool:
        results = list(pool.map(lambda job: (job, first_action(GROUP_TASK[job[0]], Path(args.work), args.mcp)), jobs))
    for (group, i), action in results:
        print(f"{group} {i}: {action}")


if __name__ == "__main__":
    main()
