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

// Cold Pyright can return [] from workspace/symbol even though a declaration
// exists on disk. Search must prepare relevant files before reporting an empty
// result, otherwise coding agents fall back to redundant textual searches.
func TestSearchSymbolsColdPyrightFindsUnopenedDefinition(t *testing.T) {
	if _, err := exec.LookPath("pyright-langserver"); err != nil {
		t.Skip("real pyright-langserver not installed")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node needed to run pyright-langserver")
	}
	root := t.TempDir()
	for name, source := range map[string]string{
		"models.py":  "class InvoiceReport:\n    total: int = 0\n",
		"service.py": "from models import InvoiceReport\n\ndef make_report() -> InvoiceReport:\n    return InvoiceReport()\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(source), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, config.ConfigFile), []byte("python:\n  command: pyright-langserver\n  args: [--stdio]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(config.Runtime{
		Workspace: root, RequestTimeout: 20 * time.Second, MaxResults: 100,
	})
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, cfg)
	defer engine.Sessions.Shutdown(context.Background())
	for _, q := range []string{"InvoiceReport", "invoicereport"} {
		t.Run(q, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			r, err := engine.SearchSymbols(ctx, map[string]any{
				"language": "python", "query": q, "detail": "full",
			})
			if err != nil {
				t.Fatalf("cold workspace semantic search failed: %v", err)
			}
			items, ok := r["symbols"].([]core.SymbolSummary)
			if !ok {
				t.Fatalf("unexpected search result: %#v", r)
			}
			if len(items) == 0 || items[0].Name != "InvoiceReport" || items[0].Path != "models.py" {
				t.Fatalf("exact matching declaration should lead search result: %#v", items)
			}
			for _, item := range items {
				if item.Name == "InvoiceReport" && item.Path == "models.py" {
					return
				}
			}
			t.Fatalf("existing unopened InvoiceReport was omitted: %#v", r)
		})
	}
}
func TestSearchSymbolPriorityPrefersExactAndTopLevel(t *testing.T) {
	cases := []struct {
		name, container string
		expected        int
	}{
		{"InvoiceReport", "", 0},
		{"InvoiceReport", "anotherFunction", 2},
		{"InvoiceReportModel", "", 3},
		{"InvoiceReportModel", "anotherFunction", 5},
		{"makeInvoiceReport", "", 6},
		{"makeInvoiceReport", "service", 7},
	}
	for _, tc := range cases {
		got := searchSymbolPriority(core.SymbolSummary{Name: tc.name, ContainerName: tc.container}, "InvoiceReport")
		if got != tc.expected {
			t.Errorf("rank(%s/%s)=%d, expected=%d", tc.container, tc.name, got, tc.expected)
		}
	}
}
func TestDiscoveryCanReturnSourceInOneLSPRequest(t *testing.T) {
	if _, err := exec.LookPath("pyright-langserver"); err != nil {
		t.Skip("requires Pyright")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires Node")
	}
	root := t.TempDir()
	files := map[string]string{
		config.ConfigFile: "python:\n  command: pyright-langserver\n  args: [--stdio]\n",
		"service.py":      "class InvoiceReport:\n    total: int = 0\n\n    def compute(self) -> int:\n        return self.total * 2\n",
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
	cfg, err := config.Load(config.Runtime{Workspace: root, RequestTimeout: 15 * time.Second, MaxResults: 40})
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, cfg)
	defer e.Sessions.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()

	result, err := e.SearchSymbols(ctx, map[string]any{"language": "python", "query": "InvoiceReport", "include_source": true})
	if err != nil {
		t.Fatal(err)
	}
	rows := result["symbols"].([]map[string]any)
	if len(rows) == 0 || rows[0]["name"] != "InvoiceReport" || !strings.Contains(rows[0]["source"].(string), "def compute(self)") {
		t.Fatalf("search did not return declaration source: %#v", rows)
	}

	doc, err := e.DocumentSymbols(ctx, map[string]any{"path": "service.py", "include_source": true})
	if err != nil {
		t.Fatal(err)
	}
	decls := doc["symbols"].([]any)
	if len(decls) == 0 || !strings.Contains(decls[0].(map[string]any)["source"].(string), "return self.total * 2") {
		t.Fatalf("document symbols did not include full body: %#v", doc)
	}
	bounded, err := e.DocumentSymbols(ctx, map[string]any{"path": "service.py", "include_source": true, "max_lines": 1})
	if err != nil {
		t.Fatal(err)
	}
	if bounded["symbols"].([]any)[0].(map[string]any)["source_truncated"] != true {
		t.Fatalf("max_lines was not enforced: %#v", bounded)
	}

	plain, err := e.DocumentSymbols(ctx, map[string]any{"path": "service.py"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := plain["symbols"].([]any)[0].(map[string]any)["source"]; ok {
		t.Fatal("source must remain opt-in")
	}
}
