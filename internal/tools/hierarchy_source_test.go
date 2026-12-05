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

func TestIncomingCallLineIsTheCallSite(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.ts"), []byte("export class Column {\n  value() {\n    return target.value()\n  }\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{RequestTimeout: time.Second, MaxResults: 20})
	items := []any{map[string]any{
		"path":  "a.ts",
		"range": core.Range{Start: core.Position{Line: 2, Column: 3}, End: core.Position{Line: 2, Column: 8}},
		"from_ranges": []core.Range{{
			Start: core.Position{Line: 3, Column: 12},
			End:   core.Position{Line: 3, Column: 17},
		}},
	}}
	e.populateHierarchySources(context.Background(), items, map[string]any{"relation_view": "lines"})
	preview, _ := items[0].(map[string]any)["preview"].(string)
	if !strings.Contains(preview, "target.value()") {
		t.Fatalf("preview is the function banner, not the call: %q", preview)
	}
}

func TestHierarchyCanReturnEnclosingDeclarationSource(t *testing.T) {
	if _, err := exec.LookPath("pyright-langserver"); err != nil {
		t.Skip("requires Pyright")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	root := t.TempDir()
	src := "def caller() -> int:\n    return compute(3)\n\ndef compute(x: int) -> int:\n    return x * 4\n"
	for name, contents := range map[string]string{
		config.ConfigFile: "python:\n  command: pyright-langserver\n  args: [--stdio]\n",
		"api.py":          src,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(config.Runtime{Workspace: root, RequestTimeout: 15 * time.Second, MaxResults: 50})
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, cfg)
	defer e.Sessions.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	items := []any{map[string]any{
		"path": "api.py", "name": "caller",
		"range": core.Range{Start: core.Position{Line: 1, Column: 1}, End: core.Position{Line: 2, Column: 24}},
	}}
	e.populateHierarchySources(ctx, items, map[string]any{"relation_view": "source"})
	got := items[0].(map[string]any)
	body, ok := got["source"].(string)
	if !ok || !strings.Contains(body, "return compute(3)") {
		t.Fatalf("call hierarchy source missing: %#v", got)
	}
	if _, ok := got["source_range"].(*core.Range); !ok {
		t.Fatalf("missing LSP declaration range: %#v", got)
	}
}
