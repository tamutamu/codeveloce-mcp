package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	guidanceBegin = "<!-- codeveloce:begin -->"
	guidanceEnd   = "<!-- codeveloce:end -->"
)

// agentGuidance is written to the client's global instruction file by
// `setup --apply`. Codex shows the model only the first ~247 characters of the
// MCP server instructions, and without this block the agent skipped the MCP in
// 21 of 33 Hono sessions. A first version ("ask the MCP before rg") made it
// call search_symbols, file_outline and refactor 6-22 times in debugging and
// edit tasks, doubling their time, so the block names the questions the tools
// answer and the work they do not help with (2026-11-28).
const agentGuidance = guidanceBegin + `
## codeveloce (MCP): semantic code questions

For TypeScript, JavaScript, Go and Python, the questions below have a one-call answer from the language server. When a task asks one of them, call the tool instead of searching with rg or reading files, and reuse complete results until the code changes:

- Migrate Go uses to an existing function in the same file: rename_symbol(path, symbol_path, new_name, uses_only=true, apply=true) locates and redirects references while keeping both declarations, including aliased imports and function values. The response lists files, validates bindings and type-checks edited files. remaining_count is a fresh count after writing. check_errors() also catches later arrivals.
- Rename a symbol: rename_symbol(apply=true).
- Who calls a function or method: get_incoming_calls(path, symbol_path).
- Every use, including tests and aliased imports: find_references(path, symbol_path).
- Every class implementing an interface, including through aliases: find_implementations(path, symbol_path).
- Which declaration a call runs: get_definition(path, name, line).
- Members and signatures of a type: describe_symbol(path, name, line).
- The declarations of a file with their lines: file_outline(path).
- Where a name is declared when the file is unknown: search_symbols(query).
- The code a call really runs, through getters, wrappers and aliases: follow_definition(path, name, line) returns the chain and the implementation body in one call.
- Missing imports: resolve_imports(path, names, apply=true) finds the project module exporting each name and writes all the import lines in one call.
- Before running tests, review the diff for missed callers, implementations and related tests: review_changes() compares the worktree to HEAD.
- Whether an edit compiles: check_errors() checks the edited files and every file of the packages that import them with the warm language server, in seconds, and lists every break at once. Use it instead of a repository-wide go build ./..., go vet ./... or tsc (minutes on a large repository), then run the tests of the changed packages.

After edits, check_errors also reports changes to recent answers in this connection. Use the reported locations to revisit affected assumptions, even when there are no type errors.

Also available: refactor(path) lists compiler quick fixes such as implementing an interface. For interactive HTML architecture, call, data-flow or impact graphs requested by the user, use visualize_code(view, path, symbol_path, output).

When the user wants a report of your changes, call visualize_changes(base="HEAD", paths, output, what, why, unchecked, notes) after editing: plain words in the user's language, what you decided against, what you did not verify, and notes on the few lines a person should read. It adds the errors and unchanged uses it finds; fix those first. For a report of one turn only, call visualize_changes(paths) before editing and pass the returned snapshot ID as base.

Do not use these tools to explore code broadly or file by file during an edit you can make by reading: rg and reading the files are faster there. When debugging, follow_definition is the one to use once you know which call misbehaves.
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
