"""Measure CLI and stdio MCP from the same build without model or grading time."""
import argparse
import csv
import hashlib
import json
import os
from pathlib import Path
import select
import shutil
import subprocess
import tempfile
import time

# First query is the target, second the unrelated priming query, third a follow-up.
QUERIES = {
    "hono": [("refs", "src/utils/url.ts", "checkOptionalParameter"),
             ("refs", "src/compose.ts", "compose"), ("callers", "src/utils/url.ts", "mergePath")],
    "hugo": [("refs", "cache/dynacache/dynacache.go", "Partition.GetOrCreate"),
             ("refs", "cache/dynacache/dynacache.go", "GetOrCreatePartition"),
             ("callers", "hugolib/paths/paths.go", "Paths.Lang")],
}
TOOLS = {"refs": "find_references", "callers": "get_incoming_calls"}


class Stdio:
    def __init__(self, exe, work, env):
        self.proc = subprocess.Popen([exe, "--shared", "--result-format", "readable"],
                                     cwd=work, env=env, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
        self.seq = 0

    def rpc(self, method, params, notify=False):
        self.seq += 1
        msg = dict(jsonrpc="2.0", method=method, params=params)
        if not notify:
            msg["id"] = self.seq
        self.proc.stdin.write(json.dumps(msg).encode() + b"\n")
        self.proc.stdin.flush()
        if notify:
            return
        while select.select([self.proc.stdout], [], [], 90)[0]:
            line = self.proc.stdout.readline()
            if not line:
                raise RuntimeError("MCP server exited")
            response = json.loads(line)
            if response.get("id") == self.seq:
                if "error" in response:
                    raise RuntimeError(response["error"])
                return response["result"]
        raise TimeoutError(method)

    def initialize(self):
        self.rpc("initialize", dict(protocolVersion="2025-03-26", capabilities={},
                                    clientInfo=dict(name="response-time", version="1")))
        self.rpc("notifications/initialized", {}, True)
        self.rpc("tools/list", {})

    def query(self, op, path, symbol):
        result = self.rpc("tools/call", dict(name=TOOLS[op], arguments=dict(path=path, symbol_path=symbol)))
        return not result.get("isError"), "\n".join(item["text"] for item in result["content"])

    def close(self):
        self.proc.stdin.close()
        self.proc.wait(timeout=10)


def pids(runtime, repo):
    records = list(Path(runtime).glob("*.json"))
    if len(records) != 1:
        raise RuntimeError(f"expected one daemon, got {records}")
    pid = json.loads(records[0].read_text())["pid"]
    children = subprocess.run(["ps", "-o", "pid=,args=", "--ppid", str(pid)], text=True,
                              capture_output=True, check=True).stdout.splitlines()
    name = "gopls" if repo == "hugo" else "typescript-language-server"
    return pid, next(int(line.split()[0]) for line in children if name in line)


def measure(exe, root, repo, arm, lap, cold, writer, fh):
    target, prime, follow = QUERIES[repo]
    work = root / repo
    steps = [("cold", target)] if cold else [
        ("prime", prime), ("warm", target), ("repeat", target), ("follow", follow)]
    with tempfile.TemporaryDirectory(dir="/tmp", prefix="cvbench-") as runtime:
        env = dict(os.environ, CODEVELOCE_RUNTIME_DIR=runtime, CODEVELOCE_IN_PROCESS="0")
        client = None
        original = None
        try:
            for phase, query in steps:
                start = time.perf_counter()
                if arm == "mcp" and client is None:
                    client = Stdio(exe, work, env)
                    client.initialize()
                sent = time.perf_counter()
                if client:
                    ok, body = client.query(*query)
                else:
                    p = subprocess.run([exe, *query], cwd=work, env=env, text=True,
                                       capture_output=True, timeout=90)
                    ok, body = p.returncode == 0, p.stdout or p.stderr
                end = time.perf_counter()
                current = pids(runtime, repo)
                if original and original != current:
                    raise RuntimeError(f"process changed: {original} -> {current}")
                original = current
                text = body.strip()
                ok = ok and "Incomplete:" not in text and text.startswith("## " + TOOLS[query[0]])
                row = [repo, lap, arm, phase, query[2], round(end-start, 4), round(end-sent, 4),
                       *current, ok, hashlib.sha256(text.encode()).hexdigest()[:16]]
                print(*row, text.splitlines()[0][:85] if text else "", flush=True)
                writer.writerow(row)
                fh.flush()
                if not ok and phase == "prime":
                    raise RuntimeError("warm-up failed")
        finally:
            if client:
                client.close()
            subprocess.run([exe, "shared", "stop"], env=env, cwd=work, check=True, capture_output=True)
            for _ in range(100):
                if not list(Path(runtime).glob("*.json")):
                    break
                time.sleep(.1)


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--exe", default=shutil.which("codeveloce"))
    parser.add_argument("--root", type=Path, default=Path.home() / "bench")
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    with args.output.open("x") as fh:
        writer = csv.writer(fh, lineterminator="\n")
        writer.writerow("repo lap arm phase symbol seconds request_seconds daemon_pid lsp_pid complete digest".split())
        for lap in range(1, 4):
            for i, repo in enumerate(QUERIES):
                for arm in (["cli", "mcp"] if (lap+i)%2 else ["mcp", "cli"]):
                    for cold in ([True, False] if lap%2 else [False, True]):
                        measure(args.exe, args.root, repo, arm, lap, cold, writer, fh)
