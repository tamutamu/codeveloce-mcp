package mcpserver

import (
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestReadableRelationRendersSharedDeclarationOnlyOnce(t *testing.T) {
	common := &core.Range{
		Start: core.Position{Line: 3, Column: 1},
		End:   core.Position{Line: 7, Column: 2},
	}
	result := map[string]any{"locations": []core.Location{
		{Path: "app/service.go", Range: core.Range{Start: core.Position{Line: 4, Column: 8}},
			Source: "func run() {\n    compute(1)\n    compute(2)\n}\n", SourceRange: common},
		{Path: "app/service.go", Range: core.Range{Start: core.Position{Line: 5, Column: 8}},
			Source: "func run() {\n    compute(1)\n    compute(2)\n}\n", SourceRange: common},
	}}
	text, ok := renderAgentSourceResponse("find_references", result)
	if !ok {
		t.Fatal("rendering failed")
	}
	if strings.Count(text, "func run()") != 1 {
		t.Fatalf("duplicate function body in agent response: %s", text)
	}
	for _, part := range []string{"app/service.go:4:8", "app/service.go:5:8", "Declaration source already shown at app/service.go:4:8"} {
		if !strings.Contains(text, part) {
			t.Fatalf("missing %q in %s", part, text)
		}
	}
	if strings.Contains(text, "\\nfunc run") {
		t.Fatalf("literal backslash-n leaked: %s", text)
	}
}

func TestRenameToolExposesApplyWithoutADetailSwitch(t *testing.T) {
	var found bool
	for _, d := range definitions() {
		if d.name != "rename_symbol" {
			continue
		}
		found = true
		p := d.schema["properties"].(map[string]any)
		if _, ok := p["apply"]; !ok {
			t.Fatal("apply missing")
		}
		if _, ok := p["new_name"]; !ok {
			t.Fatal("new_name missing")
		}
		if _, ok := p["result_detail"]; ok {
			t.Fatal("result_detail is not a caller choice; readable mode summarizes an applied rename")
		}
	}
	if !found {
		t.Fatal("rename tool was removed")
	}
}
