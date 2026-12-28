# codeveloce-mcp

[![CI](https://github.com/tamutamu/codeveloce-mcp/actions/workflows/ci.yml/badge.svg)](https://github.com/tamutamu/codeveloce-mcp/actions/workflows/ci.yml)
[![npm](https://img.shields.io/npm/v/codeveloce-mcp)](https://www.npmjs.com/package/codeveloce-mcp)
[![Latest release](https://img.shields.io/github/v/release/tamutamu/codeveloce-mcp)](https://github.com/tamutamu/codeveloce-mcp/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

**Find the callers your change forgot.**

An AI agent, or a person, changes a function. The build passes and the tests pass, but a caller in another file relied on the old behavior. codeveloce asks your project's own language server which callers, implementations and tests a change left alone, and lists them. It works inside Claude Code and Codex, from the command line and on pull requests, for Go, TypeScript and Python.

### A real one

In December 2025 a [Hugo commit](https://github.com/gohugoio/hugo/commit/96777d9b8939a2cc6a511cbdcf64d4f899e98f66) started to use a parameter that a method had ignored until then. One caller had always passed a value for it. Everything compiled, and the change was released in v0.153.4. The [fix](https://github.com/gohugoio/hugo/commit/edeebf0d), in v0.153.5, was to that caller.

Run on the first commit, `codeveloce-mcp review` names the line in its first entry:

```text
### codeveloce review: 0 new errors, 2 unchanged places to check

**`(*PageMatcherParamsConfigs).InitConfig`** changed (resources/page/page_matcher.go:365). Not changed with it:
- config/allconfig/allconfig.go:921
- hugolib/page__meta.go:129
- tests: resources/page/page_matcher_test.go:133, 159, 194
```

We replayed merged commits of Hugo and Hono to see [how often this helps and how much it says for nothing](docs/benchmarks/review-prs.md).

## Try it

**In Claude Code or Codex.** Run one command, open a new session, and work as usual:

```sh
npx -y codeveloce-mcp@latest setup claude --apply --auto-install-lsp   # or: setup codex
```

The agent gets [tools](#what-it-does) to look up callers, rename safely and review its own diff. Ask it, for example: *"Which callers did this change miss? Leave the files untouched."*

**On a branch**, without an agent:

```sh
npx -y codeveloce-mcp@latest review --base origin/main --auto-install-lsp
```

**On pull requests**, as a [GitHub Action](docs/usage.md#reviewing-a-branch-or-pull-request) that needs no token:

```yaml
- uses: actions/checkout@v4
- uses: tamutamu/codeveloce-mcp@v0.22.0
```

Language servers install on demand. JavaScript, HTML and CSS are supported for navigation.

### While the agent is still editing

A teammate adds a caller while your agent is working. Both versions compile. When the agent checks its work, codeveloce rechecks the agent's recent answers and points to the new caller.

![An agent spots a new billing caller while the compiler reports zero errors](docs/context-demo.gif)

[How we tested this scenario](docs/benchmarks/context-freshness.md) · [Go migration and review guide](docs/usage.md#reviewing-and-migrating-go-code)

## What it does

| Question | Tool |
| --- | --- |
| Move Go uses to an existing function and keep both declarations | `rename_symbol(uses_only=true, apply=true)` |
| What changed in this turn, and why? | [`visualize_changes`](docs/usage.md#turn-comparisons) before and after editing |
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

Every list is complete and sorted, or says `Incomplete:`; that wording stops agents from re-checking with `rg`. Sessions on one repository share a warm daemon (`--shared`), so a new session's first answer takes 0.2 s instead of the 13 s tsserver needs to load Hono.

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

Claude Code (`claude-sonnet-5-5`) on ordinary requests that name no tool, a fresh clone per session, arms alternated, graded against the compiler, tests and `go vet`. Three arms: Claude Code alone, Claude Code with its built-in `LSP` tool (the official `typescript-lsp` / `gopls-lsp` plugin's server config), and Claude Code with codeveloce-mcp (its shared daemon already running, as a second session in a repository finds it).

| Repository | Sessions per arm | Claude Code alone | + built-in LSP | + codeveloce-mcp |
| --- | ---: | ---: | ---: | ---: |
| [Hugo](https://github.com/gohugoio/hugo) (Go), 11 tasks | 22 | 1508 s, $2.04, 20/22 | 1441 s, $1.82, 21/22 | **1014 s (−33%), $1.37 (−33%), 22/22** |
| [Hono](https://github.com/honojs/hono) (TypeScript), 13 tasks | 26 | 539 s, $1.90, 24/26 | 622 s, $2.30, 22/26 | **476 s (−12%), $1.71 (−10%), 26/26** |
| [FastAPI](https://github.com/fastapi/fastapi) (Python), 3 tasks on common attribute names | 12 | 285 s, $1.55, 9/12 | 271 s, $1.32, 11/12 | **229 s (−20%), $0.74 (−52%), 12/12** |
| FastAPI, 5 tasks a `grep` settles | 10 | 104 s, $0.54, 10/10 | 113 s, $0.56, 10/10 | 115 s, $0.56, 10/10 |

Hugo and Hono were measured with 0.14.0, FastAPI with 0.15 (the five `grep` tasks) and a pre-release build of 0.16 (the attribute tasks, four laps). Time and cost are sums over all sessions; the last number is answers right on the first try. The agent called the built-in `LSP` tool in 6 of 70 sessions and codeveloce-mcp in 49 of 70. FastAPI's attribute tasks ask about fields of its `Dependant` dataclass named `name`, `path` and `dependencies`: `grep` finds 120, 63 and 61 lines, of which 6, 6 and 12 are that class's. Where a `grep` alone settles the answer (the second FastAPI row: 6–20 s), there is no difference either way.

Largest gains per task (median, Claude Code alone → with codeveloce-mcp):

| Task | Time |
| --- | ---: |
| Which declaration does this call run? (Hugo) | 32.0 s → 7.0 s |
| Every type implementing an interface (Hugo) | 35.5 s → 10.3 s |
| Every use of a method, not the same-named ones (Hugo) | 28.8 s → 11.2 s |
| Direct callers of a method (Hugo) | 47.7 s → 24.5 s, $0.21 → $0.07 |
| Rename a method used across 13 files, keep it compiling (Hugo) | 558 s → 105 s (earlier run) |
| Every implementer of an interface (Hono) | 18.2 s → 11.4 s, $0.11 → $0.05 |
| Every use of a dataclass field named `name` (FastAPI) | 38.8 s → 16.7 s, $0.23 → $0.06, first try 1/4 → 4/4 |

Two laps per task is a small sample, and single slow runs move the sums; the per-task tables, traces and the bugs these runs exposed are in the [Claude Code report](docs/benchmarks/claude-hono-2026-12-04.md) (Runs 11–13 here). To rerun: [docs/benchmarks/README.md](docs/benchmarks/README.md). Older Codex runs: [history](docs/benchmarks/history.md).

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
