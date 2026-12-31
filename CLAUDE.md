# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

`codeveloce-mcp` (module `github.com/tamutamu/codeveloce-mcp`, Go 1.26) is an MCP server that bridges coding agents to real local language servers (gopls, typescript-language-server, Pyright, HTML/CSS). Results come live from the LSP; there is no index or embeddings.

## Commands

```sh
go build ./...
go build -o ~/bench/bin/codeveloce-mcp ./cmd/codeveloce-mcp/   # binary used by the ~/bench/hono Codex setup (restart Codex to pick it up)

# What CI runs on Linux (gofmt -l . must print nothing); macOS and Windows run go test and the real-LSP tests
go test ./... && go test -race ./... && go vet ./... && gofmt -l .

# Single test
go test ./internal/tools -run '^TestReferencesIncludeTestProjectFiles$' -count=1 -v

# Real-LSP integration tests are opt-in (need gopls / typescript-language-server / pyright on PATH; =go runs the Go ones only)
CODEVELOCE_REAL_LSP=1 go test ./internal/tools ./internal/mcpserver -run '^TestReal' -count=1 -v -timeout=6m
# CI also sets CODEVELOCE_TSSERVER_PATH=$(npm root -g)/typescript/lib/tsserver.js

# CLI subcommands (cmd/codeveloce-mcp): setup / doctor / shared / guidance (prints the block setup writes)
codeveloce-mcp doctor --workspace . [--auto-install-lsp] [--probe path/to/file.ts]
codeveloce-mcp setup {claude|codex} --apply [--auto-install-lsp] [--no-guidance]
codeveloce-mcp shared {status|stop}
```

Server flags of note: `--workspace`, `--result-format both|text|readable` (installer registers `readable`), `--auto-install-lsp`, `--prewarm` (default true), `--request-timeout`, `--max-results`.

npm distribution: `npm/config.json` holds the package name (change it there when the product is renamed); `node npm/build.mjs --version X.Y.Z --dist dist` turns goreleaser's binaries into one package per platform (`os`/`cpu` set) plus the main package whose `bin` launcher runs the matching binary. The `npm` job in `release.yml` publishes them with npm Trusted Publishing (GitHub OIDC; each of the seven packages lists `tamutamu/codeveloce-mcp` + `release.yml` as trusted publisher on npmjs.com, no token), then the `mcp-registry` job publishes `server.json` (version set from the tag) to the MCP Registry with `mcp-publisher login github-oidc`. Retry a failed job with `gh run rerun <run-id> --failed`. The main package's `mcpName` comes from `server.json` `name`, and `server.json` `packages` points the MCP Registry at the npm package (rename both with the product).

CI (`.github/workflows/ci.yml`) also asserts that `.codex-plugin/plugin.json`, `.claude-plugin/plugin.json`, `.claude-plugin/marketplace.json`, `server.json` and the `npx` pin in `.mcp.json` agree, and that `.mcp.json` passes `--auto-install-lsp` (`.github/scripts/validate_packaging.py`). Bump them together with `CHANGELOG.md`. The plugin starts the server from npm, so tag right after the release commit reaches `main`: until npm serves the pinned version, new plugin installs cannot start.

### Agent A/B benchmarks (evaluation only, not product code)

`docs/benchmarks/compare_session.py` runs Codex with/without the MCP against a corpus (Hono tasks in `hono_tasks.py`, TypeORM in `typeorm_tasks.py`):

```sh
COMPARE_CORPUS=hono COMPARE_MCP=/tmp/codeveloce-mcp \
  SESSION_OUTPUT=~/.local/share/codeveloce-ab/session-<name> \
  python3 docs/benchmarks/compare_session.py --tasks hono-plain-refs --laps 1
```

`docs/benchmarks/compare_claude.py` is the Claude Code harness behind the README numbers (arms `baseline`, `lsp` = built-in LSP tool with the official plugin config, `mcp`, `mcp-warm`, `serena`, `serena-guided`; corpora `hono`, `hugo`, `fastapi`); `docs/benchmarks/README.md` has the setup. `mcp-warm` runs `shared stop`, which stops every daemon of the user: do not run two harness processes or use `shared stop` yourself while one runs (set `CODEVELOCE_RUNTIME_DIR` to a short private directory for manual tests).

`--tasks` takes task IDs (`hono-plain-refs`), not `GROUPS` keys (`plain-refs` → `unknown task`). Do not put tasks that touch the same files in one thread (`TASK_FILES`). Traces/CSVs land under `$SESSION_OUTPUT/logs` and `/sessions`.

## Architecture

Request flow: `cmd/codeveloce-mcp` → `internal/config` (YAML or auto-detection) + `internal/workspace` (path confinement) → `tools.Engine` → `lsp/session` (LSP subprocess per root/profile, started on demand) → `lsp/transport` (JSON-RPC over stdio).

Shared mode (`--shared`, registered by `setup` and `.mcp.json`): the stdio process pipes to a per-workspace daemon (`internal/daemon`, `cmd/codeveloce-mcp/shared.go`) keyed by version, binary identity and server flags, so sessions reuse warm language servers. The daemon is the same binary with `--daemon-key`; it holds a flock for its lifetime, writes `<key>.json` for `shared status|stop`, and exits after `--shared-idle`. Unix only; any failure before the first stdin byte falls back to in-process.

