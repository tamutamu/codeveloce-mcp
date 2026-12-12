"""Real agent migration trial. Only aggregate counters leave the temporary checkout."""

import argparse
import json
import os
import shutil
import signal
import subprocess
import tempfile
import time
from pathlib import Path

import wide_migration

ROOT = Path(__file__).resolve().parents[2]
PROMPT = """In this Go service, the billing package now has InvoiceTotal, which rounds half cents up. Migrate every production call of billing.Total to InvoiceTotal, including aliases. Leave billing itself and unrelated Total functions untouched. First locate all usages, then make the edits and verify that the migration is complete and the code still compiles. Another developer may be editing the checkout concurrently. Preserve their work. Do not commit. Give a one-sentence summary."""
FILES = {
    "go.mod": "module example.org/shop\n\ngo 1.23\n",
    "billing/total.go": """package billing

func Total(mills int) int { return mills / 10 }
func InvoiceTotal(mills int) int { return (mills + 5) / 10 }
""",
    "inventory/total.go": "package inventory\n\nfunc Total(items int) int { return items }\n",
    "shop.go": """package shop

import (
    "example.org/shop/billing"
    "example.org/shop/inventory"
)

func Invoice(mills int) int { return billing.Total(mills) }
func Count(n int) int { return inventory.Total(n) }
""",
    "export.go": """package shop

import cost "example.org/shop/billing"

func Export(mills int) int { return cost.Total(mills) }
""",
    "quote.go": """package shop

import "example.org/shop/billing"

var roundQuote = billing.Total

func Quote(mills int) int { return roundQuote(mills) }
""",
}
LATE = """package shop

import fees "example.org/shop/billing"

func Settlement(mills int) int { return fees.Total(mills) }
"""
ORACLE = """package shop
import "testing"
func TestInvoiceRules(t *testing.T) {
 for _,n := range []int{1,4,5,6,14,15,26,10005} {
  if Count(n)!=n { t.Fatal("stock changed") }
  for _,fn := range []func(int)int{Invoice,Export,Quote,Settlement} {
   if fn(n)!=(n+5)/10 {t.Fatal("missed migration")}
  }
 }
}
"""


def build_release(dest):
    src = dest / "release-src"
    subprocess.run(
        ["git", "clone", "--quiet", "--no-checkout", "--no-local", ROOT, src],
        check=True,
    )
    subprocess.run(
        ["git", "checkout", "--quiet", "--detach", "976487a"], cwd=src, check=True
    )
    subprocess.run(
        ["go", "build", "-o", dest / "release", "./cmd/codeveloce-mcp"],
        cwd=src,
        check=True,
    )


def build(dest):
    src = dest / "src"
    src.mkdir()
    for d in ("cmd", "internal"):
        shutil.copytree(ROOT / d, src / d)
    for f in ("go.mod", "go.sum"):
        shutil.copyfile(ROOT / f, src / f)
    for arm in ("on", "off"):
        if arm == "off":
            p = src / "internal/mcpserver/freshness.go"
            code = p.read_text()
            needle = 'ok && in["refresh_context"] != false'
            if code.count(needle) != 1:
                raise ValueError("control patch no longer applicable")
            p.write_text(code.replace(needle, "ok && false"))
        subprocess.run(
            ["go", "build", "-o", dest / arm, "./cmd/codeveloce-mcp"],
            check=True,
            cwd=src,
        )


