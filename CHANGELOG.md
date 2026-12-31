# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).


## [Unreleased]

## [0.22.0] - 2027-01-01

### Fixed

- **`check_errors` answered “0 errors” for changes that broke other files** (also in earlier releases; `review_changes` and the check after `rename_symbol` use the same code), in these cases:
  - the workspace is a folder inside the Git repository, or `diff.noprefix` / `diff.mnemonicPrefix` is set: importers whose types broke were skipped as unaffected (TypeScript, Python);
  - a TypeScript or Python file was moved: the importers that still use the old path were counted as errors from before the change, or not checked at all when the move was staged;
  - a changed file has a name outside ASCII, such as Japanese, and `core.quotepath` has its default value: the file was skipped.
- TypeScript: `find_implementations` left out classes without a name of their own, such as `const X = class extends Base` and `export default class implements Runner` (also in earlier releases).
- HTML reports written by codeveloce no longer count as changed files.

### Changed

- `find_implementations` says what its list covers. For Go it names what gopls leaves out: types declared inside a function of another package, and files behind build tags.
- **`visualize_changes` now writes a report for people, not only a diff.** The page opens with what the agent did, why, where to look and what it did not verify, and shows apart from that what codeveloce checked: compile errors, uses left unchanged, related tests, and lines on which only a name changed. `what` and `why` are required to write the page. Headings are Japanese when the text is.

## [0.21.2] - 2026-12-28

### Fixed

- **Go: uses in a package created or moved after gopls started were often missing from lists labelled complete** (also in earlier releases). gopls is now asked about each directory that spells the symbol, so it loads the package first.
- TypeScript: the first `search_symbols` of a project sometimes answered nothing for a declared name (also in earlier releases; `resolve_imports` uses the same search).
- TypeScript: `find_implementations` includes object literals typed as the interface; they were left out of lists labelled complete (also in earlier releases).
- **A dependency update that broke the build was answered with "no changed source files".** When `go.mod`, `package.json`, `package-lock.json`, `pyproject.toml` or `requirements*.txt` changes, `check_errors` and `review_changes` now check the files that import what changed. Imports of a removed npm or Python package are listed even while it is still installed, and a warning says when the installed npm version is not the declared one. A change of `tsconfig.json`, `jsconfig.json`, `pyrightconfig.json`, the `typescript` version or a global `@types` package checks every file of that language. An updated dependency that no file imports (mostly indirect ones) and the lock files of pnpm, Yarn, uv and Poetry are not checked: the result says so and asks for a build.
- **TypeScript: `get_incoming_calls`, `find_implementations` and the call graph left out callers and implementations in other projects**, including tests the build project excludes, some of them in lists labelled complete. The projects of those files are now asked too, so caller lists are longer where such files exist.
- **A common name stopped at 512 files and marked the list incomplete**, and a TypeScript rename of one failed. TypeScript counts only the files outside the project, gopls is told which files to reread instead of opening them all (first searches on golang.org/x/tools: 10–13 s to 3–8 s), and Pyright projects with a plain `include` skip the files it already covers.
- **`review_changes` inspected only 24 declarations and 40 files.** It now inspects all of them; a change too large for one call says which `offset` to continue from.
- Go files whose build constraint the build satisfies are checked and searched instead of being skipped as build-tagged.
- Startup loads the TypeScript project from `src/` first and runs one reference search, so the other projects of the solution are loaded too. It could load a tooling folder that sorts before `src/`, which left the first search about three times slower on Hono.

### Changed

- `get_incoming_calls` lists callers in tests the build project excludes, so lists are longer (Hono `getPath`: 1 to 19).
- `review_changes` takes an `offset` to continue a change too large for one call.
- Releases publish the main npm package only once npm serves every platform binary. Installed earlier, `npx` kept a copy without the binary.

## [0.21.1] - 2026-12-28

### Fixed

- **Windows: `find_references` answered "0 results" and `rename_symbol` failed for every symbol.** File URIs were built and parsed without the drive letter, so each location the language server returned was dropped as outside the workspace. All conversions now go through one package. The full test suite and the tests against real gopls, typescript-language-server and Pyright pass on Windows, and CI runs them on Windows and macOS.
- **Uses outside the configured project were missing from lists labelled complete.** Files that a `tsconfig.json` or Pyright's `include` leaves out (scripts, build tooling, tool configuration) are now searched by `find_references`, and `review_changes` reports them. The text search under the list had called such lines "not uses of this symbol". Lines in Go files behind build tags or in another module that requires this one are listed as not checked, and the answer is marked incomplete. `get_incoming_calls` and `find_implementations` say which uses they leave out. The first query about a symbol used outside the project takes longer, because those files are loaded.
- TypeScript: `check_errors` and `review_changes` no longer count the type errors of files that no `tsconfig.json` includes. tsserver checks those with default settings, so a script configured by another file showed errors its build does not have (with TypeScript 6, "Cannot find name 'node:os'"). They are listed apart, as possible errors. Syntax errors stay errors.
- Go: a build-tagged or dependent-module line is reported as not checked only when it can refer to the symbol (through its package, or as a method or field selector).
- Source kept in `build/`, `dist/`, `target/` or `coverage/` is searched when Git tracks it.
- `review_changes` returns an empty list instead of `null` when there is nothing to report.
- Workspaces whose path contains a space, `%` or `#` are announced to the language server with a correctly escaped root URI.
- Diagnostics a server publishes under another spelling of the same URI (`%5Bid%5D.tsx` for `[id].tsx`) are found.

### Changed

- The Claude Code and Codex plugins start `npx -y codeveloce-mcp@<exact version>` and no longer need a `codeveloce-mcp` binary on `PATH`.
- `visualize_changes` reports are in English.
- `review_changes` no longer runs a project-wide text search for each changed declaration; the findings are the same.

## [0.21.0] - 2026-12-27

### Added

