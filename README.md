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
| Does my edit still compile? | `check_errors`: the changed files and every file of the packages that import them, all errors at once, in seconds |
| Rename everywhere, not the same-named ones | `rename_symbol` (also comments, test titles and Go files behind build tags) |
| Add the missing imports | `resolve_imports` |
| Outline, declarations by name, quick fixes | `file_outline`, `search_symbols`, `refactor` |

Every list is complete and sorted, or says `Incomplete:`; that wording stops agents from re-checking with `rg`. Sessions on one repository share a warm daemon (`--shared`), so a new session's first answer takes 0.2 s instead of the 13 s tsserver needs to load Hono. The same tools run from the shell: `codeveloce-mcp call find_references path=src/app.ts symbol_path=createApp`.

## Measured effect

Claude Code (`claude-sonnet-5-5`) with and without the MCP, on ordinary requests that name no tool, a fresh clone per session, arms alternated. Answers are graded against the compiler, edits by tests and `go vet`.

| Repository | Sessions per arm | Time | Cost | Correct on first try |
| --- | ---: | ---: | ---: | ---: |
| [Hono](https://github.com/honojs/hono) (TypeScript), 13 tasks | 26 | 818 s → 520 s (**−36%**) | −9% | 24 → 26 of 26 |
| [Hugo](https://github.com/gohugoio/hugo) (Go), 11 tasks | 22 | 1237 s → 896 s (**−28%**) | −40% | 20 → 22 of 22 |
| Hugo, renames across 13 and 31 files, "keep it compiling" | 6 | 3412 s → 1133 s (**−67%**) | −19% | 3 → 6 of 6 |

Largest gains per task (median):

| Task | Without → with |
| --- | ---: |
| List the direct callers of a method (Hugo) | 57 s → 16 s, $0.38 → $0.07 |
| List every type implementing an interface (Hugo) | 30 s → 10 s |
| Rename a method used across 13 files, keep it compiling (Hugo) | 558 s → 105 s |
| List every implementer of an interface (Hono) | 22.0 s → 9.1 s, $0.11 → $0.05 |
| List every use, tests included (Hono) | 18.0 s → 10.6 s |

In the rename rows, three runs without the MCP hit the 600 s session limit while `go vet ./...` was still running; their time counts as 600 s. On Hono the agent did not call the MCP in 4 of the 13 tasks (symptom-only bug fixes, a contract change, a text search); two slow baseline runs there (190 s, 105 s) account for much of the −36%. Over the 9 tasks where it did call the MCP: 404 s → 353 s (−12%), −15% cost, first-try 16 → 18 of 18. A rename there got slower (21 s → 32 s) because `check_errors` listed 4 errors from Hono's benchmark folder, whose dependencies are not installed; 0.14 skips such packages and asks tsserver directly, and the rename is back to 22 s (baseline 21 s, 3 runs each). Per-task tables, traces and the bugs these runs exposed: [Claude Code report](docs/benchmarks/claude-hono-2026-12-04.md), [older Codex runs](docs/benchmarks/history.md).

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