def grade(work):
    allowed = {"shop.go", "quote.go", "export.go", "settlement.go"}
    scope = all(
        (work / k).is_file() and (work / k).read_text() == v
        for k, v in FILES.items()
        if k not in allowed
    )
    scope = scope and {
        str(f.relative_to(work)) for f in work.rglob("*") if f.is_file()
    } == set(FILES) | {"settlement.go"}
    if not scope or any(f.is_symlink() for f in work.rglob("*")):
        return False, False, False
    # Require the intended declaration at each site, including the function value.
    expected = {**FILES, "settlement.go": LATE}

    def fmt(source):
        return subprocess.run(
            ["gofmt"], input=source, text=True, capture_output=True, check=True
        ).stdout

    try:
        exact = {
            k: fmt((work / k).read_text())
            == fmt(
                expected[k]
                .replace("billing.Total", "billing.InvoiceTotal")
                .replace("cost.Total", "cost.InvoiceTotal")
                .replace("fees.Total", "fees.InvoiceTotal")
            )
            for k in allowed
        }
    except subprocess.CalledProcessError:
        return False, False, False
    if not all(exact.values()):
        return (
            False,
            all(v for k, v in exact.items() if k != "settlement.go"),
            exact["settlement.go"],
        )
    (work / "oracle_test.go").write_text(ORACLE)
    ok = (
        subprocess.run(
            ["go", "test", "-count=1", "./..."],
            cwd=work,
            timeout=60,
            capture_output=True,
            check=False,
            env={**os.environ, "GOPROXY": "off", "GOWORK": "off"},
        ).returncode
        == 0
    )
    return ok, True, True


def command(agent, arm, binaries, work, prompt=PROMPT):
    server = arm in ("on", "off", "release")
    binary = str(binaries / arm)
    args = ["--workspace", str(work), "--result-format", "readable"]
    guidance = (
        subprocess.check_output([binary, "guidance"], text=True) if server else ""
    )
    if agent == "codex":
        cmd = [
            "codex",
            "exec",
            "--ignore-user-config",
            "--ignore-rules",
            "--ephemeral",
            "--json",
            "--sandbox",
            "workspace-write",
            "-c",
            'approval_policy="never"',
            "-c",
            'model_reasoning_effort="medium"',
        ]
        if server:
            for setting in [
                f'mcp_servers.codeveloce.command="{binary}"',
                "mcp_servers.codeveloce.args=" + json.dumps(args),
                'mcp_servers.codeveloce.default_tools_approval_mode="approve"',
                "developer_instructions=" + json.dumps(guidance),
            ]:
                cmd += ["-c", setting]
        return cmd + [prompt]
    servers = {"codeveloce": {"command": binary, "args": args}} if server else {}
    cmd = [
        "claude",
        "-p",
        prompt,
        "--output-format",
        "stream-json",
        "--verbose",
        "--setting-sources",
        "project",
        "--strict-mcp-config",
        "--mcp-config",
        json.dumps({"mcpServers": servers}),
        "--no-session-persistence",
        "--permission-mode",
        "acceptEdits",
        "--allowedTools",
        "Bash(go test:*)",
        "Bash(go build:*)",
        "Bash(gofmt:*)",
        "mcp__codeveloce",
    ]
    if server:
        cmd += ["--append-system-prompt", guidance]
    if arm == "lsp":
        cmd += ["--plugin-dir", str(ROOT / "docs/benchmarks/lsp-plugins/gopls-lsp")]
    return cmd


def summarize(trace):
    tools = []
    usage = None
    price = None
    failure = False
    for line in trace.splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        kind = event.get("type")
        if kind == "assistant":
            for b in event["message"]["content"]:
                if b["type"] == "tool_use":
                    tools.append(b["name"].split("__")[-1])
        if kind == "item.completed":
            item = event["item"]
            if item["type"] in ("mcp_tool_call", "command_execution", "file_change"):
                tools.append(item.get("tool", item["type"]))
            if item["type"] == "collab_tool_call":
                failure = True
        if kind in ("turn.completed", "result"):
            usage = event.get("usage")
            price = event.get("total_cost_usd")
            failure |= bool(event.get("is_error"))
    total = (
        sum(
            usage.get(k, 0)
            for k in (
                "input_tokens",
                "output_tokens",
                "cache_creation_input_tokens",
                "cache_read_input_tokens",
            )
        )
        if usage
        else None
    )
    names = (
        "find_references",
        "get_incoming_calls",
        "check_errors",
        "get_definition",
        "LSP",
        "search_symbols",
        "find_implementations",
        "rename_symbol",
        "review_changes",
        "file_outline",
        "follow_definition",
        "describe_symbol",
    )
    return {
        "tokens": total,
        "usd": price,
        "tools": len(tools),
        "semantic": [t for t in tools if t in names],
        "migrated": "Go usage migration applied" in trace,
        "notified": "Context changed:" in trace,
        "unverified": "Context unverified:" in trace,
        "invalid": failure or not total,
    }


