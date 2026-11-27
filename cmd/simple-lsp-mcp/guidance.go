package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	guidanceBegin = "<!-- simple-lsp:begin -->"
	guidanceEnd   = "<!-- simple-lsp:end -->"
)

// agentGuidance is written to the client's global instruction file by
// `setup --apply`. Codex shows the model only the first ~247 characters of the
// MCP server instructions, so the agent did not pick the MCP for half of the
// tasks it helps with; an instruction file is read in full.
const agentGuidance = guidanceBegin + `
## simple-lsp (MCP): semantic code questions

For TypeScript, JavaScript, Go and Python, ask the simple-lsp MCP before rg, sed or reading whole files:

- Rename a symbol: rename_symbol(apply=true), then check that the diff and tests are right.
- Who calls a function or method: get_incoming_calls(path, symbol_path).
- Every use, including tests and aliased imports: find_references(path, symbol_path).
- Classes implementing an interface, including through aliases and extended interfaces: find_implementations(path, symbol_path).
- Which declaration a call runs: get_definition(path, name, line).
- Signature, type and members of a name, library types included: describe_symbol(path, name, line).
- Declarations of a long file with their lines: file_outline(path).
- Missing imports and other compiler quick fixes: refactor(path) lists them, refactor(path, action=N) applies one.
- Type errors after an edit, in seconds: check_errors(). Still run the build or tests the task names.

A complete tool result is the answer; do not repeat it with rg. Use rg for literal text such as strings, comments and config keys.
` + guidanceEnd + "\n"

// guidanceFile is the global instruction file each client reads.
func guidanceFile(client string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch client {
	case "codex":
		if dir := os.Getenv("CODEX_HOME"); dir != "" {
			return filepath.Join(dir, "AGENTS.md"), nil
		}
		return filepath.Join(home, ".codex", "AGENTS.md"), nil
	case "claude":
		return filepath.Join(home, ".claude", "CLAUDE.md"), nil
	}
	return "", fmt.Errorf("unsupported client %q: use claude or codex", client)
}

// upsertGuidance replaces the marked block, or appends it, leaving the rest of
// the user's instructions untouched.
func upsertGuidance(existing string) string {
	if start := strings.Index(existing, guidanceBegin); start >= 0 {
		if end := strings.Index(existing[start:], guidanceEnd); end >= 0 {
			rest := strings.TrimPrefix(existing[start+end+len(guidanceEnd):], "\n")
			return existing[:start] + agentGuidance + rest
		}
	}
	if existing != "" && !strings.HasSuffix(existing, "\n") {
		existing += "\n"
	}
	if existing != "" {
		existing += "\n"
	}
	return existing + agentGuidance
}

func writeGuidance(path string) error {
	current, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(upsertGuidance(string(current))), 0o644)
}
