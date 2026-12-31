# codeveloce-mcp

[![CI](https://github.com/tamutamu/codeveloce-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/tamutamu/codeveloce-mcp/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/codeveloce-mcp)](https://www.npmjs.com/package/codeveloce-mcp)
[![Latest release](https://img.shields.io/github/v/release/tamutamu/codeveloce-mcp)](https://github.com/tamutamu/codeveloce-mcp/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Give your coding agent the “Find All References” and “Rename” buttons in your IDE. Then check what it changed.**

`grep` finds text. codeveloce asks the language server your editor uses, so Claude Code and Codex get the real callers, follow aliases and leave unrelated names alone. After an edit it checks the files that import what changed.

- **Lookups in 124 seconds instead of 288**, renames in 238 instead of 612, at about the same cost. Claude Code with and without codeveloce, 16 sessions each, all correct in both cases. [Details, and a comparison with Serena](#measured-effect).
- **A report you can read** when the agent is done: what it did, why, and what it missed.

![A change report: the AI says the rename is done, codeveloce lists a file that still uses the old name](docs/change-report.png)

A small demo project. The agent wrote the first box. codeveloce checked the second one, and found a caller the agent forgot. Ask for it with “make a change report I can open in the browser”.

## Try it in your next session

Choose your client and run one command.

**Claude Code**

```sh
npx -y codeveloce-mcp@latest setup claude --apply --auto-install-lsp
```

**Codex**

```sh
npx -y codeveloce-mcp@latest setup codex --apply --auto-install-lsp
```

Open a new session in a trusted project, select a function and try this prompt.

> Find every caller of this function, including aliased imports. Show me the tests that use it and the lines I'd need to change. Leave the files untouched.

Works with TypeScript, JavaScript, Go, Python, HTML and CSS. Available operations depend on the language server. Setup registers the MCP server and adds [client guidance](#install). Language servers install on demand.

### The build passes. One caller still uses the old API.

A teammate adds a caller while your agent is editing. Both APIs still compile. When the agent checks its work, codeveloce rechecks recent answers and points to the new caller.

![An agent spots a new billing caller while the compiler reports zero errors](docs/context-demo.gif)

[How we tested this scenario](docs/benchmarks/context-freshness.md) · [Go migration and review guide](docs/usage.md#reviewing-and-migrating-go-code)


## What it does

| Question | Tool |
| --- | --- |
| Move Go uses to an existing function and keep both declarations | `rename_symbol(uses_only=true, apply=true)` |
| What did the agent change, why, and what did it miss? A page for you to read | [`visualize_changes`](docs/usage.md#turn-comparisons) |
| Which uses and tests did my edits miss? | `review_changes` |
| Who calls this? | `get_incoming_calls` |
| Every use, tests and aliased imports included | `find_references` |
| Every implementer of an interface | `find_implementations` |
| Which declaration does this call run? | `get_definition`, `follow_definition` (through wrappers and re-exports to the body) |
| Members and signature of a type | `describe_symbol` |
| Did this edit change an earlier answer? | [`check_errors` rechecks recent MCP queries](docs/usage.md#detecting-stale-answers-after-edits), even when the code compiles |
| Does my edit still compile? | `check_errors`: the changed files and every file that imports them (through re-exports too), all errors at once, in seconds; errors that were there before the edit are counted, not listed |
| Rename everywhere, not the same-named ones | `rename_symbol` (also comments, test titles and Go files behind build tags) |
| Add the missing imports | `resolve_imports` |
| Outline, declarations by name, quick fixes | `file_outline`, `search_symbols`, `refactor` |

Lists are sorted and say what they do not cover (`Incomplete:`, `Not covered:`), so the agent does not have to search again to be sure. Sessions on one repository share a warm daemon (`--shared`), so a new session's first answer takes 0.2 s instead of the 13 s tsserver needs to load Hono.

## Interactive code graphs

Ask your MCP-enabled agent to visualize the structure and flow of existing code. In Calls, expand individual calls from the source line or choose **All calls** to explore the captured graph. The standalone HTML graph supports node selection, linked source files with exact line highlighting, search, zoom, and animated traversal of directed relationships.

```text
visualize_code(view="overview", path="src/a.go", symbol_path="Parse", output="overview.html")
visualize_code(view="architecture", path=".", output="architecture.html")
visualize_code(view="call_graph", path="src/a.go", symbol_path="Parse", output="calls.html", depth=2)
visualize_code(view="data_flow", path="src/a.go", symbol_path="Parse", output="flow.html")
visualize_code(view="impact", path="src/a.go", symbol_path="Parse", output="impact.html")
```

Architecture and SSA value-flow analysis currently support Go. The call graph and direct impact graph use live language-server results. Animation follows static graph edges. See the [usage guide](docs/usage.md#html-reports).

## Measured effect

Claude Code (`claude-sonnet-5-6`) on ordinary requests that name no tool, in [Hono](https://github.com/honojs/hono) (TypeScript) and [Hugo](https://github.com/gohugoio/hugo) (Go). Every condition got every task right, so the difference is time.

| Tasks | Claude Code alone | + codeveloce | + [Serena](https://github.com/oraios/serena) | + Serena, with its recommended prompt |
| --- | ---: | ---: | ---: | ---: |
| Callers, uses, implementers (12 sessions each) | 288 s, $1.02 | **124 s**, $0.95 | 212 s, $1.07 | 347 s, $1.18 |
| Renames (4 sessions each) | 612 s, $0.40 | **238 s**, $0.36 | 445 s, $0.38 | 455 s, $0.47 |
| Sessions in which the agent used the tools (all 12 tasks) | | 22 of 24 | 1 of 24 | 6 of 24 |

Read this with care: we wrote codeveloce and the tasks, and there are only 2 sessions per task. The agent rarely called Serena's tools, so this measures whether a tool gets used, not how good Serena's answers are. [Full report with every session](docs/benchmarks/serena-2027-01-01.md).

**Where it does not help:** fixing a bug from its symptom, a question one `grep` settles, and small edits took about as long either way. If you need a language outside the list above, symbol-level editing or project memories, use Serena.

Migrating one function across 18 Go files, a synthetic task with 5 runs each, took Claude Code **24 seconds and 10 tool calls instead of 59 seconds and 48**, at $0.20 instead of $0.40. Codex was faster too, but used more tokens. [Report](docs/benchmarks/wide-migration.md).

[Earlier runs](docs/benchmarks/claude-hono-2026-12-04.md) also covered FastAPI and Claude Code's built-in LSP tool. Their clone folders had “codeveloce” in the path, which the agent could see, so we no longer quote them here. To rerun: [docs/benchmarks/README.md](docs/benchmarks/README.md).

`check_errors` alone, Hugo after renaming `Partition.GetOrCreate` with only the declaration changed (26 broken calls in 12 files):

| Check | Time | Errors reported |
| --- | ---: | ---: |
| `go build ./...` | 1.6 s | 5 (stops at the first broken package) |
| `go vet ./...` | 27 s warm cache, 210–330 s in the agent sessions | all |
| `check_errors` (warm gopls) | 5–9 s | 26 |

## Install

- **npm:** `npx -y codeveloce-mcp setup claude --apply --auto-install-lsp` copies the binary to `~/.local/share/codeveloce-mcp/bin` and registers it; rerun with `@latest` to upgrade.
- **Go:** `go install github.com/tamutamu/codeveloce-mcp/cmd/codeveloce-mcp@latest`, then `codeveloce-mcp setup claude --apply --auto-install-lsp`.
- **Binaries:** [GitHub releases](https://github.com/tamutamu/codeveloce-mcp/releases) for Linux, macOS and Windows (amd64, arm64).
- **Plugins:** `claude plugin install codeveloce-mcp@codeveloce-mcp` or `codex plugin add codeveloce-mcp@codeveloce-mcp` after adding the `tamutamu/codeveloce-mcp` marketplace.

`setup` registers the server through the client's CLI and adds a short usage block to `~/.claude/CLAUDE.md` or `~/.codex/AGENTS.md`. `--auto-install-lsp` installs pinned language servers into a private cache on first use; without it, servers on `PATH` are used. Projects are detected automatically, monorepos included.

To undo user setup, run `codex mcp remove codeveloce` or `claude mcp remove --scope user codeveloce`. Remove the codeveloce guidance block from `~/.codex/AGENTS.md` or `~/.claude/CLAUDE.md` if installed. Setup accepts `--no-guidance`.

Configuration, the shared daemon, the command line and client setup: [docs/usage.md](docs/usage.md). Security model: [SECURITY.md](SECURITY.md). Changes: [CHANGELOG.md](CHANGELOG.md). Contributing: [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT
