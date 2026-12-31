# Reproducing the benchmarks

The numbers in the top-level README come from `compare_claude.py`. It runs Claude Code headless (`claude -p`) on the same task several times, once per arm, and grades each answer mechanically.

## What a run is

- One session per (task, lap, arm), each on a fresh clone of the corpus at a pinned commit with the task's starting state planted.
- Every arm runs with `--setting-sources project --strict-mcp-config`, so your own `CLAUDE.md`, hooks, plugins and MCP servers are not loaded.
- The prompts are ordinary requests. They name no tool and no answer.
- A wrong answer is sent back on the same session up to three attempts; time and cost of all attempts are summed.
- Arms alternate order every lap.

| Arm | What the agent has |
| --- | --- |
| `baseline` | Claude Code alone |
| `lsp` | Claude Code's built-in `LSP` tool, with the server configuration of the official `typescript-lsp` / `gopls-lsp` plugin (`lsp-plugins/`, loaded with `--plugin-dir`) |
| `mcp` | codeveloce-mcp, started by the session |
| `mcp-warm` | codeveloce-mcp with `--shared`, the daemon already started for the clone, as a second session in a repository finds it: after the warm-up call the harness waits until the daemon's language servers have used no CPU for 3 s (Pyright's background analysis of FastAPI takes about 75 s; before 19 December it did not wait, and tsserver's project load still ran during the agent's first test) |
| `serena` | [Serena](https://github.com/oraios/serena) registered as its documentation says for Claude Code (`--context claude-code`), the project indexed before the session |
| `serena-guided` | the same, plus the sentence Serena's client page recommends giving the agent |

`mcp` and `mcp-warm` also get the usage block that `setup --apply` writes to `~/.claude/CLAUDE.md`, passed with `--append-system-prompt`. `COMPARE_NO_GUIDANCE=1` leaves it out, to measure the tools alone.

## Grading

- List answers (callers, references, implementers) are compared with an answer key made without codeveloce: the TypeScript compiler API for Hono (`hono_oracle.py`), gopls for Hugo (`compare_mcp.py --verify-tasks` re-derives it).
- Edits are graded by the corpus' own tests plus hidden tests, and by `go vet` or `tsc`.
- Graders are in `hono_tasks.py` (Hono) and `compare_mcp.py` (Hugo).

## Requirements

- `claude` (Claude Code) logged in, Python 3.11+, Node 22+, Go 1.26+, `pnpm`.
- `typescript-language-server` and `gopls` on `PATH` for the `lsp` arm.
- The corpora at the pinned commits:

```sh
git clone https://github.com/honojs/hono ~/bench/hono && git -C ~/bench/hono checkout 75ff8e3 && (cd ~/bench/hono && pnpm install)
git clone https://github.com/gohugoio/hugo ~/bench/hugo && git -C ~/bench/hugo checkout 6abdacad3f3fe944ea42177844469139e81feda6
```

`COMPARE_HONO` and `COMPARE_HUGO` point elsewhere if needed. Each session's clone installs Hono's dependencies with `pnpm install --offline`, which the `pnpm install` above makes possible.

## Running

```sh
go build -o /tmp/codeveloce-mcp ./cmd/codeveloce-mcp

COMPARE_CORPUS=hono COMPARE_MCP=/tmp/codeveloce-mcp CLAUDE_AB_OUTPUT=~/agent-ab/hono \
  python3 docs/benchmarks/compare_claude.py --laps 2 --arms baseline lsp mcp-warm \
  --tasks hono-plain-callers hono-plain-refs hono-plain-impl hono-plain-rename

CLAUDE_AB_OUTPUT=~/agent-ab/hono python3 docs/benchmarks/compare_claude.py --summary
```

- `COMPARE_CORPUS=hugo` selects the Go tasks; task IDs are the keys of `TASKS` in the task module.
- A run that was stopped resumes: a (lap, task, arm) with a result CSV is skipped.
- Each session's full trace is in `$CLAUDE_AB_OUTPUT/logs/<lap>-<task>-<arm>/trace.jsonl`, its grade in `grade-N.json`, its diff in `final.diff`.
- Work directories must not name a tool: until December 2026 the clones lay under a folder called `codeveloce-ab`, and an agent without MCP was seen searching for “codeveloce” because of it. The harness now refuses an output path that contains `codeveloce`, `serena`, `lsp` or `mcp` and hashes the arm's name in the clone's path. Earlier reports were measured with the old paths.
- `COMPARE_SERENA` names the Serena executable. Install the current release: an old one lacks the `claude-code` context.
- `mcp-warm` stops every shared daemon of your user after each session (`shared stop`); do not run two benchmark processes at once.

## Cost

The Go tasks need a lot of disk: each clone of Hugo is built from its own path, so the build cache is never reused and grows by about 1 GB per session until the run ends. If a run is killed, delete `$CLAUDE_AB_OUTPUT/cache` yourself. The Hono tasks need about 1 GB in total.

A session costs $0.05–0.40 with `claude-sonnet-5-5`. The Hono set (13 tasks × 3 arms × 2 laps, 78 sessions) cost about $6 and took 30 minutes of session time; the Hugo set is about three times that.

## Reading the result

- The agent decides whether to call a tool. `sessions_calling` in the summary is the number of sessions in which it called the MCP or the LSP tool at least once; a task where it called neither measures only run-to-run variation.
- Two laps per task is a small sample. Single slow runs move the totals; the reports list them.
- Reports: [comparison with Serena, the numbers in the top-level README](serena-2027-01-01.md), [Claude Code runs](claude-hono-2026-12-04.md), [18 December runs](claude-2026-12-18.md), [older Codex runs](history.md).

## Skills + CLI comparison

Prepare the pinned corpora and dependencies described in each task module. Use clean client profiles without user MCP registrations, instructions or skills. Put both executables on PATH, set COMPARE_CODEX and COMPARE_MCP for overrides and use a fresh result directory per build. Run from this directory.

```sh
python skills_matrix.py --out ~/bench/skills-v1
python skills_matrix.py --out ~/bench/skills-v1 --run
python skills_matrix.py --out ~/bench/skills-v1 --summary
```

The default prints the schedule. A full run launches 800 trials across both clients with alternating order and up to three attempts each. Filter with --corpus for a single repository. The instructions arm puts the skill body in AGENTS.md (mirrored to CLAUDE.md for Claude). Adoption counts shell commands naming a semantic operation or MCP calls. Codex usage combines cached and normal input and does not report creation or USD separately. Unknowns print as None. Compare success, cumulative input, output, cost, median seconds and adoption against the MCP arm before release.

Measured with tiktoken o200k_base, the initial development skill uses 40 metadata tokens and 212 body tokens excluding delimiters. Navigation, editing and diagnostics use 113, 100 and 95 tokens respectively. These are static sizes. The [Codex adoption study](codex-cli-2026-12-21.md) includes a second description (68 metadata tokens) and the optional one-line hint.