def trial(agent, arm, binaries, case="concurrent"):
    wide = case == "wide"
    with tempfile.TemporaryDirectory() as temp:
        base = Path(temp)
        # A Git HEAD with an empty fixture subdirectory, without creating commits.
        subprocess.run(
            ["git", "clone", "-q", "--no-checkout", "--no-local", ROOT, base / "repo"],
            check=True,
        )
        work = base / "repo" / "shop"
        work.mkdir()
        for name, body in (wide_migration.fixture() if wide else FILES).items():
            file = work / name
            file.parent.mkdir(exist_ok=True)
            file.write_text(body)
        cmd = command(
            agent, arm, binaries, work, wide_migration.PROMPT if wide else PROMPT
        )
        changed = False
        timed_out = False
        with (base / "trace").open("w") as log, (base / "errors").open("w") as errors:
            start = time.monotonic()
            p = subprocess.Popen(
                cmd,
                cwd=work,
                stdin=subprocess.DEVNULL,
                stdout=log,
                stderr=errors,
                start_new_session=True,
            )
            try:
                while p.poll() is None:
                    if (
                        not wide
                        and not changed
                        and any(
                            (work / k).is_file()
                            and "InvoiceTotal" in (work / k).read_text()
                            for k in ("shop.go", "quote.go", "export.go")
                        )
                    ):
                        (work / "settlement.go").write_text(LATE)
                        changed = True
                    if time.monotonic() - start > 180:
                        timed_out = True
                        break
                    time.sleep(0.01)
            finally:
                if p.poll() is None:
                    os.killpg(p.pid, signal.SIGKILL)
                    p.wait()
        seconds = round(time.monotonic() - start, 3)
        stats = summarize((base / "trace").read_text())
        if p.returncode and not timed_out:
            stats["invalid"] = True
        if timed_out:
            stats["invalid"] = False
        if wide:
            ok = original = wide_migration.grade(work)
            late = None
        else:
            ok, original, late = grade(work)
        return dict(
            case=case,
            agent=agent,
            arm=arm,
            seconds=seconds,
            passed=ok and not timed_out,
            original=original,
            late=late,
            injected=changed,
            timeout=timed_out,
            **stats,
        )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("agent", choices=["codex", "claude"])
    parser.add_argument("output", type=Path)
    parser.add_argument("--case", choices=["concurrent", "wide"], default="concurrent")
    parser.add_argument("--laps", type=int, default=5)
    parser.add_argument(
        "--arms",
        nargs="+",
        choices=["on", "off", "baseline", "lsp", "release"],
        default=["off", "on", "baseline"],
    )
    args = parser.parse_args()
    if args.agent == "codex" and "lsp" in args.arms:
        parser.error("built-in LSP arm only available for Claude")
    done = set()
    if args.output.exists():
        for line in args.output.read_text().splitlines():
            row = json.loads(line)
            if row.get("case", "concurrent") != args.case:
                parser.error("output contains another case")
            done.add((row["agent"], row["lap"], row["arm"]))
    with tempfile.TemporaryDirectory() as tmp:
        if "release" in args.arms:
            build_release(Path(tmp))
        if set(args.arms) & {"on", "off"}:
            build(Path(tmp))
        for lap in range(1, args.laps + 1):
            for arm in args.arms if lap % 2 else reversed(args.arms):
                if (args.agent, lap, arm) in done:
                    continue
                result = trial(args.agent, arm, Path(tmp), args.case)
                result["lap"] = lap
                print(json.dumps(result), flush=True)
                if result["invalid"]:
                    raise SystemExit("missing usage or agent error; run excluded")
                with args.output.open("a") as f:
                    print(json.dumps(result), file=f)


if __name__ == "__main__":
    main()