Startup: with `--prewarm` (default), `tools.Engine.Prewarm` (`prewarm.go`) starts in the background one installed server per language (TypeScript, Go, Python), the root owning the most source files, and loads the tsconfig project. For Pyright (≤3000 source files) it opens a `workspace/diagnostic` request with a partial-result token, the only way a pull client gets Pyright to analyse the workspace; `session/warm.go` closes it (a token-less `workspace/diagnostic`) before the first change notification, because a running analysis re-checks every importer after each edit on the thread that answers requests, and re-opens it after a minute idle. It never blocks the MCP handshake and skips servers that need `--auto-install-lsp` provisioning.

- **`internal/mcpserver`** — the public MCP surface. `server.go` holds:
  - `serverInstructions`: Codex shows the model only the first ~247 characters before expanding the MCP, so this one string drives tool selection. Its first 198 characters (the A/B-measured v3 relation phrases, through "Declaration a call runs: get_definition.") must stay verbatim: a shorter 10-tool rewrite cut MCP use to 2 calls in 24 Hono sessions, and tools named only after the preview were not chosen. The next phrase, "Missing imports: resolve_imports(apply=true).", replaced "…refactor, not hand edits." (2026-11-29), which made the agent apply one quick fix per name. `server_test.go` pins this preview, caps the string at 450 characters and requires it to name every public tool. Codex reads the full `setup --apply` guidance block (`cmd/codeveloce-mcp/guidance.go`); without it the agent skipped the MCP in most sessions.
  - `definitions()`: the **only** public catalog — fifteen tools (`search_symbols`, `get_definition`, `find_references`, `get_incoming_calls`, `find_implementations`, `rename_symbol`, `describe_symbol`, `file_outline`, `check_errors`, `refactor`, `follow_definition`, `resolve_imports`, `review_changes`, `visualize_code`, `visualize_changes`) with lean schemas and model-facing descriptions. All but `visualize_code` are built by `wrap()`, which normalizes absolute in-workspace paths and, for every tool except `rename_symbol` and `refactor`, attaches a warm report so a warm-up limit yields a partial result marked incomplete. `prepareRelationInput` forces line previews for references, definitions, callers and implementations. `relation_view`/`source_limit`/`max_lines` are not in the public schemas. `toolAnnotations` marks `rename_symbol`, `refactor` and `resolve_imports` destructive, `visualize_code` and `visualize_changes` non-destructive writes, and the rest read-only. The assist tools live in `internal/tools/assist.go`, `follow.go` and `imports.go` and render in `readable_assist.go`.
  - `freshness.go`: per client connection (`*mcp.ServerSession`, never the shared daemon), the four most recent distinct eligible queries are kept as argument + answer digests (no source text); `check_errors` re-runs them and reports answers that changed after an edit, even when the code compiles.
  - Applied renames (readable mode): the handler runs `check_errors` on the edited files itself and drops diagnostics the rename cannot have caused (`checkAfterEdit`), or explains why no check is needed (`renameNeedsNoCheck`).
  - `visualize.go`, `graph_*.go`, `changes.go`: HTML reports from the embedded `graph.html` / `changes.html`, written only as new workspace-relative files (`saveHTML`). `visualize_code` calls the other catalog definitions and `internal/tools/graph*.go`: `architecture` and `data_flow` are Go only (`go/packages` + SSA, module downloads off), `call_graph` uses the LSP call hierarchy. `visualize_changes` keeps the latest 16 pre-edit snapshots in server memory, each usable only from the connection that took it; line ranges come from `git diff --no-index`. Its page opens with the agent's `what`/`why` (required) and, apart from them, what codeveloce checked (`changes_report.go`: `ReviewChanges` vs HEAD filtered to the reported files, and textual rename groups); it takes the overlay lock itself like `review_changes`. Headings are Japanese when the agent's text is.
  - `readableError`: readable-mode errors are `Error (CODE): message` plus a `Next:` step; LSP stack traces are stripped.
  - `readable*.go`: text rendering for `--result-format readable`. The wording is behavioral: it tells the agent whether a list is complete (`metaIndicatesComplete` from `meta.complete`/`meta.truncated`) so it does not re-call the tool or rg. Empty results say what to check (`No declaration found…`, `No callers found…`) rather than reading as a final answer; partial results carry an `Incomplete: …` line. "Edit these lines" wording previously caused 3× duplicate `find_references` calls — keep list-task and edit-task wording separate.
