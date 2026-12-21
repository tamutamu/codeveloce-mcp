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

func TestSearchSourceMaxLines(t *testing.T) {
	got, err := searchSourceMaxLines(map[string]any{})
	if err != nil || got != defaultSymbolSourceLines {
		t.Fatalf("default = %d, %v", got, err)
	}
	if _, err := searchSourceMaxLines(map[string]any{"max_lines": maxSymbolSourceLines + 1}); err == nil {
		t.Fatal("invalid max_lines accepted")
	}
	got, err = searchSourceMaxLines(map[string]any{"max_lines": 3})
	if err != nil || got != 3 {
		t.Fatalf("explicit max_lines = %d, %v", got, err)
	}
}

func TestLocationPreviewsUseRealPyrightDefinitionAndReferences(t *testing.T) {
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
		map[string]any{"path": "app.py", "line": 4, "column": 13, "relation_view": "lines"})
	if err != nil {
		t.Fatal(err)
	}
	defs := result["locations"].([]core.Location)
	if len(defs) == 0 || defs[0].Path != "math_util.py" {
		t.Fatalf("definition mismatch: %#v", defs)
	}
	if !strings.Contains(defs[0].Preview, "def compute(v: int)") {
		t.Fatalf("definition preview absent: %#v", defs[0])
	}

	result, err = engine.Relationship(ctx, "find_references", "textDocument/references", "references",
		map[string]any{"path": "math_util.py", "line": 1, "column": 6, "relation_view": "lines", "include_declaration": false})
	if err != nil {
		t.Fatal(err)
	}
	references := result["locations"].([]core.Location)
	foundCaller := false
	for _, loc := range references {
		if loc.Path == "app.py" && strings.Contains(loc.Preview, "return compute(21)") {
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
		if loc.Preview != "" {
			t.Fatalf("locations-only mode unexpectedly returned a preview: %#v", loc)
		}
	}

}

func TestRelationSourceMissingFileDoesNotInventCode(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{})
	row := map[string]any{"path": "missing.py"}
	e.attachSearchSource(context.Background(), core.SymbolSummary{Path: "missing.py", SelectionRange: core.Range{Start: core.Position{Line: 1, Column: 1}}}, row, 80)
	if row["source"] != "" || row["source_unavailable"] == nil {
		t.Fatalf("missing file should report missing source: %#v", row)
	}
}