- Add `visualize_changes` for side-by-side HTML comparisons against a pre-edit snapshot or Git HEAD, with line-specific conversation notes.

- Add animated, interactive Go package architecture, multi-level LSP call hierarchy, Go SSA value flow and direct impact graphs to `visualize_code`. The Go `overview` view combines all four graphs in one HTML file with a resizable inspector. The Calls tab starts with a focused path and supports expanding individual branches from source lines. Deep call graphs use wider spacing and support horizontal dragging. Inline code folds gaps between call sites and can expand upstream and downstream nodes together. Graphs link to embedded source files, highlighted call sites and related nodes.

## [0.20.0] - 2026-12-21

### Removed

- Remove the standalone `call` command. Agents and automation use the MCP protocol directly.
- Remove retired document-symbol and diagnostic handlers, unused LSP capabilities, and obsolete relation views.

### Changed

- Export HTML reports through the MCP tool `visualize_code`.

## [0.19.0] - 2026-12-21

### Added

- Export standalone, searchable HTML reports from CLI queries with `--html`.

### Changed

- Translate three benchmark reports into English and remove obsolete design documents.

## [0.18.1] - 2026-12-20

### Changed

- `check_errors` does less work after an edit. It compares the signatures of a changed file only when another changed file or an importer names it (a test file is skipped), and not at all when every edit is inside the body of a function that returns no value. When it re-runs recent `find_references` queries to report changed answers, it skips the declaration quote and the project-wide text search. On a small TypeScript project with a spec-change edit: 0.42 s → 0.28 s, same result.

## [0.18.0] - 2026-12-19

### Fixed

- After a TypeScript file that had been deleted came back (`git restore`), `check_errors` and `review_changes` could still report "Cannot find module" in its importers until tsserver's file watcher noticed. tsserver now reloads its project once when such a file is reopened.

### Changed

- Claude Code loads every tool in the first prompt (`_meta` `anthropic/alwaysLoad`). Each MCP session previously spent one ToolSearch turn (about 20k tokens of resent context) before its first call.
- An applied `rename_symbol` reports the `check_errors` result for the edited files in the same response instead of asking for another call. Diagnostics a rename cannot cause (not on a rewritten line, not naming the symbol) are counted, not listed; files with other diagnostics are checked again with the replaced content, and what they reported then is counted as already there. Only files reporting something are checked twice. When the new name was spelled in none of the edited files (for a member: not in its declaring file and not as `.name` elsewhere), the rename cannot collide with anything there and every rewritten line is a use the server resolved, so no check runs and the report says none is needed: FastAPI's `Dependant.path` → `route_path` rename takes 0.2 s instead of 9.5 s. Go renames that rewrote build-tagged files as text are always checked.
- The applied rename quotes the rewritten lines, says that its search for the old name covered every source file of the project (and says so when nothing is left), lists the lines it left alone, and quotes the first documentation lines that still name it, so the agent no longer runs `git diff` and grep to see them. It no longer tells the agent to run tests.
- `check_errors` checks a TypeScript importer of the edited files only when a name it imports changed its type. The signature of each declaration the diff touches is compared with HEAD (the server's hover, with the committed content shown to it); a method-body edit checks no importer, a changed return type checks the importers of that function. Default, namespace, dynamic and unreadable imports, edits outside a declaration and truncated types count as changed. On Hono, a contract change in `utils/url.ts` was checked in 1.8 s instead of 9.9 s: 24 importers, `hono.test.ts` among them, import only names that kept their type. Python importers are narrowed the same way (`from m import a, b` by name, a package's `__init__.py` passing on what it imports; `import m` and star imports count as changed). A declaration whose type is inferred from a changed one is compared next, up to three rounds. FastAPI's `Dependant.path` field renamed with `sed`: 7 files checked instead of stopping incomplete at 300, 663 importers skipped.
- `find_references` shows a multi-line call through its closing parenthesis, so the arguments need no extra read. When there are at most six uses outside imports and test files, it also quotes the lines around each (4 before, 6 after, none repeated): on Hono's contract task the agent read exactly those lines with `sed` in a turn of its own. Such a short list also quotes the declaration whose uses they are, when it is at most 60 lines.
- `find_implementations` lists each implementing class's members with their lines; identical classes are shown once.
- A complete `find_references` list ends with what a text search of the project adds: no other line spells the name, or the few lines that do and are not uses (same-named symbols, comments, strings), or only their count; and the doc files naming it. On FastAPI's keyword-argument task the agent grepped for these after the list in 2 of 3 sessions, one turn each.
- Pyright analyses the whole workspace in the background after start (projects up to 3000 source files), and the analysis stops before the first edit is sent to it. Pyright evaluates nothing until asked when diagnostics are pulled, so the first `find_references` on a FastAPI field took 6–7 s; warm, 0.25 s. Kept running, the analysis started again over every importer after each edit and doubled the next `check_errors` (11 s → 21 s); an edit discards Pyright's analysis anyway, so stopping then loses nothing. After a minute without requests the analysis runs again for the next session. FastAPI: 45 s of one core and about 900 MB.

## [0.17.0] - 2026-12-18

### Fixed

- `check_errors` treats a file the change deleted as changed: its importers' errors are compared with HEAD instead of all being listed as new, and no "path does not resolve" warning marks the result incomplete.
- A document closed because its file was deleted is opened again when the file comes back. tsserver kept reporting "Cannot find module" for a restored file.

### Changed

- **`review_changes` reviews TypeScript and Python as well as Go.** Changed declarations are the innermost document symbols the diff touched; removed or renamed ones are resolved by the same language server while it briefly sees the committed content of the changed files (the mechanism `check_errors` already used), so no second server and no copy of HEAD are needed. The committed declarations are read from a copy outside the workspace, so the server does not re-analyse importers: a warm FastAPI review went from 15–23 s to 1.9 s. Import lines and uses the diff already edited are left out. Python `test_*.py` files and `.test/.spec` JavaScript files count as tests.
- `review_changes` readable output groups the lines of one file, kind and declaration into one row (a Hono review: 5,493 → 971 characters), and the default limit is 50 findings (max 200).

