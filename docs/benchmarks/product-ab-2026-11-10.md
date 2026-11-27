# Product-level Codex vs Codex+simple-lsp A/B evaluation

## Experimental protocol

- The same frozen source snapshot, task prompt, Codex model gpt-5.6-sol, reasoning effort low, execution rights and independent grader were used for both arms. The only added capability was the simple-lsp MCP server (full/readable).
- All changes were performed in disposable git-committed worktrees under .scratch. The original repository was not edited by either agent.
- Each task is scheduled twice, reversing A/B order. Only results with both arms completed and individually passing the same independent tests are eligible for speed comparisons.
- Tool usage was natural; no LSP call quota. Ordinary rg, compilers, and test runners remained available in both arms. Cases with zero MCP calls must not be attributed to LSP.
- Elapsed work time includes normal task execution; a fresh server starts per isolated trial. This means it is NOT a pure long-lived warm-LSP latency benchmark. No startup-only numbers are used to claim an LSP benefit.
- Synthetic, seeded regressions sit inside a real Go repo and a large FastAPI full-stack codebase; they are not evidence of production defect incidence.

## Per-trial results

| Task | Repeat | Codex alone (s) | Codex + MCP (s) | A correct | B correct | MCP calls | Noncached input A/B |
| --- | ---: | ---: | ---: | --- | --- | ---: | ---: |
| T33 | 1 | 27.4 | 24.5 | pass | pass | 0 | 27164 / 22572 |
| T33 | 2 | 28.1 | 30.0 | pass | pass | 0 | 21548 / 23575 |
| T34 | 1 | 18.8 | 16.9 | pass | pass | 0 | 8455 / 7671 |
| T34 | 2 | 16.0 | 21.3 | pass | pass | 0 | 9530 / 9472 |
| T35 | 1 | 57.4 | 59.4 | pass | pass | 0 | 19354 / 19420 |
| T35 | 2 | 60.0 | 67.0 | pass | pass | 0 | 13369 / 15161 |
| T36 | 1 | 82.2 | 72.6 | pass | pass | 0 | 19027 / 17608 |
| T36 | 2 | 68.5 | 67.5 | pass | pass | 0 | 15402 / 18397 |
| T37 | 1 | 24.0 | 24.1 | pass | pass | 0 | 4177 / 4198 |
| T37 | 2 | 25.0 | 25.5 | pass | pass | 0 | 4280 / 4337 |
| T38 | 1 | 39.5 | 57.1 | pass | pass | 0 | 17616 / 36658 |
| T38 | 2 | 48.1 | 40.8 | pass | pass | 0 | 17867 / 17543 |
| T39 | 1 | 109.9 | 70.4 | pass | pass | 0 | 14060 / 17972 |
| T39 | 2 | 67.7 | 60.7 | pass | pass | 0 | 8307 / 12330 |
| T40 | 1 | 39.5 | 37.8 | pass | pass | 0 | 10719 / 11449 |
| T40 | 2 | 48.2 | 53.6 | pass | pass | 0 | 7522 / 7459 |
| T41 | 1 | 44.4 | 41.2 | pass | pass | 0 | 7860 / 6120 |
| T41 | 2 | 36.3 | 34.4 | pass | pass | 0 | 6806 / 5989 |
| T42 | 1 | 42.7 | 41.0 | pass | pass | 0 | 11775 / 6068 |
| T42 | 2 | 37.9 | 41.0 | pass | pass | 0 | 7293 / 11928 |
| T43 | 1 | 118.2 | 110.8 | pass | pass | 0 | 11602 / 37986 |
| T43 | 2 | 3.3 | 21.3 | fail | fail | 0 | 0 / 6976 |
| T44 | 1 | 3.4 | 3.3 | fail | fail | 0 | 0 / 0 |
| T44 | 2 | 3.0 | 3.1 | fail | fail | 0 | 0 / 0 |
| T45 | 1 | 3.2 | 3.7 | fail | fail | 0 | 0 / 0 |
| T45 | 2 | 3.0 | 3.0 | fail | fail | 0 | 0 / 0 |
| T46 | 1 | 3.2 | 3.0 | fail | fail | 0 | 0 / 0 |
| T46 | 2 | 2.9 | 2.9 | fail | fail | 0 | 0 / 0 |
| T47 | 1 | 2.7 | 3.1 | fail | fail | 0 | 0 / 0 |
| T47 | 2 | 3.0 | 3.0 | fail | fail | 0 | 0 / 0 |

## Scope and interpretation

- Attempted arms: **60/60** (15 cases × 2 repetitions × 2 arms). This is not a count of accepted runs.
- Independently accepted arms: **42/60**.
- Comparable trials with both independent graders passing: **21**.
- Eligible paired trials with at least one MCP call: **0**. MCP presence alone is not MCP use.
- **No tested pair demonstrates a semantic-LSP productivity effect:** there were zero successful MCP tool calls in the MCP arms. Any elapsed-time differences reflect the overall runs, not measured semantic tool use.
- A sequence of later failed attempts terminated with Codex `usageLimitExceeded` in agent event traces; these are execution failures, not failed code fixes and not eligible comparisons.
- Observed paired time difference across eligible cases: median **+3.9%** (positive = MCP faster), range **-44.6% to +35.9%**. This is not a causal estimate of the semantic LSP effect.

## Evidence and quality gates

- Trial artifacts: .scratch/product-ab-evaluation-frozen-20261110/T*-rep*/. Each includes identical source seed hashes, agent event JSONL traces, per-arm results, independent checks and a frozen git diff.
- Machine-readable input manifest: .scratch/product-ab-evaluation-frozen-20261110/manifest.json.
- Traces include code reads, command executions, actual MCP calls, edits and token accounting, preserving both favorable and unfavorable results.
- One task must not be declared verified just because its Codex response claims success: the independent grader must pass. Read-only analysis tasks are judged against named facts rather than source edits.

**Incomplete:** This report is a snapshot of observed trials. Missing arms or failed graders are not treated as successes; the release gate remains closed until the required evidence exists.
