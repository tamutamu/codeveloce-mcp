package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func callTestTool() *mcp.Tool {
	return &mcp.Tool{Name: "resolve_imports", InputSchema: map[string]any{
		"type": "object",
		"properties": map[string]any{
			"path":  map[string]any{"type": "string"},
			"line":  map[string]any{"type": "integer"},
			"apply": map[string]any{"type": "boolean"},
			"names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		},
		"required": []any{"path", "names"},
	}}
}

func TestParseCallArgsCoercesBySchema(t *testing.T) {
	got, err := parseCallArgs(callTestTool(), []string{"path=a=b.ts", "line=12", "apply=true", "names=A", "names=B, C"})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"path": "a=b.ts", "line": 12, "apply": true, "names": []any{"A", "B", "C"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v want %#v", got, want)
	}
}

func TestParseCallArgsRejectsBadInput(t *testing.T) {
	for _, args := range [][]string{{"path"}, {"nope=1"}, {"line=x"}, {"apply=maybe"}} {
		if _, err := parseCallArgs(callTestTool(), args); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
}

func TestPrintToolListMarksOptionalParameters(t *testing.T) {
	var b strings.Builder
	printToolList(&b, []*mcp.Tool{callTestTool()})
	if !strings.HasPrefix(b.String(), "resolve_imports [apply] [line] names path\n") {
		t.Fatalf("list = %q", b.String())
	}
}
