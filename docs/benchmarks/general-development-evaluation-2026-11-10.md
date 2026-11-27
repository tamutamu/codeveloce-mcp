# General-development evaluation — 2026-11-10

## Scope

Move beyond a rename-only benchmark: verify semantic navigation, class
structure, type information, real compiler diagnostics, current code context,
multi-file edits and ordinary code-fix/test workflows. All 20 MCP tools remain
available. The agent is not required to make an arbitrary LSP call.

## Implemented

- `get_diagnostics` supports `relation_view=locations|lines|source`.
  `source` returns each LSP error/warning and its enclosing function or class,
  within the existing `source_limit` and `max_lines` budgets, **without removing
  diagnostic locations**. The diagnostic `source` (provider) is kept distinct
  from `source_code` (actual code).
- When a diagnostic has no enclosing LSP declaration, the tool includes the
  exact matching source line when possible and marks `source_unavailable`.
- Readable `get_document_symbols(include_source=true)` retains the entire
  nested LSP method/member outline, including when attached class code is
  truncated. `detail=full` uses actual LSP selection ranges, not invented
  line zero or column zero.
- Readable `get_hover` presents inferred types, signatures and documentation
  as genuine Markdown, not JSON-escaped text.
- MCP descriptions were made shorter while retaining explicit use cases and
  source parameters. The tool catalog stays under existing size-test limits,
  rather than increasing those limits.
- Instructions for Codex and Claude Code, README and the new
  `docs/general-development.md` describe normal tool selection and response
  contracts. No forced LSP-use quota.

## Actual LSP integration tests

| Language | Server | Checked |
| --- | --- | --- |
| Python | Pyright | Return-type diagnostic and actual enclosing method body in one MCP call; line-only and position-only modes; module-level errors without an enclosing declaration; errors disappear after on-disk correction |
| Go | gopls | Compiler type mismatch with the exact containing function body |
| TypeScript | typescript-language-server | Type mismatch and enclosing method body; full class/interface outline including member positions despite truncated source; readable hover reports inferred type; diagnostics disappear after an external source correction |

Evidence:
- `internal/tools/diagnostic_context_real_test.go`
- `internal/mcpserver/general_development_response_test.go`
- `internal/mcpserver/readable_hover_test.go`
- `.scratch/verify_general_dev_final_20261110.py`
- `.scratch/verify_general_dev_typescript_final_20261110.py`

The integration fixtures are independent of production data; real language
server processes, not fake semantic responses, were used.

## Independent Codex A/B: ordinary debugging

On the same isolated `git archive HEAD` source tree, two realistic faults
were injected: a wrong Go type in the engine constructor and an invalid
boolean/string rename-apply result. Codex was asked to diagnose and fix both,
with tests and vet; no LSP tool use was mandated.

| | Codex only | Codex with MCP available |
| --- | ---: | ---: |
| Elapsed | 81.90 s | 83.84 s |
| LSP MCP calls | 0 | 0 |
| Two defects corrected | Yes | Yes |
| Independent `go test ./...` and `go vet ./...` | Pass | Pass |
| Changed files | 2 | 2 |

This shows a coding task where ordinary compiler/test feedback was sufficient:
the connected agent did not add unnecessary LSP calls. It **does not**
demonstrate a speedup in ordinary bug fixing. No artificial LSP preference
was imposed on the baseline or the MCP arm.

Evidence:
- `.scratch/agent_general_bugfix_ab_20261110.py`
- `.scratch/agent-general-bugfix-ab-20261110/independent-grade.json`

Earlier rename-specific A/B runs showed improvements, but those do not
generalize automatically to every coding workflow. An earlier FastAPI feature
addition also passed independent acceptance checks in both arms without using
LSP, reinforcing that tool choice should depend on what semantic evidence is
actually necessary.

## Quality gates / installation — passed

- `go test ./...`: PASS (all Go packages).
- `go test -race ./internal/tools ./internal/mcpserver`: PASS.
- `go vet ./...`: PASS.
- `git diff --check`: PASS.
- Built and installed the current executable to
  `/home/tamutamu/.local/share/mise/installs/go/1.26.4/bin/simple-lsp-mcp`.
  A pre-change copy is retained as
  `simple-lsp-mcp.backup-20261110-pre-general-development`.
- **After installation**, direct MCP verification passed against the real
  Pyright, gopls and typescript-language-server processes. It includes type
  diagnostics + enclosing source, file/member outline, inferred-type Markdown
  hover, and no stale diagnostics after a TypeScript source change.
- **After installation**, the existing semantic rename behavior also passed:
  13 files and 51 edits, readable compact result 891 bytes, explicit full
  and legacy text each 5,793 bytes; all same edits/paths. No tool removed.
- The ordinary Go defect-fix A/B also passed independent tests/vet/gofmt
  for both agents; neither used an LSP MCP tool in that task.

Installed-machine evidence:
`.scratch/verify_installed_general_dev_20261110.py`,
`.scratch/verify_installed_general_dev_typescript_20261110.py`,
`.scratch/eval_general_dev_rename_compat_20261110.py`,
`.scratch/general-dev-rename-smoke-20261110/summary.json`.

The legacy session-local `symbol_id` registry remains for compatibility;
no new persistent or independently indexed symbol identity was introduced.
The existing uncommitted working tree was preserved; nothing was committed
or pushed. Long-running MCP connections need to reconnect to use the new
installed executable.
