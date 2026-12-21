# Can tests that call a changed function catch faults?

We created 10 mutations in the Go source that reports reference changes. Before an AI agent reports that related tests passed, we want to know whether those tests actually check the changed behavior.

The [experiment script](mutation_probe.py) passes the target symbol to the MCP tool `get_incoming_calls` and selects tests that call it directly in the same package. It verifies that the tests pass on the original source, then substitutes 1 mutation at a time with `go test -overlay`. It leaves working tree files untouched. Build failures, empty test selections, skipped target tests, and timeouts do not count as detections.

## Improving tests with surviving mutations

|ID|Fault introduced|Original direct tests|After adding tests|
|---|---|---:|---:|
|1–3|Show the wrong marker for an added reference, a removed reference, or changed content at the same location|0/3|3/3|
|4|Show more than 5 notifications by including the 6th|0/1|1/1|
|5|Leave the comparison baseline unchanged after a notification|0/1|1/1|
|6|Increase the history limit by 1 entry|1/1|1/1|
|7|Save truncated source as complete|0/1|1/1|
|8|Treat a reference line as unchanged even when its contents change|0/1|1/1|
|9–10|Use the wrong method separator or declaration line|2/2|2/2|

The [3 new tests](../../internal/mcpserver/freshness_delta_test.go) check locations and markers, the notification limit, repeated notifications for the same change, and preview content and completeness. Detection by tests that call the target directly rose **from 3/10 to 10/10**. The full package suite may already have caught some of the 7 missed mutations because the direct tests exclude integration tests that reach the target indirectly.

We wrote the tests after seeing the selected mutations, so the results cannot predict detection rates for unknown faults. Even when all direct tests pass, integration tests or downstream callers may still expose problems. The MCP server itself does not run arbitrary tests.

## Reproduction

Install Go, gopls, and Python 3.11 or later. Run the command from the repository root. The comparison alternates the order of the direct tests and the full target package suite. Optional integration tests that require external language servers are disabled.

```sh
python3 docs/benchmarks/mutation_probe.py --compare
```

With `--original`, the script excludes only the new file from direct test selection. This reproduced the original selection and the same 7 mutations survived. The [per-mutation data](mutation-trials.jsonl) includes this rerun and the comparison after adding tests.

After the additions, both suites detected all 10 mutations. Running the mutations alone took 5.77 seconds for direct tests and 66.02 seconds for full packages, with medians of 0.58 and 0.62 seconds respectively. Most of the difference in total time came from 2 mutations in `internal/tools`. The 8 mutations in `internal/mcpserver` showed little difference. We used a warm build cache and ran each mutation 1 time while other experiments were running. Timings exclude MCP startup, caller discovery, baseline tests, and model time. We cannot infer a proportional reduction in total agent time.
