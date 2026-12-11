# codeveloce-mcp

[![CI](https://github.com/tamutamu/codeveloce-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/tamutamu/codeveloce-mcp/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/codeveloce-mcp)](https://www.npmjs.com/package/codeveloce-mcp)
[![Latest release](https://img.shields.io/github/v/release/tamutamu/codeveloce-mcp)](https://github.com/tamutamu/codeveloce-mcp/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Compiler-grade answers for coding agents, from your own language servers, warm in milliseconds.**

An MCP server (one Go binary) for Claude Code, Codex and any MCP client. It answers what `grep` cannot (the real callers, implementers and uses of a symbol, the declaration a call runs, whether an edit still compiles) and writes renames and imports with the language server. TypeScript/JavaScript, Go, Python, HTML and CSS; no index, nothing leaves the machine.

```sh
npx -y codeveloce-mcp setup claude --apply --auto-install-lsp   # or: setup codex
```

## What it does

| Question | Tool |
| --- | --- |
| Who calls this? | `get_incoming_calls` |
| Every use, tests and aliased imports included | `find_references` |
| Every implementer of an interface | `find_implementations` |
| Which declaration does this call run? | `get_definition`, `follow_definition` (through wrappers and re-exports to the body) |
| Members and signature of a type | `describe_symbol` |
| Does my edit still compile? | `check_errors`: the changed files and every file that imports them (through re-exports too), all errors at once, in seconds; errors that were there before the edit are counted, not listed |
| Rename everywhere, not the same-named ones | `rename_symbol` (also comments, test titles and Go files behind build tags) |
| Add the missing imports | `resolve_imports` |
| Outline, declarations by name, quick fixes | `file_outline`, `search_symbols`, `refactor` |

Every list is complete and sorted, or says `Incomplete:`; that wording stops agents from re-checking with `rg`. Sessions on one repository share a warm daemon (`--shared`), so a new session's first answer takes 0.2 s instead of the 13 s tsserver needs to load Hono. The same tools run from the shell: `codeveloce-mcp call find_references path=src/app.ts symbol_path=createApp`.

## Measured effect

Claude Code (`claude-sonnet-5-5`) on ordinary requests that name no tool, a fresh clone per session, arms alternated, graded against the compiler, tests and `go vet`. Three arms: Claude Code alone, Claude Code with its built-in `LSP` tool (the official `typescript-lsp` / `gopls-lsp` plugin's server config), and Claude Code with codeveloce-mcp (its shared daemon already running, as a second session in a repository finds it).

| Repository | Sessions per arm | Claude Code alone | + built-in LSP | + codeveloce-mcp |
| --- | ---: | ---: | ---: | ---: |
| [Hugo](https://github.com/gohugoio/hugo) (Go), 11 tasks | 22 | 1508 s, $2.04, 20/22 | 1441 s, $1.82, 21/22 | **1014 s (−33%), $1.37 (−33%), 22/22** |
| [Hono](https://github.com/honojs/hono) (TypeScript), 13 tasks | 26 | 539 s, $1.90, 24/26 | 622 s, $2.30, 22/26 | **476 s (−12%), $1.71 (−10%), 26/26** |
| [FastAPI](https://github.com/fastapi/fastapi) (Python), 5 tasks | 10 | 104 s, $0.54, 10/10 | 113 s, $0.56, 10/10 | 115 s, $0.56, 10/10 |

Hugo and Hono were measured with 0.14.0, FastAPI with 0.15.0. Time and cost are sums over all sessions; the last number is answers right on the first try. The agent called the built-in `LSP` tool in 5 of 58 sessions and codeveloce-mcp in 37 of 58. The FastAPI tasks turned out to be solvable with `grep` in 6–20 s, so they show no difference either way.

Largest gains per task (median, Claude Code alone → with codeveloce-mcp):

| Task | Time |
| --- | ---: |
| Which declaration does this call run? (Hugo) | 32.0 s → 7.0 s |
| Every type implementing an interface (Hugo) | 35.5 s → 10.3 s |
| Every use of a method, not the same-named ones (Hugo) | 28.8 s → 11.2 s |
| Direct callers of a method (Hugo) | 47.7 s → 24.5 s, $0.21 → $0.07 |
| Rename a method used across 13 files, keep it compiling (Hugo) | 558 s → 105 s (earlier run) |
| Every implementer of an interface (Hono) | 18.2 s → 11.4 s, $0.11 → $0.05 |

Two laps per task is a small sample, and single slow runs move the sums; the per-task tables, traces and the bugs these runs exposed are in the [Claude Code report](docs/benchmarks/claude-hono-2026-12-04.md) (Runs 11 and 12 here). To rerun: [docs/benchmarks/README.md](docs/benchmarks/README.md). Older Codex runs: [history](docs/benchmarks/history.md).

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

Configuration, the shared daemon, the command line and client setup: [docs/usage.md](docs/usage.md). Security model: [SECURITY.md](SECURITY.md). Changes: [CHANGELOG.md](CHANGELOG.md). Contributing: [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT
