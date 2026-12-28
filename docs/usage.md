# Using codeveloce-mcp

Details moved out of the README: output format, the shared daemon, command line, configuration, installation and client setup.

## Readable output

`find_references` shows a call that spans lines up to its closing parenthesis (at most 12 more lines, numbered). With at most six uses outside imports and test files, it also quotes the lines around each use (4 before, 6 after, numbered, never repeated) and the queried declaration itself when it is at most 60 lines. A complete list ends with what a text search of the project adds: the lines that spell the name without being uses (quoted when at most eight, otherwise counted) and the doc files naming it. `find_implementations` lists each implementing class's members with their lines; classes with identical members and lines are shown once. Claude Code loads every tool up front (`_meta` `anthropic/alwaysLoad`), so no ToolSearch turn precedes the first call.

`setup` and the plugin `.mcp.json` register `--result-format readable`: empty results say what to check, partial results carry an `Incomplete: …` line, errors are `Error (CODE): message` plus `Next: <what to do>` with stack traces stripped, and an applied rename quotes the lines it changed. `--result-format both` (the default) returns JSON text plus structured content.

## Detecting stale answers after edits

In a persistent MCP connection, `check_errors` also repeats the four most recent distinct eligible queries. For example, ask for the references to a function, add a call in a new file, then check the edit. Even when compilation succeeds you can see the added site.

```text
## check_errors — 0 error(s), 0 warning(s) in 1 file(s)
Context changed: find_references {"path":"api.go","symbol_path":"Price"} +use.go:3:14
  use.go:3:14 var Second = Price()
```

- `+` and `-` mark added and removed positions. `~` marks a changed answer at the same position. Up to five positions and one current source line are shown per query. A line move can produce both a removal and an addition.
- `find_references`, `get_definition` and `find_implementations` compare locations and matching line previews. `get_incoming_calls` compares call sites and caller names. `describe_symbol` and `follow_definition` compare the displayed answer. For changes to an implementation body, use `follow_definition` before the edit.
- Only complete, supported results enter the history. Truncated bodies and multi-target `calls_on_line` fallbacks are excluded. The server retains arguments, locations and hashes in memory. Each connection has separate history, even with `--shared`. Reconnecting starts over.
- Rechecks share a two-second context deadline. `Context unverified` indicates a failed, partial or timed-out recheck. A missing target is retired. Other failed rechecks keep the last complete answer for the next attempt. An unchanged answer adds no text. JSON clients receive updates in `context_updates`.
- `paths` scopes diagnostics. Rechecks can include earlier queries about other files. Set `refresh_context=false` on a check to skip rechecks without advancing the history.

The comparison runs when the client calls `check_errors`. It cannot observe what an agent learned through shell commands or file reads. A changed answer is a prompt to reassess the previous conclusion. It does not establish a regression. See the [MCP experiment](benchmarks/context-freshness.md).

## Shared daemon

With `--shared`, the stdio process the agent starts is a thin pipe to a background daemon keyed by workspace, binary and server flags. The first session spawns it; later MCP sessions attach to it and find the language servers already warm.

```sh
codeveloce-mcp shared status    # running daemons, their workspace and log file
codeveloce-mcp shared stop      # stop them all
```

- Sockets, locks and logs live in a private per-user directory (`$XDG_RUNTIME_DIR/codeveloce-mcp`, else `$TMPDIR/codeveloce-mcp-<uid>`, mode 0700; override with `CODEVELOCE_RUNTIME_DIR`).
- A rebuilt binary or different flags get a separate daemon; old ones exit after `--shared-idle` (default 15m) without clients.
- The daemon keeps the environment (for example `PATH`) of the session that started it.
- Shared mode needs unix sockets (Linux, macOS). Elsewhere, or if the daemon cannot start, the server runs in-process as before.

## Command line

| Command | Purpose |
| --- | --- |
| `codeveloce-mcp [flags]` | Run the MCP server on stdio. |
| `codeveloce-mcp shared status\|stop` | Inspect or stop shared daemons. |
| `codeveloce-mcp setup claude\|codex [--apply] [--auto-install-lsp] [--no-guidance]` | Register with the client (preview without `--apply`). |
| `codeveloce-mcp doctor --workspace . [--probe FILE]` | Show detected language servers; `--probe` really starts one. |
| `codeveloce-mcp guidance` | Print the agent usage block `setup` writes. |
| `codeveloce-mcp review [--base REF] [--format markdown\|github]` | List what a branch left unchanged when it changed what those places use. |

### Reviewing a branch or pull request

`review` runs the checks of `review_changes` on the commits since `--base` (plus uncommitted edits), without an agent. It lists new type errors in the changed files and their importers, and the callers, implementations and tests of every changed or removed declaration that the branch itself did not touch.

```sh
codeveloce-mcp review --base origin/main
```

On GitHub, add the action to a `pull_request` workflow, after the steps that install your dependencies (the language server resolves types from them):

```yaml
name: review
on: pull_request
permissions:
  contents: read
jobs:
  codeveloce:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      # - run: npm ci
      - uses: tamutamu/codeveloce-mcp@v0.22.0
        with:
          fail-on-error: false
```

Each unchanged use becomes a warning on its line (GitHub shows ten per step), and the job summary holds the whole list grouped by changed declaration. The action needs no token and posts no comments. The listed places are questions, not defects: they compile, and only a reader can tell whether they are still right. `fail-on-error: true` fails the step when the change adds a type error.

- **Base.** The default is the commit the pull request merges into. Set `base` for other events. A shallow checkout is enough.
- **Files without settings.** Type errors in TypeScript files that no `tsconfig.json` includes are listed as possible errors: they are not counted and do not fail the step.
- **Limits.** Go, TypeScript and Python. The first 24 changed declarations and 40 changed files are inspected; the summary says `Incomplete` when something was left out.
- **Untrusted code.** Language servers load the pull request's project files, and a TypeScript project can name plugins to load. Use `pull_request`, whose token is read-only for forks, not `pull_request_target`.

### Turn comparisons

Ask the agent to capture a turn before making edits. `visualize_changes` saves a snapshot of the selected workspace files in server memory. Include the planned names of new files. After editing, use the returned ID in the same MCP session.

```text
visualize_changes(paths=["src/parser.go", "src/parser_test.go"])
```

```text
visualize_changes(
  base="<snapshot ID>", output="turn-1.html", title="Reject empty paths",
  notes=[
    {"path":"src/parser.go","side":"before","line":18,"title":"Original behavior","text":"An empty path reached the file loader."},
    {"path":"src/parser.go","line":20,"title":"Decision","text":"Validate at the boundary so the caller gets a field-specific error."}
  ]
)
```

The agent selects and summarizes decisions from the conversation. Each note attaches to a one-based line in a changed file, defaulting to the after side. Left and right arrows follow the supplied note order. Select a file to browse the diff or expand unchanged lines. The report includes the full text on both sides.

Capture a fresh snapshot at the start of each turn. MCP does not signal turn boundaries. The comparison includes any concurrent edits to selected files. The server keeps the latest 16 snapshots across connections, restricted to their originating session. Reconnecting or restarting requires a new snapshot. For a Git baseline use `visualize_changes(base="HEAD", paths=["src/parser.go"], output="head.html")`. This includes older uncommitted edits. Both modes require Git on PATH. Only HEAD mode needs a repository.

Limits are 40 paths, 256 KiB per UTF-8 file, 2 MiB per side, 50,000 combined lines in changed files and 100 notes. Use a new workspace-relative HTML path in an existing directory.

### HTML reports

The MCP tool `visualize_code` creates standalone interactive HTML in the workspace. Choose a view and source path, and specify a new .html file in an existing directory. Symbol views also require `symbol_path`.

| View | Report |
| --- | --- |
| `overview` | One HTML file with calls, data flow and impact for a Go function plus workspace package architecture. Each tab retains its selection, search and zoom. Drag the divider to resize details or use **Details** to hide the panel. |
| `architecture` | Go package import graph under the selected directory (use `.` for the workspace root). Toggle external packages to see dependencies beyond the selected scope. |
| `call_graph` | Multi-level incoming and outgoing LSP call hierarchy. Select `depth` from 1–5 (default 2). Requires a language server with call hierarchy support. |
| `data_flow` | Go SSA value dependencies inside one resolved function, showing parameters, operations, call operands and returned values. |
| `impact` | Direct semantic references grouped into files, including tests. |
| `callers`, `references`, `implementations`, `outline` | Searchable semantic result reports. |

```text
visualize_code(view="overview", path="src/a.go", symbol_path="Parse", output="overview.html")
visualize_code(view="architecture", path=".", output="architecture.html")
visualize_code(view="call_graph", path="src/a.go", symbol_path="Parse", output="calls.html", depth=2)
visualize_code(view="data_flow", path="src/a.go", symbol_path="Parse", output="flow.html")
visualize_code(view="impact", path="src/a.go", symbol_path="Parse", output="impact.html")
```

Select a source-backed symbol to read code inside the graph. When calls fall outside the initial 12 lines, the graph keeps their source lines visible and folds the gaps. Click a folded range to show or hide it. **Upstream & downstream** expands code for all visible ancestors and descendants of the selection within the captured graph. It starts off. Follow an underlined call to its target, use the left arrow to return, or select a line number to open the full source. **Code** toggles inline excerpts and **Details** opens the connections panel. Follow the source and call-site links to the embedded file viewer, where the exact line is highlighted. The viewer links back to related graph nodes and can open the original workspace file. Source snapshots are limited to 256 KiB per file and 2 MiB per report; larger files retain an original-file link and any available preview. Use **Play flow** to animate outgoing relationships from the selected node, including successive levels. The Calls tab initially follows one caller path to the target, preferring `main` and otherwise a deepest caller. With no callers it shows up to four direct workspace callees, or just the target if there are more. Use **+** and **−** beside a call to show or hide its branch. Go calls to fmt, log and log/slog stay in the code in this mode. **All calls** shows the captured graph, with an **External** switch for library nodes. The report also requests direct calls from upstream functions within the same graph limits. Branches use the offline snapshot and cannot fetch missing calls.

Deep call graphs widen the space between columns as more connections cross them. Scroll horizontally or drag the canvas background to follow calls. **Fit** zooms out and **Reset** restores the starting view. Animations follow static analysis results and do not represent execution order or timing. The SSA graph shows explicit operands within one function and does not follow callee bodies or resolve memory aliases. Go package loading uses locally available dependencies without downloading modules.

Graphs are bounded to 150 nodes and 600 edges. Partial results and language-server errors are labeled in the report. Existing files are never overwritten, reports work offline and may contain local source code.

### Server options

| Option | Default | Description |
| --- | --- | --- |
| `--workspace` | current directory | Workspace root |
| `--result-format` | `both` | `both`, `text` or `readable` (agent-oriented text; registered by `setup`) |
| `--shared` | `false` | Share warm language servers through the per-workspace daemon (registered by `setup`) |
| `--shared-idle` | `15m` | Stop the daemon after this long without clients |
| `--prewarm` | `true` | Start one installed server per language and load the TypeScript project in the background; never downloads |
| `--auto-install-lsp` | `false` | Install pinned language servers into a private cache on first use (needs Node.js/npm or Go) |
| `--request-timeout` | `15s` (`180s` managed) | Timeout per LSP request |
| `--diagnostics-wait` | `2s` | Wait for push diagnostics |
| `--max-results` | `500` | Maximum results per tool |
| `--log-level` | `info` | `debug`, `info`, `warn`, `error` |
| `--version` | | Print the version |

## Design boundaries

- **No index, no embeddings, no network service.** Answers come live from local language servers; code never leaves the machine.
- **Bounded project warm-up.** tsserver and Pyright only see opened files, so files that mention the target are opened under limits (40000 files, 512 MiB, 512 matching files), cached per query and invalidated on change. Past a limit, read tools return what they found marked `Incomplete`; `rename_symbol` fails instead. Pyright additionally analyses the whole workspace in the background after start (up to 3000 source files) until the first edit reaches it, and again after a minute without requests; warm, a member's references take a fraction of a second instead of several.
- **The agent decides.** Tools return facts for one question; they do not impose a workflow or synthesize opinions.

