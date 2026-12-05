# Hono plain-prompt A/B (22 November 2026)

Codex CLI 0.171.0, model `gpt-6-luna`, reasoning effort `max`, Hono at `75ff8e3`.
Each task ran 3 laps × 2 arms. The only difference between the arms is whether
codeveloce is registered (`--result-format readable`, default `--prewarm`).
Prompts are ordinary Japanese developer requests with no tool names
(`docs/benchmarks/hono_tasks.py`, `_PLAIN`). Numbers are medians over 3 laps.
Raw output (`session-hono-plain-v3/`) was deleted on 27 November 2026; the numbers below are the record.

## Grading

- List answers (callers, implementers, references) are graded against
  `docs/benchmarks/hono_oracle.py`, which builds the answer from the TypeScript
  compiler API over `tsconfig.spec.json`. Earlier Hono runs built the expected
  answer from codeveloce's own output; that answer key failed baseline answers
  for qualified-vs-unqualified names, test references and a class expression.
  It is no longer used. Unqualified and qualified method names both pass when
  the short name is unique.
- Edit tasks are graded by tests: the repository tests plus a hidden test the
  agent never sees, and `tsc -p tsconfig.build.json` for the interface task.
  Every new task was checked to fail on the planted tree and pass with a
  reference fix.
- One `session-hono-plain-v2` run was aborted. Its oracle missed classes that
  implement `Router` through an interface extending an aliased `Router`, and
  the MCP build had the per-session prime bug described below. Those results
  are not reported.

## Results

| Task | What the prompt asks | Correct (base / MCP) | Time | Input tokens | MCP calls per lap |
| --- | --- | ---: | ---: | ---: | --- |
| plain-rename | rename `mergePath` (same-named decoy elsewhere) | 3/3 / 3/3 | 67s → 31s (−54%) | 177k → 93k (−47%) | 1,1,2 |
| plain-refs | list every use incl. aliased imports | 3/3 / 3/3 | 30s → 22s (−27%) | 72k → 54k (−25%) | 1,1,1 |
| plain-impl | list every implementer of `Router` (18, 12 via aliased interfaces) | 3/3 / 3/3 | 65s → 53s (−18%) | 218k → 125k (−43%) | 1,0,1 |
| plain-def | which declaration a re-exported call runs | 3/3 / 3/3 | 25s → 23s (−8%) | 104k → 94k (−10%) | 2,1,1 |
| plain-callers | list callers of `mergePath` | 3/3 / 3/3 | 40s → 39s (−1%) | 96k → 128k (+33%) | 1,1,0 |
| plain-symptom | fix a bug from a symptom only (`a+b+c` query) | 3/3 / 3/3 | 36s → 38s (+6%) | 164k → 139k (−16%) | 0,0,0 |
| plain-iface | add `size()` to `Router` and every implementer | 3/3 / 3/3 | 145s → 155s (+7%) | 310k → 375k (+21%) | 0,0,1 |
| plain-contract | change a return contract and update aliased callers | 3/3 / 3/3 | 50s → 61s (+23%) | 170k → 170k (0%) | 0,0,0 |

All 48 sessions were correct. Two needed a retry: baseline impl lap 1, and MCP
impl lap 3. In the MCP retry, `find_implementations` returned all 18 classes,
but the first answer listed only the six routers.

## Reading the numbers

- The MCP wins where the work is the semantic question itself: rename,
  references through aliases, and implementers. There MCP took one call and
  used fewer tokens.
- In plain-symptom and plain-contract the MCP arm made no MCP call at all, so
  their differences (+6%, +23%) are run-to-run noise. Expect differences of
  about ±20% between identical arms at n=3.
- In plain-iface the agent relied on `tsc` errors to find the remaining
  implementers, and used `find_implementations` once in three laps. The
  compiler is a complete oracle for that task, so the possible saving is about
  one type-check round.
- Cold start: the first MCP call of a task took 0.5–1.4 s for definition,
  callers and implementers, and about 4–7 s for references and rename. Those
  two warm test files and prime the target file's project.

## Fixes made during this run

- Per-document project prime (`internal/tools/warm.go`). With `--prewarm`
  priming `src/compose.ts`, `find_references` on `src/utils/url.ts` skipped its
  own prime. tsserver then answered from a partly loaded project with only the
  test-file uses, and the result was labelled complete (aborted v2 run, lap 1).
  The prime is now tracked per (session, document).
- Oracle: follow `implements X` where `X` is an interface extending the
  target.

## Tried and reverted: "Implementers to list or update"

To get `find_implementations` used for the interface edit, the
server-instruction phrase `Implementers: find_implementations` was changed to
`Implementers to list or update: find_implementations` (246 characters, still
inside Codex's preview). Only the MCP arm was rerun, 3 laps each
(`session-hono-plain-v4`):

| Task | v3 MCP | v4 MCP | MCP calls per lap (v4) |
| --- | ---: | ---: | --- |
| plain-iface | 155s / 375k | 183s / 499k | 0,0,0 |
| plain-impl | 53s / 125k | 56s / 192k | 1,1,0 |

The agent still finished the interface edit from `tsc` errors and never called
the MCP. The change was reverted. The instruction string is the measured v3
text.

## Not changed, and why

- `get_incoming_calls` still says "Tests and other uses are in find_references".
  In v3 the callers task never called both tools, so the duplicate-call concern
  from earlier runs did not reproduce.
- Rename guidance: the docs now match the tool description, which says to call
  `rename_symbol(apply=true)` directly. In v3, rename took one call in every lap.
