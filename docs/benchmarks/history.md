# Benchmark history

These sections were moved from the README on 2026-12-04. Each one is labelled with the build and tool catalog it measured; older rows do not describe the current catalog. Raw data and runners are linked from each report.

## Codex comparison on Hono, current ten-tool build (27 November 2026)

Codex CLI 0.171.0 (`gpt-6-luna`, effort `max`) ran eight ordinary Japanese requests on [Hono](https://github.com/honojs/hono) `75ff8e3`, with and without codeveloce. Prompts name no tools. Each task ran 3 laps per arm, each session on a fresh Codex process with no warmup turn, and every run was correct (48/48). List answers are graded by the TypeScript compiler, not by the MCP. Numbers are medians.

| Task | Time | Input tokens | MCP calls per lap |
| --- | ---: | ---: | --- |
| Rename a function that has a same-named decoy | 72s → 53s (−26%) | 145k → 113k (−22%) | 2,2,2 |
| List callers | 48s → 35s (−26%) | 93k → 79k (−16%) | 1,1,1 |
| List every implementer of an interface (18 classes) | 66s → 60s (−10%) | 184k → 153k (−17%) | 1,0,1 |
| List every use, including aliased imports | 33s → 30s (−7%) | 68k → 54k (−21%) | 1,1,0 |
| Find which declaration a re-exported call runs | 26s → 24s (−5%) | 74k → 56k (−24%) | 0,1,1 |
| Add a method to an interface and every implementer | 184s → 170s (−8%) | 483k → 415k (−14%) | 0,0,0 |
| Change a return contract and update aliased callers | 58s → 63s (+9%) | 163k → 204k (+25%) | 0,0,0 |
| Fix a bug from a symptom only | 38s → 37s (−3%) | 161k → 124k (−23%) | 0,0,0 |

Rename and callers are clear wins; references, implementers and definition cost fewer tokens. The definition row is the rerun after the `get_definition` fix described in the report (the first run lost: +24% time, +65% tokens). The last three rows never called the MCP, so their differences are run-to-run noise. Details, failures and an instruction-text regression found during the run are in [the report](docs/benchmarks/hono-official-2026-11-27.md). The previous six-tool run is in [the 22 November report](docs/benchmarks/hono-plain-2026-11-22.md).

## Codex comparison on Hugo (13 November 2026)

Codex `gpt-6-luna` at effort `max` solved the same tasks on [Hugo v0.152.2](https://github.com/gohugoio/hugo/commit/6abdacad3f3fe944ea42177844469139e81feda6) (`6abdaca`) with and without codeveloce. Each task was run 5 times. The only difference was the MCP server: an earlier five-tool build, not the current six-tool catalog. Numbers are medians. A negative percent means the MCP run used less.

When the prompt already names the function and the test, results are mixed. MCP is not faster or cheaper on every task.

| Task | Pass without / with | Time | Input tokens |
| --- | ---: | ---: | ---: |
| Fix word count | 5/5 / 5/5 | 77.6s → 66.5s (−14%) | 142,930 → 161,163 (+13%) |
| Fix path sanitizing | 5/5 / 5/5 | 82.9s → 89.1s (+8%) | 252,938 → 247,073 (−2%) |
| Fix exact byte boundaries | 5/5 / 5/5 | 71.2s → 61.4s (−14%) | 170,777 → 160,550 (−6%) |
| Add DistinctCount | 5/5 / 5/5 | 66.7s → 86.2s (+29%) | 184,879 → 238,326 (+29%) |
| Rename UniqueStrings | 5/5 / 5/5 | 78.0s → 69.9s (−10%) | 175,294 → 180,985 (+3%) |
| List AbsURL callers | 4/5 / 5/5 | 47.6s → 39.1s (−18%) | 139,629 → 123,585 (−11%) |

When the work is finding the right declaration among similar names, one result is clear and the others are not. Listing real callers of `paths.Sanitize` (and not methods that only share that name) was correct in 5/5 MCP runs and 0/5 runs without it. Renaming that function, and not the unrelated `Sanitize` methods, was faster and used fewer input tokens. The other search tasks called MCP many times and took longer.

| Task | Pass without / with | Time | Input tokens |
| --- | ---: | ---: | ---: |
| Find a wrong word count | 5/5 / 5/5 | 36.7s → 60.1s (+64%) | 158,416 → 278,044 (+76%) |
| Find gigabyte-sized small values | 5/5 / 5/5 | 36.0s → 86.9s (+142%) | 114,206 → 194,793 (+71%) |
| Rename paths.Sanitize only | 5/5 / 5/5 | 112.7s → 97.3s (−14%) | 299,705 → 210,127 (−30%) |
| Add FileWatcher.Name | 5/5 / 5/5 | 37.7s → 97.3s (+158%) | 138,765 → 279,334 (+101%) |
| List Sanitize function callers | 0/5 / 5/5 | 19.0s → 38.7s (+104%) | 63,410 → 86,020 (+36%) |
| Add a parameter to FirstUpper | 5/5 / 5/5 | 176.0s → 267.8s (+52%) | 362,634 → 398,331 (+10%) |

The byte-size task was regraded after the run. The first hidden test also required exact powers of two to round up, which the prompt did not ask for. Both arms had already fixed the reported gigabyte bug, and all 10 trials pass the corrected test. Time and token figures are from the original runs.

Reproduce with Codex 0.169, an authenticated `CODEX_HOME`, and the Hugo checkout above:

```bash
python3 docs/benchmarks/compare_mcp.py
```

Logs and `results.csv` are written under `~/.local/share/codeveloce-ab/gpt-6-luna-max-v2/`.

## Source-budget measurement (November 2026, older response options)

This measured response options that agents can no longer select: the six-tool catalog always returns matching lines from the relation tools and does not expose `relation_view` or `source_limit`. The engine logic is still covered by tests.

In a real **gopls** fixture, a function has 13 callsites (12 in one caller, one in a different caller). `find_references(relation_view=source, source_limit=3)` returned all 14 semantic locations, including its declaration:

| Response | Distinct function bodies | Callsite positions | Includes second caller? |
| --- | ---: | ---: | --- |
| Previous source-budget logic | 2 | 14 | No |
| **Current source-budget logic** | **3** | **14** | **Yes** |

The improvement is *more useful unique code per call*, not a misleading lower byte count: the response is slightly larger because it actually contains the previously missing function. The automated real-gopls regression is `internal/tools/source_unique_budget_real_test.go`.

Historical agent A/B results below measured older architectures (the 26-tool v0.10.2 and the 18-tool build that followed); do **not** assume they measure the current six-tool catalog or its response behavior.

## Evidence: measured on real coding tasks

We compared **Claude Code with and without the previous 26-tool codeveloce-mcp v0.10.2** on the official [FastAPI full-stack template](https://github.com/fastapi/full-stack-fastapi-template) (pinned commit `b1125d8`): **six tasks × three runs × two conditions = 36 independent coding sessions**. Both conditions used the same model, prompts, project instructions and file tools. **Claude's own LSP was disabled**; the only intended difference was whether codeveloce-mcp was connected.

| Task | Verified solutions without / with MCP | Average time without / with MCP | Average estimated API cost without / with MCP |
| --- | --- | ---: | ---: |
| Item search feature | 3/3 / 3/3 | 23.37s / 23.03s | $0.0802 / $0.0992 |
| Pagination bug fix | 3/3 / 3/3 | 14.23s / 22.23s | $0.0495 / $0.0921 |
| Item authorization refactor | 3/3 / 3/3 | 15.93s / 19.57s | $0.0559 / $0.0790 |
| Owner-scoped item summary feature | 3/3 / 3/3 | 25.10s / 34.10s | $0.0755 / $0.1252 |
| Cross-file user lookup rename | 3/3 / 3/3 | 17.03s / 19.53s | $0.0396 / $0.0919 |
| Cross-file password helper rename | 3/3 / 3/3 | 11.73s / 17.90s | $0.0351 / $0.0793 |
| **All tasks, equal task weight** | **18/18 / 18/18** | **17.90s / 22.73s** | **$0.0560 / $0.0945** |

**What the evidence says:** in this compact real project, MCP made **no measurable difference in acceptance-test success** and increased average time (27%) and reported cost (69%). All 18 MCP-enabled sessions actually used the tools (47 MCP calls total); neither condition used Claude's LSP. This is **not** evidence of a universal coding productivity boost, and we won't advertise one. The exact task prompts, independent HTTP/AST graders, PostgreSQL cross-check, methodology and **all 36 raw outcome rows** are published in the [FastAPI A/B report](docs/benchmarks/fastapi-template-2026-10-24.md).

**What we changed afterward:** the benchmark tested the old composite-tool architecture, **not** the 18-tool version that followed it or the current six-tool catalog. We removed the composite analysis/guard tools and eliminated the mandatory tool workflow. The previous [three-pair Go rename pilot](docs/evidence.md#coding-agent-outcome-ab-pilot-2026-10-24) did show savings on that one task; the FastAPI results show why one workload cannot justify blanket productivity claims. The lean bridge still requires its own A/B study. A [36-run reproducible evaluation harness](docs/benchmarks/run_fastapi_agent_ab.py) is available. The first 2026-10-25 authenticated run revealed that optional MCP was never invoked; the controlled rerun explicitly mandates relevant LSP calls whenever MCP is connected. Interpret the two configurations separately.

**2026-10-25: real Codex A/B on the lean 18-tool build.** Six pinned FastAPI tasks × three runs × two conditions (**36 accepted solutions / 36 attempts**) with Codex CLI 0.147.0, gpt-5.6-sol, and a shared conditional mandatory-MCP `AGENTS.md`: adding Codeveloce did **not** improve focused grader acceptance (**18/18 in both arms**). Mean duration was **66.08 s without MCP vs 70.01 s with MCP (+5.95%)**; average reported input tokens were **307,843 vs 477,106 (+55.0%)**. The agent made 48 MCP calls, of which **11 `rename_symbol` calls were cancelled by Codex** (including read-only previews), and one run did not connect to MCP. This is not evidence of a general benefit or a significant slowdown beyond these tasks. The [complete measured report](docs/benchmarks/fastapi-codex-lean-2026-10-25.md), [36-row data](docs/benchmarks/fastapi-codex-lean-2026-10-25.csv) and [reproducible runner](docs/benchmarks/run_fastapi_codex_ab.py) are published; the rename approval issue is the first remediation priority.

**MCP payload audit (18-tool build; `get_document_symbols` has since been removed):** In the real Codex traces, `get_document_symbols` accounted for **87% of successful MCP response bytes**. That build then switched to a compact outline by default, keeping `detail="full"` for the complete tree. On representative FastAPI files, direct Pyright/TypeScript payloads decreased by **84–94%** with semantic symbol handles still usable. This is **not** an agent-task speedup claim; details and limits are in the [payload audit](docs/benchmarks/fastapi-codex-mcp-payload-audit-2026-10-25.md).

**Lean bridge follow-up (18-tool build, direct LSP only):** A [three-pair test on the same FastAPI checkout](docs/benchmarks/fastapi-template-lean-direct-2026-10-24.md) confirmed that the 18-tool catalog is 29.6% smaller and that position-based Python reference searches now return **13** actual references at first request rather than **1** (a previously hidden incomplete result). This improvement needs about 163 ms for that initial reference request versus about 5 ms before the fix; the entire direct-tool sequence was about 6.6% slower. **It is a direct-tool test, not an agent A/B result.** The independent Codex coding-agent A/B result is reported immediately above.

