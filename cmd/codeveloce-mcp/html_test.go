package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRenderHTMLCallers(t *testing.T) {
	result := &mcp.CallToolResult{StructuredContent: map[string]any{
		"calls": []map[string]any{{
			"name": "caller", "path": "a.go",
			"preview":     "<script>alert(1)</script>",
			"from_ranges": []map[string]any{{"start": map[string]int{"line": 17, "column": 4}}},
		}},
		"meta": map[string]any{"complete": false, "warnings": []string{"Partial answer"}},
	}}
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

func TestRenderHTMLOutlineAndError(t *testing.T) {
	for _, tc := range []struct {
		result *mcp.CallToolResult
		wants  []string
	}{
		{&mcp.CallToolResult{StructuredContent: map[string]any{
			"path": "src.go", "outline": []map[string]any{{"name": "Foo", "line": 3, "end_line": 7, "depth": 1}},
			"meta": map[string]any{"complete": true},
		}}, []string{"File outline", "Foo", "src.go:3–7", "Complete"}},
		{&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "server unavailable"}}, IsError: true}, []string{"Tool error", "server unavailable"}},
	} {
		var out bytes.Buffer
		if err := renderHTML(&out, "file_outline", nil, tc.result); err != nil {
			t.Fatal(err)
		}
		for _, want := range tc.wants {
			if !strings.Contains(out.String(), want) {
				t.Errorf("missing %q", want)
			}
		}
	}
}

func TestHTMLFlagValidation(t *testing.T) {
	for _, args := range [][]string{{"--html", "--json", "file_outline"}, {"--html"}} {
		if err := runCall(args, &bytes.Buffer{}); err == nil {
			t.Errorf("accepted invalid arguments %v", args)
		}
	}
}
