# Repository Guidelines

## Project Structure & Module Organization

codeveloce-mcp is a Go 1.26 MCP server bridging agents to local language servers.

- `cmd/codeveloce-mcp/` contains the CLI, setup, diagnostics, branch review, and shared-mode entry points; `action.yml` is the GitHub Action around `review`.
- `internal/mcpserver/` defines the public tool API and response formatting; `internal/tools/` implements semantic operations; `internal/lsp/` manages LSP sessions and transport.
- `internal/language/` holds language profiles; `internal/config/` handles configuration and project detection.
- Tests live alongside Go sources. `examples/` contains sample projects, `docs/` holds documentation and benchmarks, and `skills/` and `npm/` contain distribution components.

## Build, Test & Development

- `go build ./...` builds all packages.
- `go run ./cmd/codeveloce-mcp doctor --workspace .` diagnoses local configuration.
- `go test ./internal/tools` tests a changed package.
- Before opening a PR, run `go test ./...`, `go test -race ./...`, `go vet ./...`, and `gofmt -l .` (expect no output).

## Coding & Testing Conventions

Use gofmt, standard Go naming, lowercase package names, and table-driven tests where appropriate. Keep public MCP tool names and response contracts stable. Navigation must remain symbol-first, using live LSP results without grep fallbacks or persistent indexes. Launch subprocesses directly without a shell.

Add regression tests in matching `*_test.go` files using Go's testing package and `TestXxx` names. Install gopls, TypeScript Language Server, and Pyright for real-server integration tests.

```sh
CODEVELOCE_REAL_LSP=1 go test ./internal/tools ./internal/mcpserver -run '^TestReal' -count=1 -v -timeout=6m
```

## Agent Workflow

Start at the named file or function. Use rg for literal searches and codeveloce for semantic questions:

- Declarations and types: `search_symbols`, `get_definition`, `describe_symbol`, `file_outline`, `follow_definition`.
- Impact: `find_references` (including tests), `get_incoming_calls`, `find_implementations`.
- Edits: `rename_symbol(apply=true)`, `resolve_imports(apply=true)`, `refactor`. Go migrations between existing functions use `rename_symbol(uses_only=true, apply=true)`.
- Verify edits with `review_changes()`, `check_errors()`, and changed-package tests. Revisit changed answers reported by diagnostics.

Pass workspace-relative paths and separate symbol names. Reuse complete results until code changes; avoid duplicate reads and calls. Respect `Incomplete:` and follow `Next:` guidance. Establish a failing test or compiler error before debugging. Use semantic definitions and callers to narrow evidence. See `.agents/skills/diagnosing-bugs/SKILL.md`.

Track issues and specs as GitHub issues (`gh`). See `docs/agents/` for issue-tracker conventions, canonical triage labels, and single-context domain documentation.

## Commits & Pull Requests

Use Japanese Conventional Commits, e.g. `fix: 参照検索の漏れを修正`. Keep PRs focused, describe the change and motivation, link related issues, and complete the PR template. Update tests, README and CHANGELOG for behavior changes. Commit or push only on explicit request. See `CONTRIBUTING.md` and `CLAUDE.md` for further guidance.
