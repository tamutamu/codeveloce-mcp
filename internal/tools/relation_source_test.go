package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestRelationSourceMaxLines(t *testing.T) {
	got, err := relationSourceMaxLines(map[string]any{}, "source")
	if err != nil || got != defaultSymbolSourceLines {
		t.Fatalf("default = %d, %v", got, err)
	}
	if _, err := relationSourceMaxLines(map[string]any{"max_lines": maxSymbolSourceLines + 1}, "source"); err == nil {
		t.Fatal("invalid max_lines accepted")
	}
	got, err = relationSourceMaxLines(map[string]any{"max_lines": 3}, "source")
	if err != nil || got != 3 {
		t.Fatalf("explicit max_lines = %d, %v", got, err)
	}
}

func TestLocationSourceUsesRealPyrightDefinitionAndReferences(t *testing.T) {
	if _, err := exec.LookPath("pyright-langserver"); err != nil {
		t.Skip("requires real Pyright")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires node")
	}
	root := t.TempDir()
	for name, source := range map[string]string{
		config.ConfigFile: "python:\n  command: pyright-langserver\n  args: [--stdio]\n",
		"math_util.py":    "def compute(v: int) -> int:\n    return v * 2\n",
		"app.py":          "from math_util import compute\n\ndef use() -> int:\n    return compute(21)\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(config.Runtime{Workspace: root, RequestTimeout: 20 * time.Second, MaxResults: 50})
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, cfg)
	defer engine.Sessions.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	result, err := engine.Relationship(ctx, "get_definition", "textDocument/definition", "definition",
		map[string]any{"path": "app.py", "line": 4, "column": 13, "relation_view": "source"})
	if err != nil {
		t.Fatal(err)
	}
	defs := result["locations"].([]core.Location)
	if len(defs) == 0 || defs[0].Path != "math_util.py" {
		t.Fatalf("definition mismatch: %#v", defs)
	}
	if !strings.Contains(defs[0].Source, "def compute(v: int)") || !strings.Contains(defs[0].Source, "return v * 2") {
		t.Fatalf("definition body absent: %#v", defs[0])
	}
	if defs[0].SourceRange == nil || defs[0].SourceRange.Start.Line != 1 {
		t.Fatalf("definition source range absent: %#v", defs[0])
	}

	result, err = engine.Relationship(ctx, "find_references", "textDocument/references", "references",
		map[string]any{"path": "math_util.py", "line": 1, "column": 6, "relation_view": "source", "include_declaration": false})
	if err != nil {
		t.Fatal(err)
	}
	references := result["locations"].([]core.Location)
	foundCaller := false
	for _, loc := range references {
		if loc.Path == "app.py" && strings.Contains(loc.Source, "def use()") && strings.Contains(loc.Source, "return compute(21)") {
			foundCaller = true
		}
	}
	if !foundCaller {
		t.Fatalf("caller source missing: %#v", references)
	}

	result, err = engine.Relationship(ctx, "get_definition", "textDocument/definition", "definition",
		map[string]any{"path": "app.py", "line": 4, "column": 13, "relation_view": "locations"})
	if err != nil {
		t.Fatal(err)
	}
	for _, loc := range result["locations"].([]core.Location) {
		if loc.Source != "" {
			t.Fatalf("locations-only mode unexpectedly returned code: %#v", loc)
		}
	}

	result, err = engine.Relationship(ctx, "get_definition", "textDocument/definition", "definition",
		map[string]any{"path": "app.py", "line": 4, "column": 13, "relation_view": "source", "max_lines": 1})
	if err != nil {
		t.Fatal(err)
	}
	defs = result["locations"].([]core.Location)
	if len(defs) == 0 || !defs[0].SourceTruncated {
		t.Fatalf("source truncation not reported: %#v", defs)
	}
}

func TestRelationSourceMissingFileDoesNotInventCode(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{})
	locations := []core.Location{{Path: "missing.py", Range: core.Range{Start: core.Position{Line: 1, Column: 1}}}}
	e.populateLocationSources(context.Background(), locations, 80)
	if locations[0].Source != "" || locations[0].SourceUnavailable == "" {
		t.Fatalf("missing file should keep location and report missing source: %#v", locations)
	}
}