## [0.16.0] - 2026-12-12

### Added

- Session-local context updates in `check_errors`, Go migration to an existing function with `rename_symbol(uses_only=true)`, and read-only Go diff review via `review_changes`.

### Changed

- **Python: references, callers and rename see the whole workspace without opening files.** Pyright is configured with `diagnosticMode: "workspace"` (through `workspace/configuration`; a server `settings` value wins), and the session waits until Pyright has listed the workspace's source files. In its default mode Pyright answered only from open files, so a candidate walk opened every file spelling the name, at most 512: FastAPI's `Dependant.name` (120 lines spell `.name`) came back marked incomplete after the walk hit the limit. It is now complete in 0.5 s warm.

### Fixed

- Flush pending Go file changes before checking diagnostics with gopls 0.25 so new implementations and repaired callers are visible immediately.

- `rename_symbol` no longer rewrites comments and strings for a plain lower-case name. Renaming FastAPI's `Dependant.path` to `route_path` rewrote 228 lines of `routing.py`, the key `endpoint_ctx["path"]` among them, and failed its tests. Mentions are rewritten only for identifier-shaped names (`mergePath`, `SecurityBase`, `create_model_field`), and `not_renamed` is not listed for plain words (2855 unrelated `path` lines).
- Benchmark harness: FastAPI tasks on fields of `Dependant` whose names are common attribute names (`fastapi-field-name`, `fastapi-field-deps`, `fastapi-field-rename`). With Claude Code, 4 laps: −20% time, −52% cost, first try 12/12 against 9/12 alone (README, Run 13).

## [0.15.1] - 2026-12-11

### Fixed

- Release: the npm job of 0.15.0 stopped after two of seven packages when the Sigstore transparency log answered 500, and a rerun could not publish over them. The job now skips versions already on npm and retries a failed publish. 0.15.1 has the same code as 0.15.0, which is on GitHub Releases and the Go module proxy but not complete on npm.

## [0.15.0] - 2026-12-11

### Changed

- README: measured against Claude Code alone and Claude Code with its built-in `LSP` tool on Hugo, Hono and FastAPI (Hugo −33% time and cost, Hono −12% time and −10% cost, FastAPI no difference; the built-in tool was called in 5 of 58 sessions).