See [SECURITY.md](../SECURITY.md) for the write and confinement model.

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

Once the **codeveloce-mcp plugin** is installed, run the bundled setup skill directly in the agent. It checks the host, installs an official checksummed binary if needed, inspects existing MCP registrations before changing anything, auto-detects the workspace, and probes real language servers. No manual setup commands or per-language Claude Code plugins are required.

- **Claude Code:** `/codeveloce-mcp-setup` (full name `/codeveloce-mcp:codeveloce-mcp-setup`).
- **Codex:** `$codeveloce-mcp-setup` (Codex's skill invocation syntax, not a custom `/` command).

**The skill must be installed before it can be invoked.** The plugin includes it via `skills/codeveloce-mcp-setup/SKILL.md`; installing only the standalone MCP binary does not add an agent slash command. The skill's release installer uses official SHA-256-verified GitHub assets and never needs administrator rights. If you are developing from an unpublished local checkout, the skill can build the local binary with Go instead. Client registration or plugin startup may require restarting the agent session; the skill will report that status rather than falsely claiming connection.

The packaged `.mcp.json` already enables managed LSP provisioning for plugin users. Every detected language server is installed under the private versioned cache and launched by an absolute path, without requiring an LSP executable on PATH. Third-party packages are fetched only when that language is first used. See [Security](../SECURITY.md) for this behavior. CLI-only users can still choose the explicit `--auto-install-lsp` flag shown below.

## Automatic LSP setup (no per-language plugins)

**Register `codeveloce-mcp` once with Claude Code or Codex.** You do not need
separate LSP plugins for each language. Without any `.codeveloce.yaml`, the MCP
automatically discovers Go, Python, TypeScript/JavaScript, HTML and CSS projects
(including monorepos). With `--prewarm` (default) it starts one installed
server per language in the background at startup; others start when an MCP
tool needs them. In the default no-download mode, the MCP uses LSPs installed on PATH;
managed mode instead uses its **own isolated versioned cache**. Detection does not modify workspace files or
install any packages.

For a **single opt-in that also downloads missing language servers**, run:

```sh
codeveloce-mcp setup claude --apply --auto-install-lsp
# or
codeveloce-mcp setup codex --apply --auto-install-lsp
```

Managed mode uses **pinned packages** and installs them exactly once into the
user cache (`~/.cache/codeveloce-mcp/servers/` on Linux, or the platform's user
cache directory). The package installer uses `npm install` (Pyright,
TypeScript Language Server, HTML/CSS) or `go install` (gopls), but the actual
language server is subsequently started **directly by absolute path**, never
by searching PATH or invoking `npx` / `go run` again. No LSP global install and
no PATH modifications are necessary. Versions are isolated and shared across
workspaces. Override the cache location with the absolute-path environment
variable `CODEVELOCE_CACHE_DIR`.

The host needs Node.js and npm to install Node-based servers (and Node.js to
run them), or Go for the first gopls installation. The MCP does not install
those runtimes. Go must remain available for Go workspace analysis. First use may access the network; subsequent launches use the
managed cache, even when offline. No package installation occurs on startup or
when running `doctor` without `--probe`. Without `--auto-install-lsp`, missing
LSP executables are reported rather than downloaded.

An existing `.codeveloce.yaml` (or `.codeveloce.yml`) always wins over discovery
and the managed defaults. For custom language servers, project-specific settings
or unusual layouts, create `.codeveloce.yaml` yourself; CLI `setup` and `doctor` handle client registration and diagnostics. **Ordinary projects need
no YAML and no restart after detection.**

### Inspect without installing

```sh
codeveloce-mcp doctor --workspace .
codeveloce-mcp doctor --workspace . --auto-install-lsp
# --probe is optional: it really starts the LSP (and may download in managed mode).
codeveloce-mcp doctor --workspace . --auto-install-lsp --probe frontend/src/main.ts
```

### Configuration Format

`.codeveloce.yaml` maps workspace relative paths (e.g. `.` for root, `apps/frontend`, `apps/backend`) to language server profiles and custom options:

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
to every [release](https://github.com/tamutamu/codeveloce-mcp/releases).
Download the archive for your platform, extract it, and place `codeveloce-mcp`
on your `PATH`.

With Go 1.26 or later installed:

```sh
go install github.com/tamutamu/codeveloce-mcp/cmd/codeveloce-mcp@latest
```

To build from a checkout of this repository:

```sh
go build -o codeveloce-mcp ./cmd/codeveloce-mcp
```

Place the resulting executable on the MCP client's `PATH`, or specify its absolute path as the configured `command`.

**Verify the binary your client will launch:** run `command -v codeveloce-mcp` (Windows: `where.exe codeveloce-mcp`), then `codeveloce-mcp --version`. If a version is older than the release you installed, update `PATH` or register the new binary by absolute path with `codeveloce-mcp setup claude|codex --apply` (remove any existing registration first; setup refuses to overwrite it). Restart the client after replacing a running binary. A fresh Git checkout does not upgrade a previously installed executable automatically.

## One-command setup and diagnostics

Install the binary and use the clients' own MCP registration commands without manually editing JSON or TOML:

```sh
codeveloce-mcp doctor --workspace .
codeveloce-mcp doctor --workspace . --probe internal/tools/engine.go
codeveloce-mcp setup claude           # preview only
codeveloce-mcp setup claude --apply    # explicitly register; no downloads
codeveloce-mcp setup codex --apply
codeveloce-mcp setup claude --apply --auto-install-lsp  # permit first-use downloads
codeveloce-mcp setup codex --apply --auto-install-lsp
```

`doctor` reports auto-discovered or explicitly configured LSPs, the running binary/version, and missing executables. It never writes configuration and only attempts a first-use package download if **both** `--auto-install-lsp` and `--probe` are supplied. `setup` defaults to preview, does not download software, and refuses to overwrite existing registrations. `--apply` registers the MCP using the selected client's CLI. To change an existing MCP registration to managed mode, remove it using that client's CLI before registering again.

`--apply` also adds a short usage block, between `<!-- codeveloce:begin -->` and `<!-- codeveloce:end -->` markers, to the client's global instruction file: `~/.codex/AGENTS.md` (or `$CODEX_HOME/AGENTS.md`) for Codex and `~/.claude/CLAUDE.md` for Claude Code. It maps each kind of question to its tool. Codex shows the model only the first ~247 characters of the MCP's own instructions, and in the A/B below the agent skipped the MCP in most sessions without this block. Rerunning setup replaces the block in place; `--no-guidance` skips it, and `codeveloce-mcp guidance` prints it for a manual install.

## Codex configuration

### Codex plugin package

The repository is directly installable as a Codex local plugin marketplace. The plugin starts an exact version of the npm package through `npx`, so it needs Node.js but no separate binary:

```sh
codex plugin marketplace add tamutamu/codeveloce-mcp
codex plugin add codeveloce-mcp@codeveloce-mcp
```

The package uses `.codex-plugin/plugin.json` plus the root `.mcp.json`; the existing `.claude-plugin/marketplace.json` is also recognized by current Codex plugin tooling as a compatible repository marketplace. Start a new Codex session after installing or updating the plugin so the MCP tool list and server instructions are reloaded.

For direct MCP registration instead of the plugin package, add the following to `~/.codex/config.toml`. `command` may be a name on `PATH` or an absolute path to the built executable. `--workspace` is optional and defaults to the process current working directory.

```toml
[mcp_servers.codeveloce]
command = "codeveloce-mcp"
```

In Codex, call the particular LSP tool that answers your question: `search_symbols` to find the file declaring a name, `get_definition` for the declaration a call runs, `find_references` for every use, `get_incoming_calls` for callers, and `rename_symbol` for an LSP-calculated rename. The MCP infers the language from the file path. `setup codex` also adds `--result-format readable`; add `args = ["--result-format", "readable"]` to get the same output with a manual registration.

## Claude Code configuration

With the binary on your `PATH`, add it as a project or user MCP server:

```sh
claude mcp add codeveloce -- codeveloce-mcp
```

Or add this configuration directly:

```json
{
  "mcpServers": {
    "codeveloce": {
      "command": "codeveloce-mcp"
    }
  }
}
```

`codeveloce-mcp setup claude --apply` registers the same command with `--result-format readable`.

This repository is also a Claude Code plugin (`.claude-plugin/plugin.json`), so
it can be installed from a marketplace pointing at this repository instead of
hand-editing MCP config:

```sh
claude plugin marketplace add tamutamu/codeveloce-mcp
claude plugin install codeveloce-mcp@codeveloce-mcp
```

The plugin starts an exact version of the npm package through `npx`, so it needs Node.js but no separate binary. The first start downloads the package. It also includes the `/codeveloce-mcp-setup` skill, which verifies the language servers from inside the agent (`$codeveloce-mcp-setup` in Codex). A server registered with `setup --apply` starts faster, because it runs a local copy instead of `npx`; use one or the other, not both.


## LSP-backed editing

`codeveloce-mcp` never guesses text replacements for semantic edits. `rename_symbol` asks the configured language server for a cross-file `WorkspaceEdit` and, with `apply=true`, writes it. The applied rename's response quotes the rewritten lines (up to 40), the lines still spelling the old name that the server did not resolve to the symbol, and the documentation lines (`.md`, `.mdx`, `.rst`, `.txt`, `.adoc`) that still spell it (up to 8, with the count), which it does not edit. It also carries the `check_errors` report for the edited files: diagnostics a rename cannot cause (not on a rewritten line and not naming the symbol) are counted rather than listed, and files with other diagnostics are checked again with the content the rename replaced, so errors they already had are counted, not listed. When the new name was spelled in none of the edited files (for a member: not in its declaring file and not as `.name` elsewhere), the rename cannot collide there and no check runs; the report says none is needed. `refactor` applies the `WorkspaceEdit` of the chosen code action; when the action is a server command, the edits the server sends back through `workspace/applyEdit` during that command are collected and written the same way.

Before any write, every edit is validated: paths must stay inside the running workspace, targets must be regular non-symlink files, ranges must be valid and non-overlapping, and LSP resource operations such as create/delete/rename-file are rejected. All target files are rechecked for staleness before the first write.

## Verification

`go test ./... && go test -race ./... && go vet ./...` must pass; CI also runs integration tests against real gopls, typescript-language-server and Pyright, and the mixed-language [`examples/react-fastapi-monorepo`](../examples/react-fastapi-monorepo/) fixture.

## Reviewing and migrating Go code

- `check_errors()` without paths checks the changed files and the files importing them. A TypeScript importer is checked only when a name it imports changed its type (the changed declarations' signatures are compared with HEAD); the report counts the importers it left out. Default, namespace and dynamic imports always count as affected.
- In one MCP session, ask for references, callers, implementations, a definition, symbol details or a followed definition. A later `check_errors` can report changes to earlier answers, even with zero diagnostics. Use `refresh_context=false` to skip refreshing on a call. A missing or incomplete answer is not proof that a caller disappeared.
- `rename_symbol(path="billing/total.go", symbol_path="Total", new_name="InvoiceTotal", uses_only=true, apply=true)` redirects active Go references including test uses and function values. Both exported package functions must exist in that file. The server checks bindings and diagnostics in memory before applying. Check remaining references and run behavior tests. Build constraints can hide uses. Preview with `apply=false` if desired.
- `review_changes()` compares staged, unstaged and untracked Go, TypeScript and Python changes with Git HEAD. Declarations whose lines changed (from the server's document symbols and the diff), and declarations the change removed, are followed to their uses, implementations and tests; uses the diff already edited and import lines are left out. New errors come first, then unchanged uses, then tests. Removed declarations are resolved while the server briefly sees the committed content of the changed files (imports of a deleted TypeScript or Python file may not resolve to that content, so its importers can appear as new errors instead of uses). It does not run tests. Review candidates need human judgment. Check incomplete results and ambiguous moved lines before drawing conclusions.
