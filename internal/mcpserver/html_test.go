package mcpserver

import (
	"bytes"
	"strings"
	"testing"
)

func TestRenderHTMLCallers(t *testing.T) {
	result := map[string]any{
		"calls": []map[string]any{{
			"name": "caller", "path": "a.go",
			"preview":     "<script>alert(1)</script>",
			"from_ranges": []map[string]any{{"start": map[string]int{"line": 17, "column": 4}}},
		}},
		"meta": map[string]any{"complete": false, "warnings": []string{"Partial answer"}},
	}
	var out bytes.Buffer
	if err := renderHTML(&out, "get_incoming_calls", map[string]any{"symbol_path": "target"}, result); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<!doctype html>", "caller", "a.go", "17:4", "Calls →", "target", "Incomplete / truncated", "Partial answer", "&lt;script&gt;alert(1)&lt;/script&gt;"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(out.String(), "<script>alert(1)</script>") {
		t.Fatal("source was rendered as executable markup")
	}
}

func TestRenderHTMLOutline(t *testing.T) {
	result := map[string]any{
		"path": "src.go", "outline": []map[string]any{{"name": "Foo", "line": 3, "end_line": 7, "depth": 1}},
		"meta": map[string]any{"complete": true},
	}
	var out bytes.Buffer
	if err := renderHTML(&out, "file_outline", nil, result); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"File outline", "Foo", "src.go:3–7", "Complete"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}