- **`check_errors` lists only the errors the change caused.** Importing files often carry errors of their own (Hono's benchmarks, FastAPI's examples: 107 errors and 21 000 characters after a one-line edit). When an importing file has errors, the servers are asked once more with the changed files showing their committed content (`git show HEAD:…`, in memory only); an error reported both times is counted as `preexisting_errors` and not listed. Other tool calls wait while the committed content is shown. Skipped for more than 40 changed files or 200 importing files with errors.
- The comparison with the committed tree is kept per `HEAD` commit, so a second check after another edit asks the servers once, not twice. For changed files that have errors, the result says how many errors each already had before the change (`errors_before`); their lines and names differ from the committed ones, so they stay listed.
- **`check_errors` follows re-exports.** A file that re-exports from a changed file (`export … from './x'`, a Python package `__init__.py`) passes the change on, so its importers are checked too, up to four hops; direct importers are checked first when the list exceeds a limit. Before, only direct importers were checked.
- **`check_errors` pulls diagnostics from Pyright.** Pyright registers pull diagnostics dynamically; the session now accepts that, and `check_errors` asks for each open file's diagnostics instead of waiting for pushes to settle. FastAPI, 4 files: 1.45 s → 0.2 s warm; the limit is 300 files instead of 50.
- `get_incoming_calls` names a Python method caller `Class.method` (Pyright gives the bare name: FastAPI's four `__call__` callers read as one caller four times) and no longer counts each Pyright call site twice ("+1 more call in this caller" for a single call).
- A panic inside a tool fails that call with `INTERNAL_ERROR` instead of ending the shared daemon and disconnecting every session of the workspace.
- Benchmark harness: FastAPI tasks for Python (`fastapi_tasks.py`, answer keys from `ast`), and `docs/benchmarks/README.md` describes how to reproduce the runs.
- `check_errors` reports how many importing files it checked, not how many it found, when a limit cut the list.
- Python files are detected without a `pyproject.toml`, `requirements.txt`, `Pipfile` or `setup.py`: a `.py` file outside any Python project root makes its nearest project root (or the workspace root) a Python root. `setup.cfg`, `uv.lock` and `poetry.lock` also mark a Python project.
- A pinned language server already installed in the cache is used when `PATH` has none, without `--auto-install-lsp` (the flag still gates downloads). `codeveloce-mcp call` after `setup --auto-install-lsp` answered "language server executable not found".
- `codeveloce-mcp call` accepts comma-separated values for list parameters (`paths=a.ts,b.ts`), and `call --auto-install-lsp` no longer reuses a daemon that was started without the flag.
- The shared daemon falls back to `/tmp/codeveloce-mcp-<uid>` when `XDG_RUNTIME_DIR` or `TMPDIR` is too long for a Unix socket path, instead of running every session unshared and failing `call`.
- Benchmark harness: an `lsp` arm runs Claude Code's built-in LSP tool with the official plugin's server configuration, and a stopped run resumes.

### Fixed

- **`check_errors` missed Python importers that use relative imports.** `from .module import name`, `from . import module`, `from package import module` and src-layout imports (`pkg.mod` for `src/pkg/mod.py`) were not matched, so renaming a function FastAPI's `__init__.py` re-exports reported "No errors".
- `check_errors` without paths listed changed files relative to the git root, so a workspace in a subdirectory of the repository checked nothing (`git diff --relative` now).
- `check_errors` on many Python or TypeScript files reported `REQUEST_TIMEOUT` for files that were only waiting their turn: the 15 s request timeout started when the request was queued. A batch now has two minutes.
- Pyright exited when its `workspace/diagnostic/refresh` request was answered with "method not supported"; refresh requests are acknowledged.
- **A language server install that was interrupted blocked every later request for up to 15 minutes.** Closing the agent during the first `--auto-install-lsp` download left the install lock behind and later calls timed out waiting for it. The lock now records its owner; a lock whose owner is gone is released at once, and leftover staging directories are removed.
- `check_errors` failed entirely when one of the languages among the files had no language server installed. Those files are now reported as not checked and the other languages are checked.
- `check_errors` with a path that does not exist answered "No source files to check"; it now names the missing path.

## [0.14.0] - 2026-12-10

### Changed

- **`check_errors` asks tsserver directly for TypeScript/JavaScript.** typescript-language-server's `typescript.tsserverRequest` command reaches tsserver's synchronous syntactic and semantic diagnostics, so the result describes the current text without waiting for debounced pushes, and the 50-file cap no longer applies (1000, as for gopls). Hono after a rename, 21 files: 1.7 s → 0.11 s once the project is loaded. Servers without the command keep the push path.
- Importing files in an npm package whose dependencies are not installed (a `package.json` without `node_modules`, other than the edited files' package) are counted, not checked. Hono's `benchmarks/query-param` reported 4 errors (`Cannot find module 'mitata'`, implicit `any`) after every edit, and the agent stopped to rule them out. With both changes the Hono rename task takes 22 s with the MCP (32 s with 0.13; 21 s without the MCP).

### Fixed

- After an edit, `check_errors` on TypeScript could return before tsserver re-published the importers' diagnostics: on Hono, an export rename that broke 2 importers reported only the edited file's error, and undoing it still showed a stale error.

## [0.13.1] - 2026-12-10

### Changed

- README: Hono measured with the 0.13 build (818 s → 520 s over 13 tasks; −12% time and −15% cost over the 9 tasks that called the MCP).

## [0.13.0] - 2026-12-10

### Changed

- README cut to what the tools do, their measured effect and installation; the rest moved to `docs/usage.md`.
- **`check_errors` replaces a repository-wide build for Go.** gopls is started with pull diagnostics, so `check_errors` asks for each file's diagnostics in parallel, without opening files it has not opened (one `didChangeWatchedFiles` tells gopls to re-read them from disk), instead of re-sending every file (which made gopls re-type-check the package and its importers once per file) and waiting for a push. The 50-file cap is 1000 files for pull servers (TypeScript and Python servers only push and keep 50). On Hugo after renaming `Partition.GetOrCreate` (13 edited files, 217 importing files): 7.6 s for the first 50 files, incomplete → 25 s for all 230 files on the first call and 4 s after. The readable result tells the agent the check covers what `go build/vet ./...` or `tsc` would report.
- Warnings in importing files the change did not touch are counted, not listed (17 lines of unrelated vet hints on Hugo; 3264 → 371 characters).
- **`rename_symbol` renames Go uses behind build tags.** gopls does not load files such as `//go:build withdeploy`, so a rename left their calls behind; on Hugo the agent then sed-edited them and ran `go vet -tags withdeploy` for 390 s. For a package-level function, type, variable or constant, uses in those files (`alias.Old` in files importing the package, `Old` in files of the package) are now rewritten with the rest of the rename and reported as `build_tag_edits`. Method uses still need the receiver type and stay in `not_renamed`.
- The applied-rename text now says to verify with `check_errors()` and the changed packages' tests instead of "the test command named in the task", and explains that a `not_renamed` line behind a build tag may be a real use.
- Server instructions and the `setup` guidance name `check_errors` as the way to verify an edit instead of `go vet ./...` or `tsc`.

### Fixed

- `check_errors` missed Go files that break without importing the changed package, such as a method call through a field declared in another file of the same package (7 of 26 call sites on Hugo). Every file of each importing package is now checked.
- `check_errors` reported false errors for Go files behind build tags (`No packages found for open file`, undefined names), because gopls does not load them; the agent then ran `go vet -tags … ./...` for minutes. Those files are skipped and named, with the package-only build command for the ones the agent edited.
- The readable `check_errors` summary could print a negative number of changed files when the file list was capped.

## [0.12.2] - 2026-12-09

### Fixed

- `npx codeveloce-mcp setup … --apply` registered the binary inside npx's cache, which npm may delete; it also would have started every session through npx (1–5 s). It now copies the binary to `~/.local/share/codeveloce-mcp/bin` (`$XDG_DATA_HOME`, `%LOCALAPPDATA%` on Windows) and registers the copy. A global npm install registers the package's command on PATH. Running the npx setup again (`npx -y codeveloce-mcp@latest setup … --apply`) replaces the copy and keeps the registration, so that is the upgrade path.

## [0.12.1] - 2026-12-08

### Changed

- Releases publish the npm packages with npm Trusted Publishing (GitHub OIDC, no token or manual approval) and register `server.json` in the MCP Registry from the same workflow.

## [0.12.0] - 2026-12-05

### Added

- `--shared`: sessions on the same workspace share one warm set of language servers through a per-workspace background daemon (unix sockets; falls back to in-process elsewhere). On Hono a new session's first `find_references` went from 13.0 s to 0.20 s. The daemon exits after `--shared-idle` (default 15m) without clients. `setup` and the plugin `.mcp.json` register `--shared`.
- `codeveloce-mcp call <tool> key=value…` runs one tool through the shared daemon from a shell, script or git hook; `call` alone lists the tools, `--json` prints structured content, exit status 1 on a tool error.
- `codeveloce-mcp shared status|stop` lists and stops shared daemons.
- npm packaging (`npm/`): per-platform binary packages plus a launcher package, built from the goreleaser binaries; the release workflow publishes them when an `NPM_TOKEN` secret is set. Not published yet.
- `follow_definition` follows a call through getters, wrappers, aliases and re-exports to the implementation body; `resolve_imports` writes the imports a file needs in one call.
- `rename_symbol` also rewrites the old name where it appears in comments and string literals of the files the language server edited (doc examples, test titles such as `describe('mergePath')`), and reports them as `mentions`. Files the server did not edit, such as a same-named decoy, are left alone. On Hono with Claude Code the MCP rename went from 41 s to 20 s median because the agent no longer grepped and sed-edited the leftovers.
- `check_errors` without `paths` also checks every file that imports a changed file (TypeScript/JavaScript relative imports, Go packages, Python modules), tests included, so an interface change reports its broken implementers instead of "No errors" for the edited file alone.
- A call that lacks a required argument returns which ones and an example call instead of an engine message naming internal parameters.
- `describe_symbol` labels each member `method`, `getter`, `setter`, `field`, `field (function)` or `constructor`; fields listed like methods were answered as methods in two of three Claude Code runs.
- `docs/benchmarks/compare_claude.py`: Claude Code A/B harness on the Hono or Hugo tasks (`COMPARE_CORPUS`) (user settings, hooks, plugins and other MCP servers excluded), with an `mcp-warm` arm that attaches to an already-warm shared daemon.

### Fixed

- `search_symbols` (and `resolve_imports`, which uses it) could miss a TypeScript declaration and still report a complete, empty result: typescript-language-server runs navto with the most recently used open file, so after files of another tsconfig project were opened the declaring project was not searched. Each candidate file that declares the name is now made the most recently used one before its query, and the answers are merged. On Hono, `resolve_imports` with seven names missed a name in 3 of 4 calls before and 0 of 4 after.

### Changed

- **Renamed to codeveloce-mcp.** Module `github.com/tamutamu/codeveloce-mcp`, binary and npm package `codeveloce-mcp`, MCP server key `codeveloce`, workspace config `.codeveloce.yaml` (or `.yml`), environment variables `CODEVELOCE_*`, managed-server cache `~/.cache/codeveloce-mcp`. Rename an existing config file and re-run `setup --apply`; the old names are not read.
- README rewritten around the current twelve tools, shared daemon, CLI and the Claude Code measurement (`docs/benchmarks/claude-hono-2026-12-04.md`); older benchmark sections moved to `docs/benchmarks/history.md`.


### Added

- `setup claude|codex --apply` writes a marked usage block to the client's global instruction file (`~/.codex/AGENTS.md` or `$CODEX_HOME/AGENTS.md`, `~/.claude/CLAUDE.md`); `--no-guidance` skips it and `codeveloce-mcp guidance` prints it.
- `get_definition` also resolves the calls on the line when the passed name is not called there (`calls_on_line`).
- `describe_symbol` lists members in source order with their declaration line; overloads are collapsed.

### Changed

- The relation and rename tools are six: `search_symbols`, `get_definition`, `find_references`, `get_incoming_calls`, `find_implementations`, `rename_symbol` (four assist tools are listed under Added). Schemas are short; `rename_symbol` is annotated destructive. `rename_symbol`'s description says to call it with `apply=true` directly; `apply=false` previews.
- Relation tools always return matching lines; `relation_view`, `source_limit` and `max_lines` are no longer exposed. `find_references` returns one sorted `path:line: preview` list (numeric line order, one entry per line, tests and aliased imports included).
- `get_definition` needs only `path` and `name`; a missing or wrong `line` falls back to the declaration line of `name` in that file, ignoring comment lines.
- Readable mode: empty results say what to check (e.g. `No declaration found…`, `No callers found…`); results hit by a warm-up limit carry an `Incomplete: …` line; errors are `Error (CODE): message` plus `Next: …`, with LSP stack traces stripped.
- `search_symbols` without a language searches every configured project language (Go, Python, TypeScript), including monorepo subprojects. It skips TypeScript servers nested under another TypeScript root and servers whose root has no file mentioning the query. Readable lines are `path:line — symbol_path (kind)`.
- Absolute paths inside the workspace are accepted and normalized to workspace-relative.
- `get_incoming_calls` headings are the call site, `path:line:col — Caller (kind)`, with `+N more calls in this caller`. A nested TypeScript/Python helper is reported as its enclosing method, `via nested <name>`.
- Candidate-file warm-up is cached per query and invalidated when any source file changes. Read tools continue past warm-up limits (40000 files / 512 MiB / 512 matching files) and mark the result incomplete; `rename_symbol` still fails closed.

### Added

- Four tools for everyday edits (catalog now ten tools, about 5.2 KB):
  - `describe_symbol(path, name)`: hover signature/type/docs plus the members of the type.
  - `file_outline(path)`: declaration tree with line ranges.
  - `check_errors(paths?)`: errors and warnings for the given files or the git-changed files. Only diagnostics computed for the current content are returned: versioned publishes must match the sent version; for unversioned servers (tsserver), a publish after the change, or a quiet period with the last publish newer than the content.
  - `refactor(path, line?, action?)`: list code actions for a line/range or file-level source actions, and apply one. Command-based actions are applied by capturing `workspace/applyEdit` during `workspace/executeCommand`. Annotated destructive.
- `--prewarm` (default true): at startup, in the background, start one installed language server per language (TypeScript, Go, Python), the one owning the most source files, and load the tsconfig project for TypeScript. It never blocks the MCP handshake and never downloads; servers needing `--auto-install-lsp` provisioning are skipped. Disable with `--prewarm=false`.

### Removed

- Tools no longer in the public catalog: `get_document_symbols`, `list_workspace_symbols`, `get_hover`, `get_diagnostics` (superseded by `check_errors`), `get_type_definition`, `get_declaration`, `get_outgoing_calls`, `get_supertypes`, `get_subtypes`, `get_code_actions`, `apply_code_action` (superseded by `refactor`), `format_document`, `inspect_symbol`, `preview_rename`. Older entries below describe some of these tools.

### Coding-agent tool economy (2026-10-26)

- Extend `inspect_symbol` with `targets` for 1–8 exact semantic symbols, returning a bounded array of code views with explicit errors. Preserve the original single-target response.
- An experimental 11-tool read-only catalog (never shipped as a CLI flag) measured MCP catalog JSON **20,319 → 11,507 B (−43.4%)**; this does not establish a Codex token savings. Batching three symbol reads into one MCP request produced identical source and no significant warm-backend latency reduction.

### Editing context

- Add \`inspect_symbol(view=edit)\`: return precisely one semantically located source declaration with leading decorators and small, referenced current-module import/assignment context when present. Ordinary \`view=source|signature|location\` behavior stays intact; neither the whole file nor unrelated imports are dumped by default.
- Declare source limits and lexical dependency-selection limits explicitly. Preserve exact LSP target identity; reuse current workspace snapshot; no external dependency files are read without request.
- Test Python route decorators/multiline imports, module binding dependencies, TypeScript imports, scope isolation, UTF-8/bounds and real Go/Python/TypeScript LSP operations.
- Benchmark against the same pinned FastAPI tasks with independent acceptance tests. Smaller tool outputs do **not** guarantee lower model token use or faster coding.

### Evidence

- Verify the new output contracts on the pinned FastAPI template using real MCP requests: compact eight-symbol listing 1,649 B versus detailed 3,062 B (−46.1%); complete 14-location reference results remain consistent when actual source lines are requested.
- Complete a cautiously scoped two-task Codex A/B (four independently accepted coding runs) after usage quota reset. MCP-assisted runs used nine successful tools, completed both sample tasks faster, but consumed more input tokens. **Insufficient repetitions to establish a general benefit.**

### Design

- Start from **39 documented coding-agent actions**: map action to minimum evidence and authoritative provider. Leave grep, file edits, Git, test runners and decisions outside the MCP.
- Return compact symbol discovery results by default; `detail=full` retains original ranges. Return actual implementation text only for a requested symbol using `inspect_symbol(view=source)`.
- When a file and symbol path are known, call `inspect_symbol` directly without an unnecessary outline call.

### Added

- Introduce `inspect_symbol` with `view=source|signature|location`. An agent can request actual code, a bounded declaration header or only a range for the same semantic LSP target. Source is workspace-confined and truncation is explicitly reported.
- Add `relation_view=lines` to semantic definition/reference/declaration/implementation tools to return the exact source line with each LSP location on demand; location-only responses remain the default.

### Changed

- Update Claude/Codex instructions and the setup skill to select the smallest useful response for the coding task and avoid redundant full-file reads.

### Changed

- Return concise navigable `get_document_symbols` outlines by default; `detail=full` preserves the complete previous output including local variables and full ranges. Retain `symbol_id` for semantic follow-up. No extra public MCP tools.

### Evidence

- Measured 196,189 of 225,177 bytes (87%) of successful MCP tool text output in the 36-session Codex FastAPI study came from document-symbol dumps. On a fresh Pyright request the default output dropped from 9,800 to 611 bytes (93.8%); TypeScript from 4,733 to 731 bytes (84.6%). This is **not** a coding-agent productivity measurement.

### Fixed

- Position-based `find_references` and incoming hierarchy requests now reuse the LSP's read-only rename preparation to identify the symbol before bounded project warm-up, avoiding incomplete Python/TypeScript cross-file results on the first query.
- Extend real Pyright/TypeScript Language Server tests to ensure unopened file references are discovered for one-based path/line/column targets.

### Evidence

- Repeat direct-LSP measurements on the official FastAPI template, publishing both correctness gains and added first-reference latency without claiming a coding-agent productivity win.

## [0.11.0] - 2026-10-24

### Changed

- Replace the 26-tool aggregate MCP surface with **18 focused LSP primitives**; agents now choose individual semantic queries without mandatory workflows. This removes eight publicly exposed tools: `find_symbol`, `get_symbol_outline`, `get_symbol_context`, `get_semantic_slice`, `impact_analysis`, `verify_change`, `get_symbol`, and `onboard`.
- Delete the unused composite impact/slice/verification implementations and Git baseline/diff helper subsystem; preserve workspace-wide symbol listing, symbol-path and symbol-id targets, and LSP rename, formatting, code actions and diagnostics.
- Update Claude/Codex project instructions, MCP server instructions, setup skill, and current README to avoid unnecessary forced calls. Historic A/B benchmark data remain explicitly labeled as the old 26-tool version, not a measurement of this lean variant.

## [0.10.2] - 2026-10-24

### Added

- Add concise project-level `CLAUDE.md` and `AGENTS.md` guidance so coding agents select the MCP for meaningful multi-file work; an explicit integration setup can install a minimal policy without overwriting existing instructions.
- Repeat a complex refactoring A/B trial with the same project instructions in both groups, confirming real semantic-tool calls and recording independent quality gates without generalizing from a single run.

### Fixed

- Resolve `impact_analysis` source positions on reference use-sites to an exact in-workspace declaration via LSP definition, including nested struct fields; keep ambiguity explicit and avoid name-based guesses.
- Add real gopls, TypeScript Language Server and Pyright coverage for use-site impact alongside existing declaration behavior.
- Document complex coding-agent A/B trials, including the negative finding that agents did not invoke the optional MCP tools.

## [0.10.1] - 2026-10-24

### Added

- Extend existing `impact_analysis` with a bounded cross-file usage graph: combine LSP references with enclosing `documentSymbol`s to identify functions/tests using data symbols, then follow those functions' Call Hierarchy for indirect impact (Go, Python, TypeScript real-LSP tests); do not add public MCP tools or falsely mark partial searches as complete.
- Make `impact_analysis` handle LSP non-callable symbols (constants, variables, fields and types) by combining references and implementations without requiring Call Hierarchy; expose explicit `references_only`/`call_hierarchy` analysis mode and incomplete metadata where transitive callers are unavailable.
- Manage pinned language-server binaries in an isolated per-user versioned cache, with first-use installation, concurrent-install protection and absolute-path execution; no global LSP PATH registration, `npx` spawning or repeated `go run` on every request.
- Bundle a user-invoked `codeveloce-mcp-setup` skill in the Claude and Codex plugin packages, with checksummed release installers for Linux/macOS and Windows, MCP registration checks, and real LSP probes.
- Register Claude MCP instances at user scope when using `setup claude --apply`, so setup is not tied to one directory.
- Auto-detect supported language projects (including monorepos) and reuse installed LSPs without generating `.codeveloce.yaml` or installing per-language Claude Code plugins.
- Allow explicit `--auto-install-lsp` opt-in at MCP registration for pinned on-demand LSP packages via `npx`/`go run`; keep YAML overrides authoritative and startup download-free.
- Add an executable React/TypeScript + FastAPI/Python monorepo proof under `examples/react-fastapi-monorepo`, backed by real TypeScript Language Server and Pyright integration tests.
- Add evidence documentation that separates verified semantic capabilities from the still-unproven agent-level speed/accuracy hypothesis.
- Verify that per-LSP `env`, `settings`, and `initialization_options` are actually forwarded to the child language-server process and protocol messages.
- Make pathless symbol discovery fall back to a bounded per-LSP document-symbol traversal when `workspace/symbol` is unavailable before project indexing, and guide agents to avoid shell path discovery first.
- Add explicit LSP-backed editing: semantic rename with `prepareRename`/`rename`, whole-file and range formatting, code-action listing/resolution, and validated `WorkspaceEdit` application with preview-first writes.
- Refuse unsafe edit shapes: workspace escapes, symlink targets, overlapping edits, stale files, resource operations, and code actions that require unbounded `workspace/executeCommand`.
- Add bounded project warm-up for TypeScript/Python so unopened files participate in references, implementations, incoming calls, subtypes, impact analysis, aggregate context, and semantic rename without extra agent tool calls.
- Add `verify_change`, a read-only Semantic Change Guard that maps Git working-tree changes to LSP symbols, compares semantic impact with the actual diff, surfaces related tests, and returns PASS/WARNING/FAIL from structured findings. When current LSP errors exist, it compares them against an isolated bounded snapshot of the committed base so pre-existing diagnostics do not become false regressions; newly introduced diagnostics also include applicable LSP repair candidates that can be handed directly to `apply_code_action`.

### Changed

- Keep the full public MCP surface (now 26 tools with `verify_change`), order high-level semantic workflows before exact LSP primitives, and keep the serialized model-visible tool catalog within the 25 KiB budget (24,639 bytes).

### Fixed

- Isolate `PATH` completely in the missing-Go managed-LSP test; GitHub-hosted runners can include a Go binary under `/usr/bin`, which invalidated the previous test setup.
- Reuse symbol handles for unchanged declarations and bound the process-local symbol registry with LRU eviction, preventing unbounded growth during long agent sessions.
- Report `impact_analysis.meta.complete=false` whenever output caps or call fan-out limits truncate the semantic graph, rather than claiming full coverage.
- Correct MCP registry metadata to describe explicit semantic edits instead of incorrectly advertising the server as fully read-only.
- Confine pathless fallback discovery and project warm-up to the active workspace, including symlink-resolved LSP roots.
- Prime TypeScript project semantics after bounded warm-up so path-alias references and semantic rename include unopened consumer files instead of returning a partial local result.
- Fix diagnostic conversion to use workspace-relative paths, and probe pull diagnostics even when a server such as gopls implements `textDocument/diagnostic` without advertising `diagnosticProvider`.
- Exclude `.scratch` and the existing generated/cache directory set from Semantic Change Guard diff analysis so temporary build artifacts cannot swamp semantic verification.
- Advertise `textDocument.publishDiagnostics` so push-only servers such as TypeScript Language Server deliver diagnostics used by `get_diagnostics` and `verify_change`.
- Exclude `.local` tool state from workspace and Change Guard traversal so local connector/runtime files do not appear as source changes.

## [0.9.0] - 2026-09-25

### Added

- Add Codex plugin packaging metadata and MCP server-level usage instructions so compatible agents receive concise guidance toward `get_semantic_slice`, outlines, impact analysis, pagination, and incomplete-search handling.
- Advertise MCP tool safety annotations: navigation/analysis tools are read-only and closed-world, while `onboard` is explicitly marked as a configuration write.
- `doctor` now reports the exact running binary/version and warns when the `codeveloce-mcp` found on `PATH` is a different executable, making stale installations visible.

### Fixed

- Loading a workspace without configuration no longer creates `.codeveloce.yaml` implicitly or enables language servers; the `onboard` tool is the explicit way to configure them.
- Restrict onboarding to the running workspace root, reject escaping paths and symlinks, and protect configuration writes against accidental or symlink-target overwrites.
- Report `restart_required: true` after onboarding because a running server does not hot-reload its configuration.
- Document how to detect stale binaries on the MCP client's `PATH`.

## [0.8.0] - 2026-09-23

### Breaking changes

- Replace `get_semantic_slice.max_tokens` with `max_bytes`; clients must update arguments to use a serialized-JSON byte limit.
- `list_workspace_symbols` no longer accepts a name query: it now enumerates configured source symbols page by page. Use `search_symbols` for name-based searches, and follow `next_cursor` to continue listing.

### Added

- Restore `list_workspace_symbols` as a real, paginated, query-free enumeration of configured source files via per-document LSP symbols (including nested symbols).
- `codeveloce-mcp doctor` for configuration/executable checks and opt-in real-LSP probing; `setup claude|codex` for preview-first MCP registration.
- Real `gopls`, TypeScript Language Server, and Pyright integration tests in CI.
- Type-definition locations and reference-backed test-file candidates in `get_semantic_slice`.
- A real-`gopls` semantic-content integration test.

### Changed

- Remove the misleading `estimated_tokens` response field and `max_tokens` input; use an explicitly serialized-JSON `max_bytes` limit instead.
- Search all configured LSP instances in monorepos, exhaust up to 128 candidate files, and fail with `INCOMPLETE_SEARCH` rather than presenting partial searches as complete.
- Clarify source-code read-only behavior and the explicitly opt-in configuration writes from onboarding/setup.
- Pin TypeScript 6 for the TypeScript Language Server in CI and installation docs; the newer TypeScript 7 package does not provide its expected `tsserver.js`.

### Removed

- Remove `codeveloce-bench` and the unvalidated agent-evaluation harness; neither established real coding-task benefits. Keep focused real-LSP integration tests instead.
- Remove the obsolete Codex smoke-test script and its unused fixtures.


## [0.7.1] - 2026-09-12

### Fixed

- Require a non-empty query for `search_symbols` and `list_workspace_symbols` instead of sending an empty workspace-symbol query to the language server.

## [0.7.0] - 2026-09-12

### Added

- `get_semantic_slice`: a token-budgeted semantic context tool that returns root source, bounded callee source, compact callers, and implementations in one call.
- `cmd/codeveloce-bench`: a reproducible context-efficiency benchmark comparing separate navigation calls with the aggregate context tools.
- Automatic language inference for target-based tools from `symbol_id`, source-file extension, or configured LSP profiles for bare `symbol_path` lookups.

### Changed

- `get_symbol_context` gathers callers, callees, references, and implementations concurrently to reduce aggregate latency.
- Target-based MCP schemas no longer require `language` when it can be inferred safely.
- README positioning now focuses on token-efficient semantic context rather than being a generic LSP-to-MCP bridge.

## [0.6.0] - 2026-09-02

### Added

- MIT `LICENSE`.
- `CONTRIBUTING.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`, and this changelog.
- Issue and pull request templates.
- GoReleaser configuration and a release workflow that publishes prebuilt
  binaries for Linux, macOS, and Windows to GitHub Releases.
- `server.json` for the official Model Context Protocol registry.
- Claude Code plugin manifest under `.claude-plugin/`, so the server can be
  installed with `claude plugin install` instead of hand-editing MCP config.
- `get_hover`: the type a language server infers for an expression with no
  declaration of its own, such as a local variable assigned from a generic
  call — the one thing no other tool can answer.
- `symbol_path`, a human-readable identifier such as `UserService/createUser`
  built from a file's own document symbol tree. Every existing target-based
  tool (`get_definition`, `find_references`, `get_incoming_calls`, and so on)
  now accepts it alongside `symbol_id` and `path`+`line`+`column`.
- `find_symbol`: resolve a `symbol_path` directly, without a prior search call.
- `get_symbol_outline`: list a symbol's direct children, or a file's
  top-level symbols, without ever returning source text.
- `get_symbol_context`: a symbol's source, callers, callees, references, and
  implementations in a single call.
- `impact_analysis`: the blast radius of changing a symbol — direct and
  transitive callers, references, implementations, and the files they touch
  — under a fixed request/expansion/node/time budget so a highly-connected
  symbol degrades to a partial result instead of hanging.

### Changed

- Tool input schemas now advertise only the parameters each tool actually
  accepts, and every parameter carries a description.
- Positioning: from "a read-only, symbol-first MCP bridge for LSP" to
  competing on how few tool calls an agent needs to understand a codebase,
  rather than on how many LSP methods are exposed.

## [0.5.3] - 2026-08-16

### Fixed

- Resolve the correct session root directory without duplicate path joins.

## [0.5.2] - 2026-08-16

### Added

- Version is resolved dynamically from build info, so `go install`-ed binaries
  report a real version instead of `dev`.

## [0.5.1] - 2026-08-16

### Changed

- Simplified the `.codeveloce.yaml` schema: mapping keys are now the base
  directory, removing a level of nesting.

### Added

- `--version` flag.

## [0.2.0] - 2026-08-12

### Added

- YAML-based onboarding and monorepo profiles.
- `onboard` MCP tool, replacing the previous `init` CLI subcommand.

## [0.1.0] - 2026-08-09

### Added

- Language server configuration loaded from a workspace configuration file,
  with auto-generated defaults.

## [0.0.1] - 2026-07-31

### Added

- Initial release: a read-only, symbol-first MCP bridge over local LSP servers,
  exposing symbol search, definitions, references, implementations, type
  definitions, declarations, call hierarchy, type hierarchy, and diagnostics.

[Unreleased]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.22.0...HEAD
[0.22.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.21.2...v0.22.0
[0.21.2]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.21.1...v0.21.2
[0.21.1]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.21.0...v0.21.1
[0.21.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.20.0...v0.21.0
[0.20.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.19.0...v0.20.0
[0.19.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.18.1...v0.19.0
[0.18.1]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.18.0...v0.18.1
[0.18.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.17.0...v0.18.0
[0.17.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.16.0...v0.17.0
[0.16.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.15.1...v0.16.0
[0.15.1]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.15.0...v0.15.1
[0.15.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.14.0...v0.15.0
[0.14.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.13.1...v0.14.0
[0.13.1]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.13.0...v0.13.1
[0.13.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.12.2...v0.13.0
[0.12.2]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.12.1...v0.12.2
[0.12.1]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.12.0...v0.12.1
[0.12.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.10.2...v0.12.0
[0.8.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.7.1...v0.8.0
[0.7.1]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.6.0...v0.7.0
[0.6.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.5.3...v0.6.0
[0.5.3]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.5.2...v0.5.3
[0.5.2]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.5.1...v0.5.2
[0.5.1]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.2.0...v0.5.1
[0.2.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/tamutamu/codeveloce-mcp/compare/v0.0.3...v0.1.0
[0.0.1]: https://github.com/tamutamu/codeveloce-mcp/releases/tag/v0.0.1