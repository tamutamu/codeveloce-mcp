# Claude Code on Hono and Hugo, with and without codeveloce-mcp (4 December 2026)

## Setup

- Claude Code 2.1.330, `claude -p --model claude-sonnet-5-5`, `--dangerously-skip-permissions`.
- Both arms: `--setting-sources project --strict-mcp-config`, so the user's CLAUDE.md, hooks, plugins and other MCP servers are excluded (checked with a probe session). The workspace `CLAUDE.md` holds the same three work rules in both arms.
- MCP arms add the codeveloce server and the usage block `setup --apply` writes (`--append-system-prompt`, as it would be read from `~/.claude/CLAUDE.md`).
- Corpus: [Hono](https://github.com/honojs/hono) `75ff8e3`, a fresh clone per session. Thirteen `hono-plain-*` tasks from `hono_tasks.py`: ordinary Japanese requests that name no tool and no answer. List answers are graded against the TypeScript compiler (`hono_oracle.py`), edits by tests and `tsc`.
- A wrong answer is sent back on the same session up to three times; time and cost are summed over attempts.
- Arms:
  - `baseline`: Claude Code alone.
  - `mcp`: the MCP started cold with the session (fresh clone, no daemon).
  - `mcp-warm`: `--shared`, attached to a daemon that already loaded the project, as a second session in a repository the user works in would find it. The warm-up call is not counted.
- Harness: `docs/benchmarks/compare_claude.py`. Raw CSVs, traces and grades: `~/.local/share/codeveloce-ab/claude-v{1,2,3,4}`.

## Run 1: baseline vs cold MCP (interleaved, 3 laps)

All 78 sessions passed. Median time:

| Task | baseline | mcp (cold) |
| --- | ---: | ---: |
| Add a method to an interface and every implementer | 93.7s | 47.0s |
| List callers | 16.6s | 11.5s |
| Add missing imports | 34.1s | 26.0s |
| File outline | 11.6s | 8.6s |
| Rename with a same-named decoy | 22.8s | 40.8s |
| List every use | 11.4s | 18.0s |
| Change a return contract | 29.0s | 39.6s |
| Find the declaration a call runs | 11.9s | 14.7s |

Two causes were found in the traces:

1. **Cold start.** In `refs`, 9 of 15 seconds were tool time: tsserver loading the project on the first call. This is what the shared daemon removes.
2. **Rename leftovers.** The LSP rename does not touch doc comments (`* mergePath('/api')`) or test titles (`describe('mergePath')`). The agent grepped, sed-edited them and reran the tests. `rename_symbol` now rewrites those mentions inside the files the server edited (never in files it did not edit, such as the decoy). Rerun: 41 / 44 / 32 s became 20 / 17 / 22 s.

## Run 3: baseline vs warm MCP (interleaved, 3 laps)

An earlier warm run made after run 1 also sped up tasks that never called the MCP, so arms are now always interleaved. All 78 sessions passed. Medians:

| Task | Time | Cost | First-attempt pass |
| --- | ---: | ---: | --- |
| List every implementer of an interface | 17.8s → 6.4s (−64%) | −32% | 2/3 → 3/3 |
| Find the declaration a call runs | 13.3s → 8.5s (−36%) | −12% | |
| List callers | 11.0s → 8.1s (−26%) | −24% | 2/3 → 3/3 |
| Rename with a same-named decoy | 17.9s → 13.5s (−25%) | ±0 | |
| Add a method to an interface and every implementer | 42.4s → 32.8s (−23%) | −7% | |
| File outline | 9.4s → 7.6s (−19%) | ±0 | |
| List every use | 8.7s → 8.1s (−7%) | ±0 | |
| Members of a type | 10.6s → 17.8s (+68%) | +138% | 3/3 → 1/3 |
| Change a return contract (MCP not called) | 23.9s → 31.8s (+33%) | +21% | |

`describe_symbol` listed fields and methods alike, and the agent answered fields (`raw`, `path`, …) as methods in two of three runs. Members are now labelled `method`, `getter`, `setter`, `field`, `field (function)` or `constructor`.

Other changes made from these traces:

- A call missing a required argument (Claude Code can call a deferred MCP tool before loading its schema) now gets the list of missing parameters and an example call.
- `check_errors` without paths also checks the files that import the changed ones, so an interface change reports its broken implementers instead of "No errors" for the edited file. It is not faster than `tsc` on Hono (1.9 s warm vs 2.1 s); the gain is coverage, including test files that `tsconfig.build.json` excludes.

## Run 4: final build (interleaved, 3 laps)

Build with mention rewriting, member kinds, missing-argument errors and `check_errors` dependents; baseline and `mcp-warm` alternate. Medians:

| Task | Time | Cost | First-attempt pass |
| --- | ---: | ---: | --- |
| List callers | 20.6s → 8.4s (−59%) | −64% | 1/3 → 3/3 |
| List every implementer of an interface | 12.3s → 6.7s (−46%) | −31% | 3/3 → 3/3 |
| Find the declaration a call runs | 12.9s → 8.4s (−35%) | −14% | 2/3 (one run never passed) → 3/3 |
| File outline | 9.0s → 7.6s (−16%) | ±0 | |
| Change a return contract | 27.4s → 23.7s (−14%) | ±0 | |
| Fix a decode bug from a symptom | 21.5s → 18.6s (−13%) | −7% | 2/3 → 3/3 |
| Add a method to an interface and every implementer | 39.1s → 36.2s (−7%) | +12% | |
| Fix a query bug from a symptom | 14.8s → 13.8s (−7%) | +9% | |
| List every use | 8.4s → 7.7s (−8%) | ±0 | 2/3 → 3/3 |
| Rename with a same-named decoy | 14.0s → 13.3s (−5%) | −3% | |
| Members of a type | 9.3s → 9.1s (−2%) | +12% | 3/3 → 3/3 |
| Add missing imports | 21.3s → 22.5s (+6%) | +11% | 3/3 → 2/3 |
| Find declarations by name | 7.2s → 8.9s (+24%) | +11% | |

Totals over the 39 sessions per arm: **823 s → 589 s (−28%)**, **$3.23 → $2.66 (−18%)**, first-attempt pass **34/39 → 38/39**, final pass **38/39 → 39/39**. The baseline run that never passed answered `hono-plain-def` with a same-named helper three times.

The `imports` retry came from a `search_symbols` bug, not the agent: `resolve_imports` reported `deleteCookie` as "not exported" although `src/helper/cookie/index.ts` exports it. typescript-language-server runs tsserver's navto with the most recently used open file, so a search that had just opened files of another tsconfig project could miss a declaration and still report a complete, empty result. On Hono, after a `find_references` warm-up, `resolve_imports` with seven names missed one or two names in 3 of 4 calls. `workspace/symbol` now first makes each candidate file that declares the name the most recently used one (a hover), one query per such file, and merges the answers: 0 of 4 calls missed a name. This fix landed after run 4.

`search` (+24%) and the two symptom tasks never called the MCP, so their differences are run-to-run variation plus the cost of the extra instructions; `iface` and `imports` used it once or twice without a time gain.

## Run 5: search fix check on Hono (interleaved, 3 laps)

After the `search_symbols` fix: `imports` 22.3s → 22.1s with every MCP run correct on the first attempt (it had one retry in run 4), `def` 12.3s → 8.5s (−31%, as in run 4). `search` 6.9s → 9.6s never called the MCP in either arm; both arms answered with `rg`, and the MCP runs took one extra `rg` round.

## Run 6: Hugo, a Go repository (interleaved, 2 laps)

Same harness with `COMPARE_CORPUS=hugo`: [Hugo](https://github.com/gohugoio/hugo) `6abdaca`, eleven English tasks from `compare_mcp.py` (graded by hidden tests, `go build` and expected answers), gopls, `mcp-warm` arm. 2 laps per arm. Medians:

| Task | Time | Cost | First-attempt pass |
| --- | ---: | ---: | --- |
| List every type implementing an interface (`Permalinker`) | 72.7s → 13.5s (−81%) | −76% | 1/2 → 2/2 |
| List the direct callers of a method (`Paths.Lang`) | 92.4s → 24.2s (−74%) | −79% | 1/2 (one run never passed) → 2/2 |
| List every call of a generic method (`Partition.GetOrCreate`) | 33.7s → 14.2s (−58%) | −59% | 1/2 → 2/2 |
| Which method a call runs (`s.Lang()`) | 25.2s → 11.5s (−54%) | −40% | |
| Rename a generic type's method, not same-named ones | 516.7s → 346.0s (−33%) | −37% | |
| Rename a function, not same-named methods | 79.0s → 79.6s | +12% | |
| Static type of a variable | 12.4s → 13.9s | +8% | |
| Fix compile errors | 35.2s → 37.9s | +6% | |
| Fix a failing test / find a word-count bug | 73.7s → 75.1s, 28.5s → 27.6s | ±0 to −18% | |
| Add a method to an interface and its implementers | 53.5s → 20.2s | ±0 | MCP not called |

Totals over 22 sessions per arm: **2046 s → 1328 s (−35%)**, **$2.30 → $1.27 (−45%)**, first-attempt pass **19/22 → 22/22**, final pass **21/22 → 22/22**. The interface-method row never called the MCP, so its difference is not credited to it. Raw data: `~/.local/share/codeveloce-ab/claude-hugo-v1`.

## Run 7: Hugo with the 0.13 build (interleaved, 2 laps, 2026-12-09)

Same eleven tasks as run 6 with the build that adds pull-diagnostic `check_errors`. Totals over 22 sessions per arm: **1237 s → 896 s (−28%)**, **$2.25 → $1.35 (−40%)**, first-attempt pass **20/22 → 22/22**. Medians: callers 57.1 s → 16.0 s ($0.38 → $0.07), implementers 29.8 s → 10.2 s, declaration 18.3 s → 7.5 s, references 19.1 s → 9.7 s. `rename-method` stayed at about 250 s in both arms because its prompt says "`go vet -printf=false ./...` must pass" and the agent ran exactly that (210-330 s). Raw data: `~/.local/share/codeveloce-ab/claude-hugo-v2`.

## Run 8: repository-wide renames without a named command (3 laps, 2026-12-10)

`rename-method-plain` (26 calls in 13 files) and `rename-logger-plain` (51 calls in 31 files, two behind `//go:build withdeploy`) ask for the rename and "make sure everything still compiles, tests included", graded by the same `go vet`. Traces of earlier builds showed three problems, fixed before this run:

1. `check_errors` re-sent every file, so gopls re-type-checked the package and its importers once per file, and it stopped at 50 files (`Incomplete`). It now pulls diagnostics in parallel without opening files: 230 files went from 50 checked in 7.6 s to all in 25 s, and 467 files take 9-15 s.
2. `check_errors` checked only files with the import line, missing 7 of 26 broken calls made through fields of another file's type. Every file of an importing package is now checked.
3. gopls does not load files behind build tags: the rename left them behind and `check_errors` reported false errors for them, after which the agent ran `go vet -tags withdeploy ./...` (270-390 s). The rename now rewrites package-level uses there, and `check_errors` skips and names those files.

| Task | Without MCP | With MCP |
| --- | ---: | ---: |
| `rename-method-plain` | 558 s, 547 s, 600 s (timeout) | 124 s, 105 s, 100 s |
| `rename-logger-plain` | 506 s, 600 s (timeout), 600 s (timeout) | 233 s, 142 s, 430 s |

Totals: **3412 s → 1133 s (−67%)**, $0.57 → $0.46, passed **3/6 → 6/6**; timeouts count as 600 s. Without the MCP the agent ran `go vet ./...` or `go build ./...` with `go test` over many packages; with it, `rename_symbol` then `check_errors`, then the tests of a few packages. Raw data: `~/.local/share/codeveloce-ab/claude-hugo-plain-v5`.

## Run 9: Hono with the 0.13 build (interleaved, 2 laps, 2026-12-10)

All 13 tasks, 26 sessions per arm: **818 s → 520 s (−36%)**, $1.90 → $1.72 (−9%), first-attempt pass **24/26 → 26/26**. The MCP was not called in `contract`, `decode`, `search` and `symptom`; two baseline runs there (`decode` 190 s, `symptom` 105 s) explain most of the total. Over the nine tasks that called it: **404 s → 353 s (−12%)**, **$1.40 → $1.19 (−15%)**, first-attempt **16/18 → 18/18**.

| Task (median) | Without MCP | With MCP |
| --- | ---: | ---: |
| implementers (`impl`) | 22.0 s | 9.1 s (−59%) |
| every use (`refs`) | 18.0 s | 10.6 s (−41%) |
| callers | 15.2 s | 11.1 s (−27%) |
| outline | 11.8 s | 9.1 s (−23%) |
| members (`describe`) | 11.5 s | 9.4 s (−18%) |
| add an interface method (`iface`) | 53.9 s | 44.9 s (−17%) |
| declaration (`def`) | 12.4 s | 12.3 s |
| imports | 36.1 s | 37.7 s (+5%) |
| rename | 20.9 s | 32.4 s (+55%) |

The rename slowed because `check_errors`, now called after it, listed four errors that predate the change (`Cannot find module 'mitata'` in `benchmarks/query-param`), and the agent spent a turn confirming they were unrelated. Raw data: `~/.local/share/codeveloce-ab/claude-hono-v6`.

## Run 10: Hono rename and contract with the 0.14 build (interleaved, 3 laps, 2026-12-10)

`check_errors` asks tsserver directly (`typescript.tsserverRequest` → `semanticDiagnosticsSync`) and skips importers in npm packages without installed dependencies.

| Task (median of 3) | Without MCP | With MCP | 0.13 with MCP |
| --- | ---: | ---: | ---: |
| rename | 21 s, $0.060 | 22 s, $0.060 | 32.4 s |
| contract | 28 s, $0.085 | 32 s, $0.098 | (MCP not called) |

`check_errors` after the rename answered in under a second with no errors (it listed the four `benchmarks/query-param` errors before); the remaining time is the agent's test runs, as in the baseline. In one `contract` run the agent's `sed` broke a `for` header in `linear-router/router.ts`; `check_errors` reported the 14 syntax errors and the agent fixed them before running tests (50 s). All 12 sessions passed on the first attempt. Raw data: `~/.local/share/codeveloce-ab/claude-hono-v7`.

## Run 11: three arms, with Claude Code's built-in LSP tool (0.14.0, 2 laps, 2026-12-11)

Arms: `baseline` (Claude Code alone), `lsp` (Claude Code's `LSP` tool with the official `typescript-lsp` / `gopls-lsp` plugin's server config, via `--plugin-dir`), `mcp-warm` (codeveloce-mcp 0.14.0, shared daemon started for the clone). Same tasks and graders as Runs 7 and 9; arms alternate order per lap. Setup and commands: [README](README.md).

| Corpus | Arm | Time (sum) | Cost (sum) | First try | Sessions that called the tool |
| --- | --- | ---: | ---: | ---: | ---: |
| Hono, 13 tasks × 2 | baseline | 539 s | $1.90 | 24/26 | – |
| | lsp | 622 s (+15%) | $2.30 (+21%) | 22/26 (one failed after 3 attempts) | 3/26 |
| | codeveloce-mcp | **476 s (−12%)** | **$1.71 (−10%)** | **26/26** | 19/26 |
| Hugo, 11 tasks × 2 | baseline | 1508 s | $2.04 | 20/22 | – |
| | lsp | 1441 s (−4%) | $1.82 (−11%) | 21/22 | 2/22 |
| | codeveloce-mcp | **1014 s (−33%)** | **$1.37 (−33%)** | **22/22** | 14/22 |

Per task (median of 2, seconds):

| Task | baseline | lsp | codeveloce-mcp |
| --- | ---: | ---: | ---: |
| Hono callers | 18.1 | 13.3 | 10.8 |
| Hono declaration | 14.7 | 13.1 | 8.0 |
| Hono describe a type | 13.0 | 30.3 | 9.1 |
| Hono implementers | 18.2 | 35.6 | 11.4 |
| Hono outline | 12.9 | 13.5 | 8.5 |
| Hugo callers | 47.7 | 47.5 | 24.5 |
| Hugo declaration | 32.0 | 18.4 | 7.0 |
| Hugo implementers | 35.5 | 28.2 | 10.3 |
| Hugo references | 28.8 | 27.4 | 11.2 |
| Hugo rename a method across 13 files | 442.6 | 437.5 | 284.7 |

- The agent called the built-in `LSP` tool in 5 of 48 sessions. In the rest the `lsp` arm worked like the baseline; its differences are run-to-run variation plus the slower sessions where it answered wrongly (Hono `impl` and `describe` each needed retries in both laps).
- Where the agent did call `LSP`, it got the bare server answer: on Hono `findReferences` before the project was loaded returned only the declaration.
- Hugo's method rename still takes 285 s with the MCP because the prompt requires `go vet -printf=false ./...` and the agent runs it after `check_errors` (Run 8 measures the same rename without that line: 105 s).

Raw data: `~/.local/share/codeveloce-ab/claude-hono-v8`, `~/.local/share/codeveloce-ab/claude-hugo-v8`.

## Run 12: FastAPI (Python), three arms (build after 0.14.0, 2 laps, 2026-12-11)

Five tasks in `fastapi_tasks.py` on FastAPI `db70c3c`: references to the class `SecurityBase` of `fastapi/security/base.py` (an unrelated class of the same name is in `fastapi/openapi/models.py`), callers of `HTTPBase.make_not_authenticated_error` (three other classes declare one), the declaration an `isinstance(…, SecurityBase)` refers to, renaming that class, and updating the calls of `create_model_field` after a parameter rename. Answer keys from `ast` (`fastapi_tasks.py --verify`).

| Arm | Time (sum) | Cost (sum) | First try | Sessions that called the tool |
| --- | ---: | ---: | ---: | ---: |
| baseline | 104 s | $0.54 | 10/10 | – |
| lsp | 113 s | $0.56 | 10/10 | 0/10 |
| codeveloce-mcp | 115 s | $0.56 | 10/10 | 4/10 |

No difference. Every task took 6–20 s and every arm answered right the first time: in these files a `grep -w` plus reading the hit lines is enough, and the agent used the MCP only for references (8.0 s against 9.7 s) and the rename (20.3 s against 13.7 s; it ran the tests and a confirming `grep` after `rename_symbol`, as the baseline did after `sed`). These tasks do not separate the arms; a Python corpus where text search misleads is still needed.

The first run of the `create_model_field` task failed in all three arms because the planted change left one `type_` in `fastapi/utils.py`; the task was fixed and that task rerun.

Raw data: `~/.local/share/codeveloce-ab/claude-fastapi-v1`.

## Run 13: FastAPI fields with common names (unreleased build, 4 laps, 2026-12-12)

Run 12 found no Python task where text search misleads. These three do: the fields `name`, `dependencies` and `path` of FastAPI's `Dependant` dataclass (`fastapi/dependencies/models.py`). `grep '\.name\b'` finds 120 lines in 37 files, 6 of them this field; `.dependencies` 61 lines, 12 of them; `.path` 63 lines, 6 of them (routes, routers, requests and fields all have one). Tasks: list the uses of `name`, list the uses of `dependencies`, rename `path` to `route_path` with six test files passing. Answer keys from `ast` (attribute access on a `*dependant*` variable, keywords of `Dependant(...)`), equal to Pyright's references; `fastapi_tasks.py --verify` checks them.

Two bugs this corpus exposed were fixed before the run:

- Pyright answered references only from open files, so a walk opened every file spelling the name, at most 512. `Dependant.name` came back marked incomplete. The session now sets Pyright's `diagnosticMode` to `workspace` and waits for its file count; the same query is complete in 0.5 s warm without opening files.
- `rename_symbol` also rewrote the old name in comments and strings of the edited files. For `path` that was 228 lines of `routing.py`, the dict key `endpoint_ctx["path"]` among them, and the tests failed. Plain lower-case names are now left alone there.

| Arm | Time (sum) | Cost (sum) | First try | Sessions that called the tool |
| --- | ---: | ---: | ---: | ---: |
| baseline | 285 s | $1.55 | 9/12 | – |
| lsp | 271 s | $1.32 | 11/12 | 1/12 |
| codeveloce-mcp | 229 s (−20%) | $0.74 (−52%) | 12/12 | 12/12 |

Median per task (time, cost):

| Task | baseline | lsp | codeveloce-mcp |
| --- | ---: | ---: | ---: |
| uses of `name` | 38.8 s, $0.23 | 24.0 s, $0.09 | 16.7 s, $0.06 |
| uses of `dependencies` | 14.3 s, $0.08 | 18.5 s, $0.11 | 13.2 s, $0.06 |
| rename `path` | 22.2 s, $0.08 | 24.1 s, $0.10 | 26.4 s, $0.07 |

- `name` is where text search misleads most: the baseline answered wrong on the first try in 3 of 4 sessions (missing the `Dependant(name=…)` keyword or listing other objects' `.name`), the MCP arm in none.
- The rename is six edits in three files; `sed` on the lines the agent found is as fast as `rename_symbol`, and in the MCP arm the agent still ran a confirming `grep` and the tests. It is cheaper, not faster.

Raw data: `~/.local/share/codeveloce-ab/claude-fastapi-v2`.
