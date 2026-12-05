# Hono A/B, ten-tool build (27 November 2026)

Codex CLI 0.171.0, model `gpt-6-luna`, reasoning effort `max`, Hono at `75ff8e3`.
Eight ordinary Japanese requests (`docs/benchmarks/hono_tasks.py`, `_PLAIN`),
3 laps × 2 arms, 48 sessions. The only difference between the arms is whether
codeveloce is registered (`--result-format readable`, default `--prewarm`).
Numbers are medians over 3 laps.

## Method

- Each session is a fresh Codex app-server on its own workspace. No warmup
  turn (`--no-warmup`): the MCP prewarms its language servers on its own, so
  the first counted call includes any remaining cold start.
- A wrong answer gets "not correct yet" up to three attempts; time and tokens
  of every attempt are added.
- List answers are graded by `hono_oracle.py` (TypeScript compiler API), edit
  tasks by the repository tests, a hidden test and `tsc` where relevant.
- The MCP arm used one pinned binary of the ten-tool build with the v3
  server-instruction prefix (see "Instruction regression" below). The baseline
  arm does not depend on the binary.

## Results

| Task | Correct (base / MCP) | Time | Input tokens | MCP calls per lap | Tools used |
| --- | ---: | ---: | ---: | --- | --- |
| plain-rename | 3/3 / 3/3 | 72s → 53s (−26%) | 145k → 113k (−22%) | 2,2,2 | `rename_symbol`, `check_errors` |
| plain-callers | 3/3 / 3/3 | 48s → 35s (−26%) | 93k → 79k (−16%) | 1,1,1 | `get_incoming_calls` |
| plain-impl | 3/3 / 3/3 | 66s → 60s (−10%) | 184k → 153k (−17%) | 1,0,1 | `find_implementations` |
| plain-refs | 3/3 / 3/3 | 33s → 30s (−7%) | 68k → 54k (−21%) | 1,1,0 | `find_references` |
| plain-def (after fix) | 3/3 / 3/3 | 26s → 24s (−5%) | 74k → 56k (−24%) | 0,1,1 | `get_definition` |
| plain-iface | 3/3 / 3/3 | 184s → 170s (−8%) | 483k → 415k (−14%) | 0,0,0 | — |
| plain-contract | 3/3 / 3/3 | 58s → 63s (+9%) | 163k → 204k (+25%) | 0,0,0 | — |
| plain-symptom | 3/3 / 3/3 | 38s → 37s (−3%) | 161k → 124k (−23%) | 0,0,0 | — |

All 48 sessions were correct. Retries: baseline impl ×1 (missed the 12
classes implementing `Router` through aliased interfaces), MCP callers ×1 and
MCP def ×1 in the first run, none after the fix (below).

## Reading the numbers

- Rename and callers are the clear wins: the MCP was used in every lap and both
  time and tokens dropped by about a quarter. In rename the agent now verifies
  with `check_errors` instead of running `tsc`.
- Implementers and references: lower tokens in every comparison, smaller time
  gains; the agent skipped the MCP in one lap of each.
- Definition is a loss. In lap 1 the agent passed the assigned field
  `_basePath` instead of the called function; `get_definition` returned the
  field and its readable text said "This is the declaration the call runs.
  Answer with this path and line", so the first answer was wrong (first run:
  26s → 32s, +24%; 74k → 122k tokens, +65%). Fixed: when `name` is on the
  line but not called there, `get_definition` also resolves the calls on that
  line (`calls_on_line`, at most three) and lists them first ("_basePath is not
  called on this line. The calls on this line run these declarations…").
  The MCP arm of plain-def was rerun with that build (3 laps,
  `~/.local/share/codeveloce-ab/def-fix/`): all correct on the first attempt;
  in lap 2 and 3 the agent again passed `_basePath` and answered from the
  listed `joinBase()` declaration with one call. The table shows the rerun.
- iface, contract and symptom never called the MCP, including the new
  `refactor` and `describe_symbol`. Their differences are run-to-run noise
  (identical arms differ by about ±20% at n=3).

## Failures inspected

- MCP def, lap 1, attempt 1: see above (misleading readable text for a
  non-call name).
- MCP callers, lap 3, attempt 1: `get_incoming_calls` listed the recursive
  caller `mergePath`; the agent dropped it from the answer.
- Baseline impl, lap 3, attempt 1: `rg` search missed the aliased-interface
  implementers.

## Instruction regression found during this run

The first MCP arm of this run used a shorter ten-tool server instruction
("Rename: rename_symbol. Callers: get_incoming_calls. Uses: find_references.
…"). With it the agent called the MCP twice in 24 sessions. A diagnostic on
plain-refs (2 laps each) separated the two changes made at the same time:

| Condition | MCP calls |
| --- | --- |
| new instruction text, with warmup | 0, 0 |
| v3 instruction text, no warmup | 1, 1 |

The instruction now starts with the v3 text verbatim (228 characters, inside
Codex's ~247-character preview) and lists the four new tools after it;
`TestSimpleServerInstructions` enforces the prefix. The rejected MCP-arm rows
are kept in `sessions-mcp-rejected/`.

## Harness changes in this run

- `--no-warmup` and `--jobs N` in `compare_session.py`.
- Each workspace is deleted after its session (the agent's diff is kept as
  `final.diff`): every workspace hard-links the corpus `node_modules`, and
  ext4's 65000-link limit stopped the TypeORM corpus. TypeORM was not rerun.

Raw output: `~/.local/share/codeveloce-ab/official-2026-11-27b/` (`hono.log`,
`hono-mcp-rerun.log`, `hono/sessions`, `hono/logs`).
