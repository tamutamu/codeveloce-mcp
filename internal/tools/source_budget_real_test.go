package tools

import (
	"context"
	"fmt"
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

func TestReferenceLinesKeepAllPositions(t *testing.T) {
	if _, err := exec.LookPath("pyright-langserver"); err != nil {
		t.Skip("requires Pyright")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}

	root := t.TempDir()
	callers := "from target import compute\n\n"
	for i := 0; i < 8; i++ {
		callers += fmt.Sprintf("def caller_%d() -> int:\n    return compute(%d)\n\n", i, i)
	}
	files := map[string]string{
		config.ConfigFile: "python:\n  command: pyright-langserver\n  args: [--stdio]\n",
		"target.py":       "def compute(value: int) -> int:\n    return value * 3\n",
		"callers.py":      callers,
	}
	for name, contents := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0600); err != nil {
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
	e := New(ws, cfg)
	defer e.Sessions.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()

	query := map[string]any{"path": "target.py", "line": 1, "column": 6, "relation_view": "lines"}
	result, err := e.Relationship(ctx, "find_references", "textDocument/references", "references", query)
	if err != nil {
		t.Fatal(err)
	}
	hits := result["locations"].([]core.Location)
	if len(hits) != 9 || result["meta"].(core.Meta).Truncated {
		t.Fatalf("lost semantic reference positions: %#v", result)
	}
	calls := 0
	for _, hit := range hits {
		if strings.Contains(hit.Preview, "return compute(") {
			calls++
		}
	}
	if calls != 8 {
		t.Fatalf("expected eight call previews, got %d", calls)
	}
	query["limit"] = 3
	result, err = e.Relationship(ctx, "find_references", "textDocument/references", "references", query)
	if err != nil {
		t.Fatal(err)
	}
	if len(result["locations"].([]core.Location)) != 3 || !result["meta"].(core.Meta).Truncated {
		t.Fatalf("reference limit not respected: %#v", result)
	}
}

func TestSemanticDiscoverySourceLimitKeepsFullOutline(t *testing.T) {
	if _, err := exec.LookPath("pyright-langserver"); err != nil {
		t.Skip("requires Pyright")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	root := t.TempDir()
	contents := ""
	for i := 0; i < 8; i++ {
		contents += fmt.Sprintf("def worker_%d() -> int:\n    return %d\n\n", i, i)
	}
	for name, data := range map[string]string{
		config.ConfigFile: "python:\n  command: pyright-langserver\n  args: [--stdio]\n",
		"worker.py":       contents,
	} {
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
	e := New(ws, cfg)
	defer e.Sessions.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()

	found, err := e.SearchSymbols(ctx, map[string]any{
		"language": "python", "query": "worker_", "include_source": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	symbols := found["symbols"].([]map[string]any)
	if len(symbols) != 8 {
		t.Fatalf("search dropped semantic names: %#v", found)
	}
	for _, x := range symbols {
		if v, _ := x["source"].(string); v != "" {
			t.Fatalf("a prefix query must stay locations: %#v", x)
		}
	}
	one, err := e.SearchSymbols(ctx, map[string]any{
		"language": "python", "query": "worker_0", "include_source": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	included := 0
	for _, x := range one["symbols"].([]map[string]any) {
		if v, _ := x["source"].(string); v != "" {
			included++
			if x["name"] != "worker_0" {
				t.Fatalf("source attached to %v", x["name"])
			}
		}
	}
	if included != 1 {
		t.Fatalf("the one exact declaration did not include its body: %#v", one)
	}
	if found["meta"].(core.Meta).Truncated {
		t.Fatal("search mistakenly reported truncated positions")
	}

	file, err := e.FileOutline(ctx, map[string]any{"path": "worker.py"})
	if err != nil {
		t.Fatal(err)
	}
	if len(file["outline"].([]map[string]any)) != 8 || file["meta"].(core.Meta).Truncated {
		t.Fatalf("complete outline lost declarations: %#v", file)
	}
}
