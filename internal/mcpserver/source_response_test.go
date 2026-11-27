package mcpserver

import (
	"strings"
	"testing"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
)

func TestReadableRelationIncludesUnescapedCodeAndPosition(t *testing.T) {
	value := map[string]any{"locations": []core.Location{{
		Path: "pkg/service.py", Range: core.Range{Start: core.Position{Line: 7, Column: 12}},
		Source:      "def load() -> int:\n    return 42\n",
		SourceRange: &core.Range{Start: core.Position{Line: 5, Column: 1}, End: core.Position{Line: 9, Column: 1}},
	}}}
	rendered, ok := renderAgentSourceResponse("get_definition", value)
	if !ok {
		t.Fatal("not rendered")
	}
	for _, part := range []string{"pkg/service.py:7:12", "def load() -> int:\n    return 42\n", "Declaration range: 5-9"} {
		if !strings.Contains(rendered, part) {
			t.Fatalf("missing %q in %s", part, rendered)
		}
	}
	if strings.Contains(rendered, "\\n") {
		t.Fatalf("source double-escaped: %s", rendered)
	}
}
func TestReadableRelationsPreserveMissingAndTruncatedSourceSignals(t *testing.T) {
	value := map[string]any{"symbols": []map[string]any{
		{"name": "User", "path": "app.py", "line": 3, "source": "class User:\n    pass\n", "source_truncated": true},
		{"name": "Other", "path": "other.py", "line": 9, "source_unavailable": "no enclosing LSP declaration"},
	}}
	rendered, ok := renderAgentSourceResponse("search_symbols", value)
	if !ok {
		t.Fatal("source renderer failed")
	}
	if !strings.Contains(rendered, "source truncated") && !strings.Contains(rendered, "Source truncated") {
		t.Fatalf("missing truncation marker: %s", rendered)
	}
	if !strings.Contains(rendered, "Source unavailable: no enclosing LSP declaration") {
		t.Fatalf("missing unavailable marker: %s", rendered)
	}
}
func TestSearchCanRequestSourceAndRelationsChooseTheLine(t *testing.T) {
	byName := map[string]definition{}
	for _, d := range definitions() {
		byName[d.name] = d
	}
	search := byName["search_symbols"].schema["properties"].(map[string]any)
	if _, ok := search["include_source"]; !ok {
		t.Fatal("search_symbols missing include_source")
	}
	for _, name := range []string{"get_definition", "find_references", "find_implementations", "get_incoming_calls"} {
		p := byName[name].schema["properties"].(map[string]any)
		if _, ok := p["relation_view"]; ok {
			t.Fatalf("%s still asks the caller to choose relation_view", name)
		}
	}
}
