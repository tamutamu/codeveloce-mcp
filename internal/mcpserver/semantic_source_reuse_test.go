package mcpserver

import (
	"strings"
	"testing"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
)

func TestReadableReferencesShowSourceReusedWithoutDuplicateBody(t *testing.T) {
	result := map[string]any{"locations": []core.Location{
		{Path: "main.go", Range: core.Range{Start: core.Position{Line: 4, Column: 8}},
			Source:      "func caller() {\n target()\n target()\n}\n",
			SourceRange: &core.Range{Start: core.Position{Line: 3, Column: 1}, End: core.Position{Line: 6, Column: 2}}},
		{Path: "main.go", Range: core.Range{Start: core.Position{Line: 5, Column: 8}},
			SourceRange:  &core.Range{Start: core.Position{Line: 3, Column: 1}, End: core.Position{Line: 6, Column: 2}},
			SourceReused: "main.go:4:8"},
	}}
	out, ok := renderAgentSourceResponse("find_references", result)
	if !ok {
		t.Fatal("references were not rendered")
	}
	if strings.Count(out, "func caller()") != 1 {
		t.Fatalf("duplicate caller source:\n%s", out)
	}
	for _, want := range []string{
		"main.go:4:8", "main.go:5:8",
		"Declaration source already shown at main.go:4:8",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
}
