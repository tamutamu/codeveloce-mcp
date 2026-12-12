"""Measure MCP check_errors in an isolated copy of this repository with warm gopls."""

import itertools
import json
import shutil
import statistics
import subprocess
import tempfile
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]


class Client:
    def __init__(self, process):
        self.process = process
        self.ids = itertools.count(1)
        self.send(
            "initialize",
            {
                "protocolVersion": "2025-06-18",
                "capabilities": {},
                "clientInfo": {"name": "freshness-benchmark", "version": "1"},
            },
        )
        self.send("notifications/initialized", {})

    def send(self, method, params):
        request = {"jsonrpc": "2.0", "method": method, "params": params}
        if method.startswith("notifications/"):
            print(json.dumps(request), file=self.process.stdin, flush=True)
            return None
        request["id"] = next(self.ids)
        print(json.dumps(request), file=self.process.stdin, flush=True)
        for line in self.process.stdout:
            response = json.loads(line)
            if response.get("id") == request["id"]:
                if "error" in response:
                    raise RuntimeError(response["error"])
                return response["result"]
        raise RuntimeError("MCP connection closed")

    def call(self, tool, **args):
        result = self.send("tools/call", {"name": tool, "arguments": args})
        text = result["content"][0]["text"]
        if (
            result.get("isError")
            or "Incomplete:" in text
            or "Context unverified" in text
        ):
            raise RuntimeError(text)
        return text


def measure(client, root):
    path = "internal/core/types.go"
    for tool in (
        "find_references",
        "get_incoming_calls",
        "describe_symbol",
        "get_definition",
    ):
        arg = (
            "symbol_path"
            if tool in ("find_references", "get_incoming_calls")
            else "name"
        )
        client.call(tool, path=path, **{arg: "ClampLimit"})
    baseline = client.call("check_errors", paths=[path])
    if "0 error(s)" not in baseline or "Context " in baseline:
        raise RuntimeError(baseline)
    samples = [[], []]
    for i in range(20):
        for arm in (i % 2, 1 - i % 2):
            start = time.perf_counter()
            result = client.call(
                "check_errors", paths=[path], refresh_context=bool(arm)
            )
            samples[arm].append((time.perf_counter() - start) * 1000)
            if result != baseline:
                raise RuntimeError("Unexpected change without editing")
    for enabled, series in enumerate(samples):
        print(
            f"refresh_context={bool(enabled)} median={statistics.median(series):.2f} ms range={min(series):.2f}–{max(series):.2f} ms"
        )
    added = "internal/core/freshness_added.go"
    with (root / added).open("x") as f:
        f.write(
            "package core\nfunc Extra() (int,error) { return ClampLimit(5, 10, 1) }\n"
        )
    message = client.call("check_errors", paths=[added])
    if "0 error(s)" not in message or message.count("+" + added + ":2") != 2:
        raise RuntimeError(message)
    print("New reference and caller detected without type errors.")


def main():
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "workspace"
        root.mkdir()
        for item in ("internal", "cmd"):
            shutil.copytree(ROOT / item, root / item, symlinks=True)
        for file in ("go.mod", "go.sum", ".codeveloce.yaml"):
            shutil.copyfile(ROOT / file, root / file)
        print(len(list(root.rglob("*.go"))), "Go files")
        binary = Path(tmp) / "server"
        subprocess.run(
            ["go", "build", "-o", binary, "./cmd/codeveloce-mcp"], cwd=ROOT, check=True
        )
        with subprocess.Popen(
            [binary, "--workspace", root, "--result-format", "readable"],
            cwd=root,
            text=True,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
        ) as process:
            try:
                measure(Client(process), root)
            finally:
                process.stdin.close()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    raise


if __name__ == "__main__":
    main()
