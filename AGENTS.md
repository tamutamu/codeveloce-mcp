## Agent skills

### Issue tracker

Issues and specs are tracked as local Markdown under `.scratch/`. See `docs/agents/issue-tracker.md`.

### Triage labels

Uses the default five canonical triage labels. See `docs/agents/triage-labels.md`.

### Domain docs

Uses a single-context layout. See `docs/agents/domain.md`.

### LSP bridge — request the information you actually need

**When debugging, use LSP to narrow evidence, not just for renames.** Establish a failing test or compiler error first. Then use `get_definition` for the resolved declaration, `find_references` or `get_incoming_calls` for impact and callers, and `find_implementations` for interface implementers including embedding. The LSP does not infer business expectations; tests remain the oracle. See `.agents/skills/diagnosing-bugs/SKILL.md` for the diagnosis workflow.

Use `codeveloce` for semantic questions where text matching is insufficient: exact definitions, references, callers, implementations and rename. Use `rg` for literal strings. **Do not invoke an LSP tool merely to meet a usage quota.** When the user already named the file/function, start with that exact target rather than a repository-wide `rg`; a broad search is justified only when the location is unknown.

The MCP exposes fourteen tools: `search_symbols`, `get_definition`, `find_references`, `get_incoming_calls`, `find_implementations`, `rename_symbol`, `describe_symbol`, `file_outline`, `check_errors`, `refactor`, `follow_definition`, `resolve_imports`, `edit_uses`, `review_changes`.

- Find the file declaring an exact identifier: `search_symbols(query=...)`. It searches every configured project language. `include_source=true` returns the body only when exactly one declaration matches.
- Resolve what a call runs: `get_definition(path, name)`. `line` is optional; if it is missing or wrong, the declaration line of `name` in that file is used.
- Every use, tests and aliased imports included: `find_references(path, symbol_path)`, one sorted `path:line: preview` list.
- Callers before changing a declaration: `get_incoming_calls(path, symbol_path)` (Go methods as `Type.Method`). Each heading is the call site.
- Interface implementers: `find_implementations(path, symbol_path)`.
- Cross-file rename: `rename_symbol(symbol_path, new_name, path, apply=true)`, then verify the diff and run tests. `apply=false` only previews.
- Signature, type, docs and members of a name (library types too): `describe_symbol(path, name)`.
- Declarations of a file with line ranges, before reading it: `file_outline(path)`.
- The same mechanical edit at every use (add an argument, change a call): `edit_uses(path, symbol_path, find, replace)` with an RE2 `find` matched on each use's line through its call; preview first, then `apply=true`. To add a member to every implementer of an interface: `edit_uses(path, symbol_path, insert=...)`. It lists sites `find` did not match and returns the errors after applying, so edit those by hand and skip a separate `check_errors`.
- Before running tests, `review_changes()` compares the diff with HEAD (Go, TypeScript, Python) and reports new errors and the unchanged uses, implementations and tests of edited or removed declarations. For Go package functions declared together, `rename_symbol(..., uses_only=true, apply=true)` redirects uses and preserves both declarations.
- After editing: `check_errors()` (git-changed files) or `check_errors(paths=[...])`. It is faster than a full build but does not replace tests.
- Missing imports, implement interface, organize imports, extract: `refactor(path, line)` lists actions, `refactor(path, line, action=N)` applies one; omit `line` for file-level actions.

The relation tools always return the matching source line for each location; there are no source-body options. Pass a workspace-relative `path` (absolute paths inside the workspace are accepted) separately from `symbol_path` (a symbol name within that file, never a filename).

In readable mode an empty result says what to check, an `Incomplete: …` line marks a partial result, and errors are `Error (CODE): message` plus `Next: …`. Follow the `Next:` step instead of retrying the same call.

**If a response already contains the needed lines, do not reread them with `sed` or rerun the same symbol discovery.** Run real tests after editing; LSP navigation is not a substitute for tests. If the database/test service is missing, report that check as blocked instead of repeatedly retrying it.
