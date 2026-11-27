# Codex MCP discovery investigation — 2026-11-11

## Finding

The zero-call A/B result was real, but it was **not an MCP initialization failure**. In both resumed MCP traces, Codex app-server emitted `simple-lsp: starting` followed by `simple-lsp: ready`. An independent app-server probe then returned all 20 tools from `mcpServerStatus/list` and successfully called `get_document_symbols` through `mcpServer/tool/call` for a realistic navigation task (`internal/mcpserver/server.go` → `NewWithOptions`).

The agents naturally chose shell/compiler evidence because the resumed cases made it cheaper and sufficient:

- T35's first compile reported the exact file, line, source type, and destination type. The next source read exposed the adjacent `cfg.MaxResults`; an LSP call would not add decision-changing evidence.
- T36's prompt named the semantic rename `applied` result and required a boolean. Literal search found the exact assignment, and the real integration test reproduced the string value. This is a text/runtime-contract problem, not a semantic-resolution problem.
- The shared benchmark instructions were fair: both arms said to use available tools naturally, explicitly imposed no LSP obligation or call quota, and reserved text search for literal strings. The repository debugging skill also allows skipping LSP when the compiler already makes the fix unambiguous.

Therefore the traces do not show that Codex could not see MCP. They show that these two tasks did not create a natural information need for it. The earlier 30-arm report likewise cannot attribute any performance difference to LSP because it recorded zero calls.

## Product defect and fix

The app-server inventory did reveal a genuine runtime metadata defect. Before the fix, the initialized server advertised `title: null`, and every tool omitted its human-readable `title`; only programmatic names and tool descriptions were present. Packaging metadata in `server.json` does not repair an MCP initialization response.

The product now advertises:

- server title `Simple LSP semantic code navigation` and the project website;
- a human-readable title for every tool (for example, `Get document symbols`);
- the existing use-case descriptions, schemas, safety annotations, and concise server instructions unchanged.

This follows OpenAI's guidance that names, titles, descriptions, schemas, and annotations are model-facing behavior, and that initialization plus the advertised tool list should be inspected independently. See [Build an MCP server](https://developers.openai.com/plugins/build/mcp-server) and [Codex app-server](https://developers.openai.com/siwc/token-sharing-open-source/codex-app-server).

## Reproducible app-server smoke

The smoke is [run_codex_mcp_discovery_smoke.py](run_codex_mcp_discovery_smoke.py). It uses a fresh temporary `CODEX_HOME`, starts Codex app-server with only the explicit local connector, inspects the initialized inventory, and directly invokes the advertised tool. It does not ask a model to select MCP and therefore does not contaminate the A/B evaluation.

```sh
GOCACHE=/tmp/simple-lsp-discovery-gocache \
  go build -o /tmp/simple-lsp-mcp-discovery-smoke ./cmd/simple-lsp-mcp

python3 docs/benchmarks/run_codex_mcp_discovery_smoke.py \
  --codex "$(command -v codex)" \
  --mcp /tmp/simple-lsp-mcp-discovery-smoke \
  --workspace .
```

Observed before the metadata fix: exit 1, `simple-lsp server has no human-readable title`.

Observed after the fix: exit 0 in 0.885 s; 20 tools advertised; `get_document_symbols` had title and description; its result contained both `NewWithOptions` and `internal/mcpserver/server.go`.

## Verification and limits

- `go test ./...` — pass.
- `go vet ./...` — pass.
- Focused metadata regression test — pass.
- Independent Codex app-server smoke — pass.
- This investigation changed no CI files or benchmark prompts.

The current MCP Go SDK transmits title and website but not the newer server-description field, so app-server still reports runtime `description: null`. The packaged `server.json` description and MCP server instructions remain present. Upgrading solely for that field was not shipped because the required transitive module was unavailable in the network-isolated environment; no dependency override or CI workaround was introduced.

This smoke proves advertisement and callability, not natural model selection or productivity benefit. A fresh blinded A/B with tasks that genuinely require semantic identity (aliases, interface implementations, or ambiguous same-name symbols) is needed before claiming an LSP effect. The frozen zero-call runs remain valid negative evidence and were not relabeled as success.
