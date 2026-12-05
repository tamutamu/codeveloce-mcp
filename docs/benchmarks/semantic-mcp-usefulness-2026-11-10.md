# Semantic MCP response usefulness — 2026-11-10

## Goal

Measure whether an agent can retrieve **more distinct, relevant implementation
code in one semantic tool call** rather than seeing repeated copies of the
same calling function or being forced into further searches. Do not treat an
arbitrary LSP-call quota or a simple output-byte reduction as useful.

## Live gopls comparison

Fixture: Go module with `target`, twelve callsites inside `repeated`,
and one callsite inside a different function `separate`. Real gopls, exact
`find_references` of `target` with `include_declaration=true`,
`relation_view=source`, `source_limit=3`, `limit=100`.

| Metric | Previous installed MCP | Revised MCP |
| --- | ---: | ---: |
| Semantic locations (declaration + uses) | 14 | 14 |
| Code-body slots requested | 3 | 3 |
| **Distinct implementation bodies returned** | **2** | **3** |
| Second caller's implementation included | No | **Yes** |
| Locations with source_omitted | 11 | **0** |
| Positions referring to an already shown body | Not identified | **11** |
| Structured JSON response | 2,652 B | 3,222 B |
| Readable agent response | 1,480 B | 1,838 B |

The revised response has **50% more distinct implementation context** using
the same `source_limit` value. It is larger because the formerly missing
implementation is now supplied; a smaller response would not be a useful
success measure here. All 14 semantic positions are retained. Duplicate
source bodies use `source_reused` with a pointer to the source shown earlier
in the SAME response, and no persistent symbol-ID index is introduced.

A production caller that needs the complete set of distinct enclosing
functions can increase `source_limit` while keeping all positions in the
response. The maximum line count per body remains controlled by `max_lines`.

## Other agent-facing improvements

- `get_diagnostics` now displays the exact error line even when gopls/Pyright
  cannot identify a containing declaration (e.g. module-level syntax errors).
  Previously `source_unavailable` prevented the fallback line from appearing
  in readable output.
- Both Claude Code and Codex's `codeveloce-mcp setup` now register
  `--tool-profile full --result-format readable` so agents see actual
  unescaped implementation code in the same way. Structured JSON output
  remains available as an explicit setting.
- The MCP tool descriptions and instructions explain the distinct-body
  source budget and clarify the path/symbol_path distinction.
- The README now describes the current 20-tool surface and removes old
  mandatory-LSP guidance. Historical A/B evaluations remain labeled as
  evaluating old configurations.

## Validation and limits

- A real-gopls integration regression verifies all 14 semantic reference
  locations and the exact 2-body/3-body budget behavior.
- Independent MCP JSON-RPC runs against previous/current binaries:
  `.scratch/eval_semantic_distinct_budget_20261110.py` and
  `.scratch/semantic-distinct-budget-eval-20261110/metrics.json`.
- Unit tests verify readable `source_reused` pointers and that an unscoped
  diagnostic includes the matching line.
- `go test ./...` and `go test -race ./internal/tools ./internal/mcpserver`
  pass. All 20 tools remain exposed.
- **This directly demonstrates better usable semantic context, not an
  automatically faster coding agent.** A general agent productivity claim
  requires multiple independent real development tasks and tests.

No CI workflow or CI configuration was edited for this work.

## Installed-binary acceptance

The current build was installed to
`/home/tamutamu/.local/share/mise/installs/go/1.26.4/bin/codeveloce-mcp`
after independent local tests. The previous executable is backed up in the
same directory with suffix
`.backup-20261110-before-distinct-source`.

The installed executable was **re-run against real gopls**, comparing its
responses with the saved previous executable: exactly 14 semantic positions,
three distinct source bodies with the same source_limit=3, no omitted bodies,
and eleven explicit source-reuse links. The previous executable returned only
two distinct source bodies and omitted the second caller. The installed
executable's Claude Code and Codex setup previews both expose full/readable
mode. Evidence: `.scratch/verify_installed_semantic_budget_20261110.py` and
`.scratch/semantic-distinct-budget-installed-20261110/metrics.json`.

The code is installed for local use; publishing a GitHub release/tag was **not**
performed here.

