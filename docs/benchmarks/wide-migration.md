# Migrating an API across 18 Go files

Every trial of the [earlier concurrent editing task](context-freshness.md) succeeded even without MCP. We increased the number of edits and included identical names that refer to different symbols to test whether bulk migration helps when declarations must stay intact.

## Experimental setup

- The [Go module](wide_migration.py) contains one reference to the old API in each of 18 files, with 6 distinct import aliases and 6 uses through function values. Each file also contains a method on a local variable with the same name, a same-named function from another package, and a comment mentioning the old name. We made no edits during the trials.
- Every condition used the same prompt. It asked the agent to migrate to the new API, preserve declarations and unrelated code, and verify the result with tests. It named no tools. MCP conditions included the guidance for each version, so the comparison covers tools and guidance together.
- The [grader](test_wide_migration.py) checks the exact file set, all code after `gofmt`, and `go.mod`. It also runs boundary tests added after the agent responds. We verified that it rejected all 18 single omissions and 5 unrelated edits and accepted the correct solution. Equivalent rewrites can fail if they differ from the expected diff.
- The [runner](agent_freshness.py) uses a temporary directory and a fresh client per trial. The conditions were `baseline` (no MCP), `on` (prototype), and `lsp` (Claude Code with the gopls plugin available). Odd rounds followed this order and even rounds reversed it. Codex omitted `lsp`. A separate `release` series used the v0.15.1 equivalent, commit `976487a`. Some runs overlapped across agents and with the release series. Matching round numbers across series do not guarantee simultaneous runs.
- We built the prototype binary at the start of the experiment. Later we replaced JSON migration output with a short summary of counts per file and remaining uses. These measurements exclude the effect of that change.
- We ran 5 trials per condition. Elapsed time covers client startup through exit and excludes grading. Total tokens include input, output, and cached tokens. Claude reported costs. Codex costs are unknown. Results from a single synthetic task cannot be generalized to development work overall.

## Results

The tables summarize [all trials](wide-trials.jsonl) using medians and interquartile ranges. Success counts trials that passed without further user instructions. Semantic tool use counts trials with at least one tracked semantic tool call. Migration counts trials with a recorded MCP migration success message. For each percentage in the second table, we divided the prototype value by the control value for the same round, converted the ratio to a percentage change, and took the median across rounds.

|Client|Condition|Success|Semantic tool use|Migration|Seconds|Total tokens|USD|Tool calls|
|---|---|---:|---:|---:|---:|---:|---:|---:|
|codex|baseline|5/5|0/5|0/5|51.28 (45.13–67.43)|186877 (181380–210632)|—|10 (9–11)|
|codex|release|5/5|5/5|0/5|55.93 (41.56–60.10)|237931 (206353–246245)|—|12 (11–14)|
|codex|on|5/5|5/5|5/5|35.79 (35.53–37.56)|225720 (217020–226791)|—|11 (11–12)|
|claude|baseline|5/5|0/5|0/5|58.86 (55.91–63.93)|361900 (354637–370175)|0.402 (0.390–0.405)|48 (48–49)|
|claude|release|5/5|5/5|0/5|64.69 (58.28–66.23)|382521 (340345–407039)|0.407 (0.406–0.414)|49 (47–50)|
|claude|lsp|5/5|0/5|0/5|71.41 (66.60–76.75)|376975 (364074–385974)|0.468 (0.402–0.471)|50 (48–50)|
|claude|on|5/5|5/5|5/5|23.55 (23.16–23.75)|198855 (198295–200211)|0.197 (0.196–0.198)|10 (10–11)|

|Client|Control|Time|Total tokens|USD|Pairs where both passed and the prototype reduced time and tokens|
|---|---|---:|---:|---:|---:|
|codex|baseline|-25.4%|+9.4%|—|0|
|codex|release|-37.5%|-8.3%|—|3|
|claude|baseline|-59.6%|-45.1%|-51.3%|5|
|claude|release|-60.1%|-49.1%|-51.3%|5|
|claude|lsp|-66.7%|-47.2%|-58.2%|5|

## Interpretation

Claude Code used less time and fewer total tokens than the baseline in all 5 pairs. The median percentage changes across rounds showed reductions of at least half in both time and reported cost. Median tool calls fell from 48 to 10. Codex took less time than the baseline but used more tokens. Both clients used migration in all 5 prototype trials. Compared with the earlier release, both clients showed negative median percentage changes in time and total tokens.

All 35 trials passed, so we could not establish an improvement in first-attempt success. In the `lsp` condition, we recorded plugin tool calls in 0/5 trials. The comparison therefore covers plugin availability only. With 1 task and 5 rounds, we cannot establish a confidence interval supporting a reduction of half across tasks. The smaller [concurrent editing task](context-freshness.md) did not show the same effect.

## Recomputing results and rerunning trials

Use Python 3.11 or later to summarize the saved measurements.

```sh
cd docs/benchmarks
python3 migration_report.py wide-trials.jsonl
python3 -m unittest test_wide_migration
```

Rerunning the trials requires Go, gopls, Git history, and authenticated Codex and Claude Code clients. The following commands include paid trials. The runner skips completed round and condition combinations in the same output file.

```sh
out=$(mktemp -d)
python3 agent_freshness.py codex "$out/codex.jsonl" --case wide --arms baseline on
python3 agent_freshness.py claude "$out/claude.jsonl" --case wide --arms baseline on lsp
python3 agent_freshness.py codex "$out/release-codex.jsonl" --case wide --arms release
python3 agent_freshness.py claude "$out/release-claude.jsonl" --case wide --arms release
python3 migration_report.py "$out"/*.jsonl
```
