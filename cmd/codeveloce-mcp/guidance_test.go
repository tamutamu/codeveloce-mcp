package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpsertGuidanceAppendsOnceAndReplacesInPlace(t *testing.T) {
	first := upsertGuidance("# Mine\nKeep this.")
	if !strings.HasPrefix(first, "# Mine\nKeep this.\n\n"+guidanceBegin) || strings.Count(first, guidanceBegin) != 1 {
		t.Fatalf("append:\n%s", first)
	}
	stale := strings.Replace(first, "rename_symbol(apply=true)", "OLD", 1) + "\n# After\n"
	again := upsertGuidance(stale)
	if strings.Count(again, guidanceBegin) != 1 || strings.Contains(again, "OLD") || !strings.HasSuffix(again, "\n# After\n") || !strings.HasPrefix(again, "# Mine\nKeep this.") {
		t.Fatalf("replace:\n%s", again)
	}
	if upsertGuidance("") != agentGuidance {
		t.Fatal("empty file should get only the block")
	}
}

func TestWriteGuidanceCreatesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "codex", "AGENTS.md")
	if err := writeGuidance(path); err != nil {
		t.Fatal(err)
	}
	if err := writeGuidance(path); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if strings.Count(string(data), guidanceBegin) != 1 {
		t.Fatalf("got:\n%s", data)
	}
}

func TestGuidanceNamesEveryPublicTool(t *testing.T) {
	for _, tool := range []string{"rename_symbol", "get_incoming_calls", "find_references", "find_implementations", "get_definition", "describe_symbol", "file_outline", "refactor", "check_errors", "search_symbols", "follow_definition", "resolve_imports"} {
		if !strings.Contains(agentGuidance, tool) {
			t.Fatalf("guidance misses %s", tool)
		}
	}
}

func TestGuidanceFileFollowsCodexHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	if got, _ := guidanceFile("codex"); got != filepath.Join(home, "AGENTS.md") {
		t.Fatal(got)
	}
}
