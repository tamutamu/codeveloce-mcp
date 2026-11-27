package mcpserver

import (
	"strings"
	"testing"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
)

func TestReadableOmittedBodiesDoNotDropSemanticLocations(t *testing.T) {
	data := map[string]any{"locations": []core.Location{
		{Path: "src/a.go", Range: core.Range{Start: core.Position{Line: 3, Column: 8}}, Source: "func A() {}\n"},
		{Path: "src/b.go", Range: core.Range{Start: core.Position{Line: 7, Column: 8}}, SourceOmitted: "source_limit"},
	}}
	result, ok := renderAgentSourceResponse("find_references", data)
	if !ok {
		t.Fatal("source renderer failed")
	}
	for _, part := range []string{
		"src/a.go:3:8",
		"func A() {}",
		"src/b.go:7:8",
		"Source omitted (source_limit)",
	} {
		if !strings.Contains(result, part) {
			t.Fatalf("missing %q in %s", part, result)
		}
	}
	if strings.Count(result, "### src/") != 2 {
		t.Fatalf("positions lost from readable result: %s", result)
	}
}
