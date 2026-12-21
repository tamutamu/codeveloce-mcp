# Can MCP detect stale answers after an edit?

We queried the server, edited the source externally, and checked types over the same MCP connection. After we added a reference, the original server reported only 0 type errors. The test expecting the new location failed. The prototype reports changes to earlier answers independently of the type check.

|Test with live language servers|Result|
|---|---|
|Added a call in another file in Go, TypeScript, and Python|Detected the new reference location in all 3 languages|
|Removed a call, changed a return type, and added an implementation in another Go file|Detected the removed location, changes to the definition and type information, and the new implementation|
|Changed only a Go expression, preserving its type|Detected a change to the implementation previously returned by `follow_definition`|
|Renamed a Go declaration and its uses together|Flagged the old symbol as unverified without estimating how many references disappeared|
|Appended an unrelated line, checked again, checked from another connection, or explicitly disabled rechecking|No change notifications|

## Recheck overhead

We copied 136 Go files from `internal` and `cmd` in the working tree, along with the module configuration, to a temporary directory. We communicated with the compiled server over standard input and output. After gopls started, we queried references, callers, type information, and the definition of `ClampLimit`. We timed `check_errors` on 1 file with rechecking enabled and disabled, taking 20 measurements per condition and alternating the order. The table shows 2 independent runs.

|Run|No rechecks, median (range)|4 answers rechecked, median (range)|Difference in medians|
|---|---:|---:|---:|
|1|1.66 ms (1.22–2.59)|17.27 ms (15.33–29.72)|15.61 ms|
|2|3.48 ms (1.61–4.75)|31.36 ms (18.39–48.43)|27.88 ms|

In both runs, every response before editing matched the response with rechecking disabled. After timing, we added a call in a new file. Both the reference and caller queries detected it. We did not measure tool definition tokens, how often the model repeated its investigation, or task completion rates. Larger projects or slower language servers may increase latency.

## Reproduction

Install Go, gopls, typescript-language-server, TypeScript, pyright-langserver, and Python 3. Run these commands from the repository root.

```sh
CODEVELOCE_REAL_LSP=1 go test -count=1 -v ./internal/mcpserver -run Freshness
python3 docs/benchmarks/freshness.py
```

## Simulating missed API migrations

We migrated Go uses through a live MCP server and verified that the boundary tests passed. We then reverted 4 uses to the old API one at a time, restoring the correct source after each trial. The cases covered a regular call, an aliased import, a function value, and a file added later.

|Check|Mutations detected|
|---|---:|
|Type errors|0/4|
|Tests using only inputs that require no rounding|0/4|
|Tests including fractional cases|4/4|
|Comparing against the previous reference list and reporting locations that reappeared|4/4|

As a control, we changed the constant added in the rounding expression from 5 to either 4 or 6. Monitoring only references to the old API caught 0/2 mutations. The boundary tests caught 2/2.

This mutation test covers missed migrations only. MCP reports reference changes. Tests determine whether a change violates the specification. These results cannot predict how well the checks detect arithmetic errors in general.

## Task trials with Codex and Claude Code

We ran each condition 5 times with the same natural-language request and added a file with an aliased import after the first edit. We graded the scope of changes, formatted code, and hidden Go tests. First-attempt success was 5/5 in every condition. The table shows medians with the range from the 2nd through the 4th sorted observations. Token totals include input, output, and cached tokens. Only Claude reported costs.

|Client|Condition|Seconds|Tokens|USD|Notifications|
|---|---|---:|---:|---:|---:|
|Codex|No MCP|35.93 (34.72–37.74)|204645 (176648–231842)|Unknown|N/A|
|Codex|Rechecks off|43.00 (42.90–43.18)|256343 (250358–257517)|Unknown|0|
|Codex|Rechecks on|38.82 (35.69–39.81)|237168 (207650–253161)|Unknown|5|
|Claude|No MCP|27.74 (27.34–28.88)|273909 (252571–275610)|0.198|N/A|
|Claude|LSP|28.83 (26.28–29.16)|255810 (228901–275431)|0.196|N/A|
|Claude|Rechecks off|27.37 (26.95–28.54)|247365 (247299–271933)|0.211|0|
|Claude|Rechecks on|27.80 (27.55–29.61)|273373 (247685–274471)|0.217|4|
|Codex|After adding migration|35.97 (33.91–37.78)|227574 (205704–248861)|Unknown|4|
|Claude|After adding migration|24.49 (21.02–24.83)|218554 (193771–219344)|0.184|3|

We reversed the order of conditions each round for the first 35 trials. We ran the 10 trials after adding migration and review separately, with some overlap in execution. Agents used semantic tools in 30/30 trials where MCP was available. Once migration was available, Codex used it in 5/5 trials and Claude in 4/5. In the [trial summaries](context-trials.jsonl), `notified` indicates whether we observed a notification. We cannot tell whether notifications caused successful fixes.

Enabling rechecks alone reduced time and token use for Codex and increased both for Claude. After adding migration and review, Claude took about 12% less time and used about 20% fewer tokens than without MCP. Codex used about 11% more tokens. This single small task demonstrated neither a 50% reduction nor an improvement in first-attempt success.

Reruns require Go and gopls. The last 2 commands run authenticated clients and may incur charges. Both recheck conditions use builds from the current source, so the binaries differ from those used before migration support. Choose new output files.

```sh
python3 -m unittest discover -s docs/benchmarks -p test_migration_mutants.py
python3 docs/benchmarks/agent_freshness.py codex /tmp/new-codex.jsonl
python3 docs/benchmarks/agent_freshness.py claude /tmp/new-claude.jsonl --arms off on baseline lsp
```

A [follow-up experiment](mutation-probe.md) introduced mutations into the MCP server itself to identify gaps in test coverage.

When we [expanded the migration to 18 files](wide-migration.md), Claude Code cut both time and reported cost by half or more.
