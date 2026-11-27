# simple-lsp-mcp

[![CI](https://github.com/tamutamu/simple-lsp-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/tamutamu/simple-lsp-mcp/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/tamutamu/simple-lsp-mcp.svg)](https://pkg.go.dev/github.com/tamutamu/simple-lsp-mcp)
[![Latest release](https://img.shields.io/github/v/release/tamutamu/simple-lsp-mcp)](https://github.com/tamutamu/simple-lsp-mcp/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**A lightweight bridge between coding agents and real language servers.**

`simple-lsp-mcp` exposes **six LSP tools** to Claude Code, Codex, and other MCP clients. It supplies declaration search, definitions, references, incoming calls, implementations, and LSP-computed renames. **The agent** decides what to inspect and whether a change is safe; the MCP does not synthesize an impact graph, rerun its own Git analysis, or dictate a development workflow.

```text
find a declaration → search_symbols
follow a link      → get_definition / find_references / find_implementations
who calls it       → get_incoming_calls
make a change      → rename_symbol
```

### Why this exists

Text search finds spelling matches; LSP resolves **which declaration a usage refers to**, its exact callers, and its implementations, and skips same-named symbols elsewhere. The relation tools return each matching source line (`path:line: preview`), so the agent usually does not need to reopen files to see the use site. `search_symbols(include_source=true)` returns the declaration body when exactly one declaration matches.

### When coding agents should use it

Use it for true callers, every use of a declaration (including tests and aliased imports), implementations, and cross-file renames. Use `rg` for literal text, and tests to verify behavior. The project instructions do **not** require arbitrary LSP calls before every edit. A tool call that cannot change the next decision is unnecessary.

For example, before changing a function's signature, `get_incoming_calls(path, symbol_path)` lists the call sites, and `find_references(path, symbol_path)` adds tests and non-call uses such as function values. To rename a declaration and not the same-named methods elsewhere, call `rename_symbol(symbol_path, new_name, path, apply=true)`. This is not a claim that every task becomes faster.

See [General-development workflows](docs/general-development.md) for command examples. The installer registers **readable** mode (`--result-format readable`) for both Codex and Claude Code, while structured JSON modes remain available explicitly.

### Codex comparison on Hono, current ten-tool build (27 November 2026)

Codex CLI 0.171.0 (`gpt-6-luna`, effort `max`) ran eight ordinary Japanese requests on [Hono](https://github.com/honojs/hono) `75ff8e3`, with and without simple-lsp. Prompts name no tools. Each task ran 3 laps per arm, each session on a fresh Codex process with no warmup turn, and every run was correct (48/48). List answers are graded by the TypeScript compiler, not by the MCP. Numbers are medians.

| Task | Time | Input tokens | MCP calls per lap |
| --- | ---: | ---: | --- |
| Rename a function that has a same-named decoy | 72s → 53s (−26%) | 145k → 113k (−22%) | 2,2,2 |
| List callers | 48s → 35s (−26%) | 93k → 79k (−16%) | 1,1,1 |
| List every implementer of an interface (18 classes) | 66s → 60s (−10%) | 184k → 153k (−17%) | 1,0,1 |
| List every use, including aliased imports | 33s → 30s (−7%) | 68k → 54k (−21%) | 1,1,0 |
| Find which declaration a re-exported call runs | 26s → 24s (−5%) | 74k → 56k (−24%) | 0,1,1 |
| Add a method to an interface and every implementer | 184s → 170s (−8%) | 483k → 415k (−14%) | 0,0,0 |
| Change a return contract and update aliased callers | 58s → 63s (+9%) | 163k → 204k (+25%) | 0,0,0 |
| Fix a bug from a symptom only | 38s → 37s (−3%) | 161k → 124k (−23%) | 0,0,0 |

Rename and callers are clear wins; references, implementers and definition cost fewer tokens. The definition row is the rerun after the `get_definition` fix described in the report (the first run lost: +24% time, +65% tokens). The last three rows never called the MCP, so their differences are run-to-run noise. Details, failures and an instruction-text regression found during the run are in [the report](docs/benchmarks/hono-official-2026-11-27.md). The previous six-tool run is in [the 22 November report](docs/benchmarks/hono-plain-2026-11-22.md).

### Codex comparison on Hugo (13 November 2026)

Codex `gpt-6-luna` at effort `max` solved the same tasks on [Hugo v0.152.2](https://github.com/gohugoio/hugo/commit/6abdacad3f3fe944ea42177844469139e81feda6) (`6abdaca`) with and without simple-lsp. Each task was run 5 times. The only difference was the MCP server: an earlier five-tool build, not the current six-tool catalog. Numbers are medians. A negative percent means the MCP run used less.

When the prompt already names the function and the test, results are mixed. MCP is not faster or cheaper on every task.

| Task | Pass without / with | Time | Input tokens |
| --- | ---: | ---: | ---: |
| Fix word count | 5/5 / 5/5 | 77.6s → 66.5s (−14%) | 142,930 → 161,163 (+13%) |
| Fix path sanitizing | 5/5 / 5/5 | 82.9s → 89.1s (+8%) | 252,938 → 247,073 (−2%) |
| Fix exact byte boundaries | 5/5 / 5/5 | 71.2s → 61.4s (−14%) | 170,777 → 160,550 (−6%) |
| Add DistinctCount | 5/5 / 5/5 | 66.7s → 86.2s (+29%) | 184,879 → 238,326 (+29%) |
| Rename UniqueStrings | 5/5 / 5/5 | 78.0s → 69.9s (−10%) | 175,294 → 180,985 (+3%) |
| List AbsURL callers | 4/5 / 5/5 | 47.6s → 39.1s (−18%) | 139,629 → 123,585 (−11%) |

When the work is finding the right declaration among similar names, one result is clear and the others are not. Listing real callers of `paths.Sanitize` (and not methods that only share that name) was correct in 5/5 MCP runs and 0/5 runs without it. Renaming that function, and not the unrelated `Sanitize` methods, was faster and used fewer input tokens. The other search tasks called MCP many times and took longer.

| Task | Pass without / with | Time | Input tokens |
| --- | ---: | ---: | ---: |
| Find a wrong word count | 5/5 / 5/5 | 36.7s → 60.1s (+64%) | 158,416 → 278,044 (+76%) |
| Find gigabyte-sized small values | 5/5 / 5/5 | 36.0s → 86.9s (+142%) | 114,206 → 194,793 (+71%) |
| Rename paths.Sanitize only | 5/5 / 5/5 | 112.7s → 97.3s (−14%) | 299,705 → 210,127 (−30%) |
| Add FileWatcher.Name | 5/5 / 5/5 | 37.7s → 97.3s (+158%) | 138,765 → 279,334 (+101%) |
| List Sanitize function callers | 0/5 / 5/5 | 19.0s → 38.7s (+104%) | 63,410 → 86,020 (+36%) |
| Add a parameter to FirstUpper | 5/5 / 5/5 | 176.0s → 267.8s (+52%) | 362,634 → 398,331 (+10%) |

The byte-size task was regraded after the run. The first hidden test also required exact powers of two to round up, which the prompt did not ask for. Both arms had already fixed the reported gigabyte bug, and all 10 trials pass the corrected test. Time and token figures are from the original runs.

Reproduce with Codex 0.169, an authenticated `CODEX_HOME`, and the Hugo checkout above:

```bash
python3 docs/benchmarks/compare_mcp.py
```

Logs and `results.csv` are written under `~/.local/share/simple-lsp-ab/gpt-6-luna-max-v2/`.

### Source-budget measurement (November 2026, older response options)

This measured response options that agents can no longer select: the six-tool catalog always returns matching lines from the relation tools and does not expose `relation_view` or `source_limit`. The engine logic is still covered by tests.

In a real **gopls** fixture, a function has 13 callsites (12 in one caller, one in a different caller). `find_references(relation_view=source, source_limit=3)` returned all 14 semantic locations, including its declaration:

| Response | Distinct function bodies | Callsite positions | Includes second caller? |
| --- | ---: | ---: | --- |
| Previous source-budget logic | 2 | 14 | No |
| **Current source-budget logic** | **3** | **14** | **Yes** |

The improvement is *more useful unique code per call*, not a misleading lower byte count: the response is slightly larger because it actually contains the previously missing function. The automated real-gopls regression is `internal/tools/source_unique_budget_real_test.go`.

Historical agent A/B results below measured older architectures (the 26-tool v0.10.2 and the 18-tool build that followed); do **not** assume they measure the current six-tool catalog or its response behavior.

### Evidence: measured on real coding tasks

We compared **Claude Code with and without the previous 26-tool simple-lsp-mcp v0.10.2** on the official [FastAPI full-stack template](https://github.com/fastapi/full-stack-fastapi-template) (pinned commit `b1125d8`): **six tasks × three runs × two conditions = 36 independent coding sessions**. Both conditions used the same model, prompts, project instructions and file tools. **Claude's own LSP was disabled**; the only intended difference was whether simple-lsp-mcp was connected.

| Task | Verified solutions without / with MCP | Average time without / with MCP | Average estimated API cost without / with MCP |
| --- | --- | ---: | ---: |
| Item search feature | 3/3 / 3/3 | 23.37s / 23.03s | $0.0802 / $0.0992 |
| Pagination bug fix | 3/3 / 3/3 | 14.23s / 22.23s | $0.0495 / $0.0921 |
| Item authorization refactor | 3/3 / 3/3 | 15.93s / 19.57s | $0.0559 / $0.0790 |
| Owner-scoped item summary feature | 3/3 / 3/3 | 25.10s / 34.10s | $0.0755 / $0.1252 |
| Cross-file user lookup rename | 3/3 / 3/3 | 17.03s / 19.53s | $0.0396 / $0.0919 |
| Cross-file password helper rename | 3/3 / 3/3 | 11.73s / 17.90s | $0.0351 / $0.0793 |
| **All tasks, equal task weight** | **18/18 / 18/18** | **17.90s / 22.73s** | **$0.0560 / $0.0945** |

**What the evidence says:** in this compact real project, MCP made **no measurable difference in acceptance-test success** and increased average time (27%) and reported cost (69%). All 18 MCP-enabled sessions actually used the tools (47 MCP calls total); neither condition used Claude's LSP. This is **not** evidence of a universal coding productivity boost, and we won't advertise one. The exact task prompts, independent HTTP/AST graders, PostgreSQL cross-check, methodology and **all 36 raw outcome rows** are published in the [FastAPI A/B report](docs/benchmarks/fastapi-template-2026-10-24.md).

**What we changed afterward:** the benchmark tested the old composite-tool architecture, **not** the 18-tool version that followed it or the current six-tool catalog. We removed the composite analysis/guard tools and eliminated the mandatory tool workflow. The previous [three-pair Go rename pilot](docs/evidence.md#coding-agent-outcome-ab-pilot-2026-10-24) did show savings on that one task; the FastAPI results show why one workload cannot justify blanket productivity claims. The lean bridge still requires its own A/B study. A [36-run reproducible evaluation harness](docs/benchmarks/run_fastapi_agent_ab.py) is available. The first 2026-10-25 authenticated run revealed that optional MCP was never invoked; the controlled rerun explicitly mandates relevant LSP calls whenever MCP is connected. Interpret the two configurations separately.

**2026-10-25: real Codex A/B on the lean 18-tool build.** Six pinned FastAPI tasks × three runs × two conditions (**36 accepted solutions / 36 attempts**) with Codex CLI 0.147.0, gpt-5.6-sol, and a shared conditional mandatory-MCP `AGENTS.md`: adding Simple LSP did **not** improve focused grader acceptance (**18/18 in both arms**). Mean duration was **66.08 s without MCP vs 70.01 s with MCP (+5.95%)**; average reported input tokens were **307,843 vs 477,106 (+55.0%)**. The agent made 48 MCP calls, of which **11 `rename_symbol` calls were cancelled by Codex** (including read-only previews), and one run did not connect to MCP. This is not evidence of a general benefit or a significant slowdown beyond these tasks. The [complete measured report](docs/benchmarks/fastapi-codex-lean-2026-10-25.md), [36-row data](docs/benchmarks/fastapi-codex-lean-2026-10-25.csv) and [reproducible runner](docs/benchmarks/run_fastapi_codex_ab.py) are published; the rename approval issue is the first remediation priority.

**MCP payload audit (18-tool build; `get_document_symbols` has since been removed):** In the real Codex traces, `get_document_symbols` accounted for **87% of successful MCP response bytes**. That build then switched to a compact outline by default, keeping `detail="full"` for the complete tree. On representative FastAPI files, direct Pyright/TypeScript payloads decreased by **84–94%** with semantic symbol handles still usable. This is **not** an agent-task speedup claim; details and limits are in the [payload audit](docs/benchmarks/fastapi-codex-mcp-payload-audit-2026-10-25.md).

**Lean bridge follow-up (18-tool build, direct LSP only):** A [three-pair test on the same FastAPI checkout](docs/benchmarks/fastapi-template-lean-direct-2026-10-24.md) confirmed that the 18-tool catalog is 29.6% smaller and that position-based Python reference searches now return **13** actual references at first request rather than **1** (a previously hidden incomplete result). This improvement needs about 163 ms for that initial reference request versus about 5 ms before the fix; the entire direct-tool sequence was about 6.6% slower. **It is a direct-tool test, not an agent A/B result.** The independent Codex coding-agent A/B result is reported immediately above.

### Design boundaries

- **Five read-only tools, one write.** Only `rename_symbol(apply=true)` writes, and it applies the validated LSP edit; `apply=false` returns a preview.
- **No hidden index or embeddings.** Results come live from configured local language servers.
- **Bounded project warm-up, partial results marked.** For project-wide relations, files that mention the target are opened in tsserver/Pyright/gopls under limits (40000 files, 512 MiB, 512 matching files). The opened set is cached per query and invalidated when any source file changes. If a limit is hit, read tools return what they found with an `Incomplete: …` line; `rename_symbol` fails instead. Semantic answers still come from the LSP.
- **No external indexing service.** Workspace code stays local to the MCP/LSP processes.
- **Bounded results.** Searches enforce result budgets and surface incomplete operations.
- **Cross-language API.** The same operations work across supported LSP profiles; the language is inferred from `path`, and `search_symbols` searches every configured project language.
- **Direct LSP operations.** The agent—not the MCP—decides whether and how to combine the results.
- **Background prewarm.** With `--prewarm` (default on), startup launches, in the background, one installed language server per language (TypeScript, Go, Python): the one owning the most source files, plus the tsconfig project for TypeScript. It never blocks the MCP handshake and never downloads; servers that would need `--auto-install-lsp` provisioning are skipped and still start on first use. Other servers start when a request needs them. Disable with `--prewarm=false`.

See [SECURITY.md](SECURITY.md) for the write/confinement model and [docs/evidence.md](docs/evidence.md) for what is proven by real-language-server tests.

## Supported languages

| Language | LSP configuration profile | Typical extensions |
| --- | --- | --- |
| `python` | `python` | `.py` |
| `typescript`, `typescriptreact` | `typescript-javascript` | `.ts`, `.tsx` |
| `javascript`, `javascriptreact` | `typescript-javascript` | `.js`, `.jsx` |
| `go` | `go` | `.go` |
| `html` | `html` | `.html` |
| `css` | `css` | `.css` |

The language name and the LSP configuration profile are different. For example, TypeScript maps to the shared `typescript-javascript` profile. Tools take no `language` argument: target-based tools infer it from the extension of `path`, and `search_symbols` searches every configured project language (Go, Python, TypeScript), including monorepo subprojects.

## Setup from inside the coding agent

Once the **simple-lsp-mcp plugin** is installed, run the bundled setup skill directly in the agent. It checks the host, installs an official checksummed binary if needed, inspects existing MCP registrations before changing anything, auto-detects the workspace, and probes real language servers. No manual setup commands or per-language Claude Code plugins are required.

- **Claude Code:** `/simple-lsp-mcp-setup` (full name `/simple-lsp-mcp:simple-lsp-mcp-setup`).
- **Codex:** `$simple-lsp-mcp-setup` (Codex's skill invocation syntax, not a custom `/` command).

**The skill must be installed before it can be invoked.** The plugin includes it via `skills/simple-lsp-mcp-setup/SKILL.md`; installing only the standalone MCP binary does not add an agent slash command. The skill's release installer uses official SHA-256-verified GitHub assets and never needs administrator rights. If you are developing from an unpublished local checkout, the skill can build the local binary with Go instead. Client registration or plugin startup may require restarting the agent session; the skill will report that status rather than falsely claiming connection.

The packaged `.mcp.json` already enables managed LSP provisioning for plugin users. Every detected language server is installed under the private versioned cache and launched by an absolute path, without requiring an LSP executable on PATH. Third-party packages are fetched only when that language is first used. See [Security](SECURITY.md) for this behavior. CLI-only users can still choose the explicit `--auto-install-lsp` flag shown below.

## Automatic LSP setup (no per-language plugins)

**Register `simple-lsp-mcp` once with Claude Code or Codex.** You do not need
separate LSP plugins for each language. Without any `.simple-lsp.yaml`, the MCP
automatically discovers Go, Python, TypeScript/JavaScript, HTML and CSS projects
(including monorepos). With `--prewarm` (default) it starts one installed
server per language in the background at startup; others start when an MCP
tool needs them. In the default no-download mode, the MCP uses LSPs installed on PATH;
managed mode instead uses its **own isolated versioned cache**. Detection does not modify workspace files or
install any packages.

For a **single opt-in that also downloads missing language servers**, run:

```sh
simple-lsp-mcp setup claude --apply --auto-install-lsp
# or
simple-lsp-mcp setup codex --apply --auto-install-lsp
```

Managed mode uses **pinned packages** and installs them exactly once into the
user cache (`~/.cache/simple-lsp-mcp/servers/` on Linux, or the platform's user
cache directory). The package installer uses `npm install` (Pyright,
TypeScript Language Server, HTML/CSS) or `go install` (gopls), but the actual
language server is subsequently started **directly by absolute path**, never
by searching PATH or invoking `npx` / `go run` again. No LSP global install and
no PATH modifications are necessary. Versions are isolated and shared across
workspaces. Override the cache location with the absolute-path environment
variable `SIMPLE_LSP_CACHE_DIR`.

The host needs Node.js and npm to install Node-based servers (and Node.js to
run them), or Go for the first gopls installation. The MCP does not install
those runtimes. Go must remain available for Go workspace analysis. First use may access the network; subsequent launches use the
managed cache, even when offline. No package installation occurs on startup or
when running `doctor` without `--probe`. Without `--auto-install-lsp`, missing
LSP executables are reported rather than downloaded.

An existing `.simple-lsp.yaml` (or `.simple-lsp.yml`) always wins over discovery
and the managed defaults. For custom language servers, project-specific settings
or unusual layouts, create `.simple-lsp.yaml` yourself; CLI `setup` and `doctor` handle client registration and diagnostics. **Ordinary projects need
no YAML and no restart after detection.**

### Inspect without installing

```sh
simple-lsp-mcp doctor --workspace .
simple-lsp-mcp doctor --workspace . --auto-install-lsp
# --probe is optional: it really starts the LSP (and may download in managed mode).
simple-lsp-mcp doctor --workspace . --auto-install-lsp --probe frontend/src/main.ts
```

### Configuration Format

`.simple-lsp.yaml` maps workspace relative paths (e.g. `.` for root, `apps/frontend`, `apps/backend`) to language server profiles and custom options:

```yaml
.:
  python:
    command: pyright-langserver
    args: ["--stdio"]
  go:
    command: gopls
    args: []

apps/frontend:
  typescript-javascript:
    command: typescript-language-server
    args: ["--stdio"]
    settings:
      tsserver:
        maxTsServerMemory: 4096

apps/backend:
  python:
    command: pyright-langserver
    args: ["--stdio"]
    env:
      PYTHONPATH: "apps/backend"
```

Each server entry supports:
- `command`: Command executable name or path
- `args`: Command-line arguments
- `pattern`: Optional file match pattern to route requests
- `env`: Map of custom environment variables
- `settings`: Custom settings map passed via `workspace/didChangeConfiguration`
- `initialization_options`: Custom options passed during LSP initialization

## Requirements

- Go 1.26 or later when building from this repository
- An installed LSP server for each language, or Node.js/npm and/or Go with `--auto-install-lsp`
- An MCP client such as Codex or Claude Code

No separate Claude Code LSP plugin is needed. The plugin-managed LSP mode installs and launches pinned language servers entirely from a private cache; individual LSP executables need not be on PATH. A managed server that is not yet installed is installed and started on the first request for its language; prewarm does not install it.

| Language | LSP server | Example installation |
| --- | --- | --- |
| Python | `pyright-langserver` | `npm install -g pyright` |
| TypeScript / JavaScript | `typescript-language-server` | `npm install -g typescript@6 typescript-language-server` |
| Go | `gopls` | `go install golang.org/x/tools/gopls@latest` |
| HTML / CSS | `vscode-html-language-server`, `vscode-css-language-server` | `npm install -g vscode-langservers-extracted` |

To avoid global installation, configure a launcher such as `npx` as shown for HTML and CSS above. `command` and `args` are passed directly to the process launcher, not through a shell: `~`, environment-variable expansion, pipes, and shell argument splitting are unavailable.

## Installation

Prebuilt binaries for Linux, macOS, and Windows (amd64 and arm64) are attached
to every [release](https://github.com/tamutamu/simple-lsp-mcp/releases).
Download the archive for your platform, extract it, and place `simple-lsp-mcp`
on your `PATH`.

With Go 1.26 or later installed:

```sh
go install github.com/tamutamu/simple-lsp-mcp/cmd/simple-lsp-mcp@latest
```

To build from a checkout of this repository:

```sh
go build -o simple-lsp-mcp ./cmd/simple-lsp-mcp
```

Place the resulting executable on the MCP client's `PATH`, or specify its absolute path as the configured `command`.

**Verify the binary your client will launch:** run `command -v simple-lsp-mcp` (Windows: `where.exe simple-lsp-mcp`), then `simple-lsp-mcp --version`. If a version is older than the release you installed, update `PATH` or register the new binary by absolute path with `simple-lsp-mcp setup claude|codex --apply` (remove any existing registration first; setup refuses to overwrite it). Restart the client after replacing a running binary. A fresh Git checkout does not upgrade a previously installed executable automatically.

## One-command setup and diagnostics

Install the binary and use the clients' own MCP registration commands without manually editing JSON or TOML:

```sh
simple-lsp-mcp doctor --workspace .
simple-lsp-mcp doctor --workspace . --probe internal/tools/engine.go
simple-lsp-mcp setup claude           # preview only
simple-lsp-mcp setup claude --apply    # explicitly register; no downloads
simple-lsp-mcp setup codex --apply
simple-lsp-mcp setup claude --apply --auto-install-lsp  # permit first-use downloads
simple-lsp-mcp setup codex --apply --auto-install-lsp
```

`doctor` reports auto-discovered or explicitly configured LSPs, the running binary/version, and missing executables. It never writes configuration and only attempts a first-use package download if **both** `--auto-install-lsp` and `--probe` are supplied. `setup` defaults to preview, does not download software, and refuses to overwrite existing registrations. `--apply` registers the MCP using the selected client's CLI. To change an existing MCP registration to managed mode, remove it using that client's CLI before registering again.

`--apply` also adds a short usage block, between `<!-- simple-lsp:begin -->` and `<!-- simple-lsp:end -->` markers, to the client's global instruction file: `~/.codex/AGENTS.md` (or `$CODEX_HOME/AGENTS.md`) for Codex and `~/.claude/CLAUDE.md` for Claude Code. It maps each kind of question to its tool. Codex shows the model only the first ~247 characters of the MCP's own instructions, and in the A/B below the agent skipped the MCP in most sessions without this block. Rerunning setup replaces the block in place; `--no-guidance` skips it, and `simple-lsp-mcp guidance` prints it for a manual install.

## Codex configuration

### Codex plugin package

The repository is directly installable as a Codex local plugin marketplace. Install the `simple-lsp-mcp` binary on `PATH`, then:

```sh
codex plugin marketplace add tamutamu/simple-lsp-mcp
codex plugin add simple-lsp-mcp@simple-lsp-mcp
```

The package uses `.codex-plugin/plugin.json` plus the root `.mcp.json`; the existing `.claude-plugin/marketplace.json` is also recognized by current Codex plugin tooling as a compatible repository marketplace. Start a new Codex session after installing or updating the plugin so the MCP tool list and server instructions are reloaded.

For direct MCP registration instead of the plugin package, add the following to `~/.codex/config.toml`. `command` may be a name on `PATH` or an absolute path to the built executable. `--workspace` is optional and defaults to the process current working directory.

```toml
[mcp_servers.simple-lsp]
command = "simple-lsp-mcp"
```

In Codex, call the particular LSP tool that answers your question: `search_symbols` to find the file declaring a name, `get_definition` for the declaration a call runs, `find_references` for every use, `get_incoming_calls` for callers, and `rename_symbol` for an LSP-calculated rename. The MCP infers the language from the file path. `setup codex` also adds `--result-format readable`; add `args = ["--result-format", "readable"]` to get the same output with a manual registration.

## Claude Code configuration

With the binary on your `PATH`, add it as a project or user MCP server:

```sh
claude mcp add simple-lsp -- simple-lsp-mcp
```

Or add this configuration directly:

```json
{
  "mcpServers": {
    "simple-lsp": {
      "command": "simple-lsp-mcp"
    }
  }
}
```

`simple-lsp-mcp setup claude --apply` registers the same command with `--result-format readable`.

This repository is also a Claude Code plugin (`.claude-plugin/plugin.json`), so
it can be installed from a marketplace pointing at this repository instead of
hand-editing MCP config:

```sh
claude plugin marketplace add tamutamu/simple-lsp-mcp
claude plugin install simple-lsp-mcp@simple-lsp-mcp
```

The plugin includes the `/simple-lsp-mcp-setup` skill. Run it from Claude Code to install the binary and verify LSPs from inside the agent. Codex includes the same skill as `$simple-lsp-mcp-setup`. If you install the binary separately, it still needs to be resolvable by the MCP client or registered by absolute path; a session restart may be necessary.

**Design reference:** [39 coding-agent actions mapped to required information and appropriate providers](docs/agent-coding-information-needs.md). The [action-first MCP tool and small Codex A/B report (older architecture)](docs/benchmarks/fastapi-codex-action-first-2026-10-25.md) includes direct wire-size checks and an independently graded two-task sample (4/4 passes); this preliminary sample is **not** evidence of universal productivity improvement. This is the source of truth for selecting LSP-derived information; file reading, Git, tests and judgment remain outside the MCP.

## MCP tools

The server exposes ten tools. Positions are **one-based** and paths workspace-relative; absolute paths inside the workspace are accepted and normalized. `symbol_path` is a symbol name inside the file given by `path` (Go methods as `Type.Method`), never a file name. Tool calls are not mandatory.

| Tool | Required inputs | Optional | What it returns |
| --- | --- | --- | --- |
| `search_symbols` | `query` | `include_source`, `limit` | Declarations with that exact name across every configured project language (Go, Python, TypeScript), including monorepo subprojects. Readable lines are `path:line — symbol_path (kind)`. `include_source=true` adds the body only when exactly one declaration matches. |
| `get_definition` | `path`, `name` | `line`, `column` | The declaration a call runs. If `line` is missing or wrong, the declaration line of `name` in that file is used (comment lines are ignored). `column` is needed only if `name` repeats on the line. |
| `find_references` | `path`, `symbol_path` | — | One sorted `path:line: preview` list: numeric line order, one entry per line, tests and aliased imports included, same-named symbols omitted. |
| `get_incoming_calls` | `path`, `symbol_path` | — | Functions and methods that call the declaration. Each heading is the call site, `path:line:col — Caller (kind)`, with `+N more calls in this caller` when there are several. A nested TypeScript/Python helper is reported as its enclosing method, `via nested <name>`. |
| `find_implementations` | `path`, `symbol_path` | — | Classes implementing the interface, including aliases and extended interfaces (Go: embedding). |
| `rename_symbol` | `symbol_path`, `new_name` | `path`, `apply` | Renames one declaration everywhere, including tests; same-named declarations stay. The tool description tells agents to call it with `apply=true` directly; `apply=false` returns a preview. |
| `describe_symbol` | `path`, `name` | `line` | Hover signature, type and docs for a name (library types included), plus the members of its type (fields and methods with their lines). |
| `file_outline` | `path` | — | The declarations of one file as a tree with line ranges; locals are skipped. |
| `check_errors` | — | `paths` | Errors and warnings from the language server for `paths`, or for the files `git` reports as changed (up to 50). Each file is re-sent to the server and only diagnostics computed for its current content are returned. |
| `refactor` | `path` | `line`, `name`, `end_line`, `action` | Without `action`: the language server's code actions for a line or range (no `line`: file-level source actions such as organize imports and add missing imports). With `action` (number or title): applies that one, including actions that run as server commands. |

`rename_symbol` and `refactor` are annotated destructive; the other eight are read-only. The relation tools always return the matching source line for each location; there is no option to request enclosing bodies. `rg` remains the right tool for literal text search.

### Readable output (`--result-format readable`)

`setup` and the packaged `.mcp.json` register readable mode. In it:

- An empty result says what to check (for example `No declaration found…` or `No callers found…`) instead of presenting the empty list as a final answer.
- If a warm-up limit was hit, the result carries an `Incomplete: …` line instead of failing.
- Errors are one or two lines, `Error (CODE): message` and `Next: <what to do>`, with language-server stack traces stripped.
- An applied rename returns changed files and edit counts rather than every edit.

`--result-format text` returns the JSON result as text; `both` (the CLI default) also includes structured content.

Ambiguous names return `AMBIGUOUS_SYMBOL` instead of guessing; pass `path` as the declaring file to choose one.

### LSP-backed editing

`simple-lsp-mcp` never guesses text replacements for semantic edits. `rename_symbol` asks the configured language server for a cross-file `WorkspaceEdit` and, with `apply=true`, writes it. `refactor` applies the `WorkspaceEdit` of the chosen code action; when the action is a server command, the edits the server sends back through `workspace/applyEdit` during that command are collected and written the same way.

Before any write, every edit is validated: paths must stay inside the running workspace, targets must be regular non-symlink files, ranges must be valid and non-overlapping, and LSP resource operations such as create/delete/rename-file are rejected. All target files are rechecked for staleness before the first write.

## Verification

Run `go test ./...` and `go test -race ./...` before contributing. CI also runs integration tests against actual Go, TypeScript, and Python language servers.

For a concrete mixed-language proof, see [`examples/react-fastapi-monorepo`](examples/react-fastapi-monorepo/). One `simple-lsp-mcp` engine opens a React/TypeScript + FastAPI/Python monorepo, routes files to separate real LSP servers, lists symbols from both languages in one workspace traversal, and allows separate reference and call-hierarchy lookups. The fixture also exercises per-LSP `env`, `settings`, and `initialization_options`. CI runs this example so the claim cannot silently drift away from the implementation.

See [`docs/evidence.md`](docs/evidence.md) for exactly what is proven today and what still needs agent-level benchmarking. These tests verify semantic navigation and LSP-computed edits; they do **not** yet prove that an AI agent completes tasks faster or more accurately. No such claim is made without real agent-task results.

## Server options

| Option | Default | Description |
| --- | --- | --- |
| `--workspace` | Current working directory | Workspace root to inspect (defaults to process current working directory) |
| `--log-level` | `info` | `debug`, `info`, `warn`, or `error` |
| `--result-format` | `both` | `both` (JSON text + structured content), `text` (JSON text only), or `readable` (agent-oriented text; registered by `setup` and `.mcp.json`) |
| `--prewarm` | `true` | Start one installed language server per language (and the TypeScript project) in the background at startup; never downloads. `--prewarm=false` disables it |
| `--auto-install-lsp` | `false` | Install and use isolated pinned LSP packages on first use (requires Node.js/npm or Go; no LSP PATH) |
| `--request-timeout` | `15s` (`180s` with managed LSP) | Timeout for each LSP request; explicitly supplied value takes priority |
| `--diagnostics-wait` | `2s` | Time to wait for push diagnostics |
| `--max-results` | `500` | Maximum result count per tool |
| `--version` | `false` | Print version information and exit |

## Contributing

Bug reports, new language profiles, and documentation fixes are all welcome.
See [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup and the
design constraints a change needs to respect. Please also read the
[Code of Conduct](CODE_OF_CONDUCT.md).

## Security

See [SECURITY.md](SECURITY.md) to report a vulnerability, and for the security
model this server is designed around.

## Changelog

See [CHANGELOG.md](CHANGELOG.md).

## License

[MIT](LICENSE)