- **`internal/tools`** — `Engine` implements the LSP operations (search, relations, hierarchy, rename/edits; `FileOutline` backs both `file_outline` and `doctor --probe`; `CheckErrors` backs `check_errors`). Key cross-cutting pieces:
  - `helpers.go` target resolution: `path` + `name`/`symbol_path` resolve the declaration line when `line` is missing or wrong.
  - `warm.go` bounded project warm-up: Pyright runs with `diagnosticMode: "workspace"` (`session.configSection`; the session waits for its "Found N source files" log) and needs no warm-up (`SeesWholeWorkspace`). TypeScript only sees the project of an opened file, so candidate files containing the symbol spelling are `didOpen`ed under limits (40000 files / 512 MiB / 512 matching files). The candidate list is cached per query and invalidated when any source file changes. `outside_project.go`: for TS relations only candidates missing from tsserver's `projectInfo` list are opened (scripts and tooling outside `include`), plus test files for `find_references`; Pyright projects with `include`/`exclude` get their candidates opened too; Go lines behind build tags or in dependent modules are reported as `unchecked`. Never call a list complete, or a text match "not a use", for files the server did not load. The 512-file cap counts only files actually opened: TypeScript opens those outside the declaration's project, and gopls is sent change notices (`announceGoFiles`) and then asked (hover) about one file of each candidate directory, once per server and again when it changed: the notice alone does not make gopls load a new or moved package. tsserver answers callers and implementations from one project, so `outside_relations.go` asks each other project with `projectFileName`.
  - `relation_source.go` extracts LSP declaration source for an exact, unique search result and supplies caller line previews.
  - Result `meta.Complete` must be `!truncated` (engine.go, hierarchy.go).
  - `review_changes` (`review.go`, `review_symbols.go`; Go, TypeScript, Python): changed declarations = innermost `documentSymbol` entries overlapping `git diff -U0 HEAD` ranges; removed ones come from the same server while `withHead` overlays the HEAD content (the same `OverlayMu` write lock as `check_errors`; deleted files get `Store.Close`). Errors come from `CheckErrors`. Uses the diff already edited and import lines are dropped. No second server, no test runs. Changed dependency and settings files (`dependencies.go`) add their importers (or every file) to `check_errors`. No count limits: past `reviewBudget` the result names the `offset` to continue from.
  - `rename_symbol(uses_only=true)` (`migrate.go`, Go only): redirects uses between two existing exported functions without touching either declaration; bindings are validated in gopls before writing.
  - `check_errors` (`assist.go`): diagnostics are requested, not awaited, wherever the server allows it. gopls: pull, unopened files read from disk (`didChangeWatchedFiles` first). TypeScript: `typescript.tsserverRequest` → `syntactic/semanticDiagnosticsSync` (`check_tsserver.go`); semantic errors of a file that tsserver put into an inferred project although a tsconfig applies to its folder are returned apart as `outside_project` (default options, not real errors of the build). Pyright: pull through dynamic registration, open documents only (`Capabilities().DiagnosticsOpenOnly`; the session waits for the registration at start because Pyright stops pushing). Other servers wait for pushes (50 files). Dependents (`check_dependents.go`) are direct importers plus importers of re-exporting files (`export … from`, `__init__.py`), nearest first. TypeScript and Python dependents are then narrowed (`check_surface.go`, `check_surface_py.go`): the hover signatures of the declarations the diff touches are compared with HEAD under the overlay write lock, and an importer whose named imports all kept their type is skipped (`unaffected_files`; `review_changes` counts them as covered). Errors in importing files that the committed tree also has are counted, not listed (`check_baseline.go`): the changed files are shown to the servers with `git show HEAD:` content under `Engine.OverlayMu` (`wrap()` takes the read lock for every tool except `check_errors`, `review_changes` and `rename_symbol(uses_only=true)`, which lock for themselves, as do `visualize_code` and `visualize_changes`; never nest read locks), cached per HEAD.
- **`internal/language/profile.go`** — MCP `language` ↔ LSP profile ↔ extensions (e.g. `typescript` → `typescript-javascript`). Project detection is `DetectWorkspace` in `internal/config/detect.go`, default server commands are in `internal/config/automatic.go`, pinned installs in `internal/managedlsp`; adding a language touches all four. `internal/onboard` is imported only by its own tests (the `onboard` tool was removed).
- **`internal/managedlsp`** — `--auto-install-lsp`: pinned servers installed once into `~/.cache/codeveloce-mcp/servers/` (override `CODEVELOCE_CACHE_DIR`) and launched by absolute path.
- **`internal/fileuri`** — the only place that converts between paths and `file://` URIs (Windows drives, escaping, the different spellings servers use). Never build or parse a file URI by hand: until 0.21 that made every reference search on Windows answer "0 results".
- **`internal/document`** (open-document store, UTF-16 positions), **`internal/symbol`** (session-local `symbol_id` registry), **`internal/normalize`** (LSP → core types).
- `skills/codeveloce-mcp-setup/` is the setup skill shipped in the Claude/Codex plugins.

Older benchmark history is in `docs/benchmarks/history.md`, labelled by the architecture it measured. If docs and code disagree, trust `definitions()`.

## Working here

The codeveloce LSP usage guide (tool choice, `path` vs `symbol_path`, readable-mode `Next:`/`Incomplete:`) is in `AGENTS.md`; follow it. If MCP is not connected, use ordinary search/edit/test tools.

Issues and specs are GitHub issues, managed with `gh` (`docs/agents/issue-tracker.md`; labels and domain layout in `docs/agents/`).

Commits use Japanese Conventional Commits. Do not commit or push without an explicit request.
