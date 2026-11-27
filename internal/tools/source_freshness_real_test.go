package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/simple-lsp-mcp/internal/config"
	"github.com/tamutamu/simple-lsp-mcp/internal/core"
	"github.com/tamutamu/simple-lsp-mcp/internal/workspace"
)

func TestSemanticSourceReflectsLatestSavedFile(t *testing.T) {
	if _, err := exec.LookPath("pyright-langserver"); err != nil {
		t.Skip("requires Pyright")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	root := t.TempDir()
	sourceFile := filepath.Join(root, "model.py")
	files := map[string]string{
		config.ConfigFile: "python:\n  command: pyright-langserver\n  args: [--stdio]\n",
		"model.py":        "def calculate(n: int) -> int:\n    return n + 1\n",
		"main.py":         "from model import calculate\n\ndef run() -> int:\n    return calculate(3)\n",
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(config.Runtime{Workspace: root, RequestTimeout: 20 * time.Second, MaxResults: 100})
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, cfg)
	defer engine.Sessions.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	args := map[string]any{"path": "main.py", "line": 4, "column": 13, "relation_view": "source"}

	getBody := func() string {
		result, err := engine.Relationship(ctx, "get_definition", "textDocument/definition", "definition", args)
		if err != nil {
			t.Fatal(err)
		}
		locs := result["locations"].([]core.Location)
		if len(locs) != 1 || locs[0].Path != "model.py" {
			t.Fatalf("definition not found: %#v", locs)
		}
		return locs[0].Source
	}
	initial := getBody()
	if !strings.Contains(initial, "return n + 1") {
		t.Fatalf("incorrect initial source %q", initial)
	}
	if err := os.WriteFile(sourceFile, []byte("def calculate(n: int) -> int:\n    return n + 777\n"), 0600); err != nil {
		t.Fatal(err)
	}
	modified := getBody()
	if !strings.Contains(modified, "return n + 777") || strings.Contains(modified, "return n + 1") {
		t.Fatalf("stale source after external edit: %q", modified)
	}
}
