# Using simple-lsp for everyday software development

simple-lsp is a thin MCP adapter to real language servers. It exposes six
tools. It does not decide what code to change or substitute for
application tests. The coding agent decides what evidence it needs and asks for
that scope.

| Development activity | LSP tool | Call |
| --- | --- | --- |
| Locate the file declaring an exact identifier | `search_symbols` | `query="TaskService"`; searches every configured project language. `include_source=true` adds the body only when exactly one declaration matches |
| Resolve what a call refers to | `get_definition` | `path`, `name`; `line` is optional (a missing or wrong line falls back to the declaration line of `name` in that file) |
| Find every use, tests included | `find_references` | `path`, `symbol_path`; returns one sorted `path:line: preview` list |
| Find callers before changing a declaration | `get_incoming_calls` | `path`, `symbol_path` (Go methods as `Type.Method`); each heading is the call site |
| Find interface implementers | `find_implementations` | `path`, `symbol_path`; includes embedding and aliases that `rg` cannot see |
| Rename a symbol across files | `rename_symbol` | `symbol_path`, `new_name`, `path`, `apply=true`; verify the diff and run tests after |
| Verify the system's behavior | Standard CLI/test runner | Run real unit/integration/E2E tests and relevant static checks |

## Go compile errors and behavioral regressions

Use a test or compiler error as the feedback signal, then request the semantic evidence that answers the next question.

1. **Type error:** `go test ./...` exposes a concrete file/line. Ask `get_definition(path, name)` when you need to resolve the mismatched declaration. Use `find_references` / `get_incoming_calls` for impact.
2. **Behavioral bug that compiles:** A failing assertion provides the expected behavior. If the function name is known but its file is not, `search_symbols(query="RenameSymbol")` avoids a broad text search. Use `get_incoming_calls` or `find_references` to follow actual callers when the calling path is unclear.

Fix one cause, rerun the targeted reproducer, and finish with the appropriate full test suite and static checks. LSP resolves Go semantics but cannot determine the intended runtime contract; tests remain the oracle.

## Information volume

The relation tools always return the matching source line for each location.
There is no option to attach enclosing function bodies; read the file when the
returned line is not enough.

In readable mode (`--result-format readable`, registered by `setup`):

- An empty result says what to check, for example `No declaration found…` or
  `No callers found…`. Act on that hint rather than treating the empty list as
  the answer.
- If a warm-up limit was hit, the result is partial and carries an
  `Incomplete: …` line. Use `rg` to cover the rest.
- Errors are `Error (CODE): message` plus `Next: <what to do>`.
