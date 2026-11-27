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

	"github.com/tamutamu/simple-lsp-mcp/internal/config"
	"github.com/tamutamu/simple-lsp-mcp/internal/core"
	"github.com/tamutamu/simple-lsp-mcp/internal/workspace"
)

func TestSemanticSourceLimitKeepsAllPositions(t *testing.T) {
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

	query := map[string]any{
		"path": "target.py", "line": 1, "column": 6,
		"relation_view":       "source",
		"include_declaration": false,
	}
	result, err := e.Relationship(ctx, "find_references", "textDocument/references", "references", query)
	if err != nil {
		t.Fatal(err)
	}
	hits := result["locations"].([]core.Location)
	if len(hits) != 9 {
		t.Fatalf("lost semantic reference positions (8 calls plus import): %d of 9: %#v", len(hits), hits)
	}
	if result["meta"].(core.Meta).Truncated {
		t.Fatal("location list was unexpectedly truncated")
	}
	included, omitted, unavailable := 0, 0, 0
	for _, loc := range hits {
		if loc.Source != "" {
			included++
		}
		if loc.SourceOmitted == "source_limit" {
			omitted++
		}
		if loc.SourceUnavailable != "" {
			unavailable++
		}
	}
	if included != 5 || omitted != 3 || unavailable != 1 {
		t.Fatalf("body limit must count actual code, not un-enrichable imports: included=%d omitted=%d unavailable=%d", included, omitted, unavailable)
	}

	all := map[string]any{
		"path": "target.py", "line": 1, "column": 6, "relation_view": "source",
		"source_limit": 20,
	}
	result, err = e.Relationship(ctx, "find_references", "textDocument/references", "references", all)
	if err != nil {
		t.Fatal(err)
	}
	hits = result["locations"].([]core.Location)
	if len(hits) != 9 {
		t.Fatalf("explicit source limit changed position count: %d", len(hits))
	}
	available := 0
	for _, loc := range hits {
		if strings.Contains(loc.Source, "return compute(") {
			available++
		} else if loc.Range.Start.Line == 1 && loc.SourceUnavailable != "" {
			// Import reference is real, but is outside any LSP declaration.
		} else {
			t.Fatalf("reference not represented accurately: %#v", loc)
		}
		if loc.SourceOmitted != "" {
			t.Fatalf("source was unexpectedly omitted: %#v", loc)
		}
	}
	if available != 8 {
		t.Fatalf("expected eight complete caller bodies, got %d", available)
	}

	limited := map[string]any{
		"path": "target.py", "line": 1, "column": 6, "relation_view": "source",
		"source_limit": 1, "limit": 3,
	}
	result, err = e.Relationship(ctx, "find_references", "textDocument/references", "references", limited)
	if err != nil {
		t.Fatal(err)
	}
	hits = result["locations"].([]core.Location)
	if len(hits) != 3 || !result["meta"].(core.Meta).Truncated {
		t.Fatalf("explicit location limit not honored: %#v", result)
	}
	included, omitted, unavailable = 0, 0, 0
	for _, loc := range hits {
		if loc.Source != "" {
			included++
		}
		if loc.SourceOmitted != "" {
			omitted++
		}
		if loc.SourceUnavailable != "" {
			unavailable++
		}
	}
	if included != 1 || omitted != 1 || unavailable != 1 {
		t.Fatalf("different limits were not independent: included=%d omitted=%d unavailable=%d", included, omitted, unavailable)
	}

	_, err = e.Relationship(ctx, "find_references", "textDocument/references", "references",
		map[string]any{"path": "target.py", "line": 1, "column": 6, "relation_view": "source", "source_limit": -1})
	if err == nil {
		t.Fatal("negative source_limit should be rejected")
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
		if v, _ := x["source"].(string); v != "" || x["source_omitted"] != nil {
			t.Fatalf("a prefix query must stay locations: %#v", x)
		}
	}
	one, err := e.SearchSymbols(ctx, map[string]any{
		"language": "python", "query": "worker_0", "include_source": true,
	})
	if err != nil {
		t.Fatal(err)
	}
	included, omitted := 0, 0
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

	file, err := e.DocumentSymbols(ctx, map[string]any{"path": "worker.py", "include_source": true})
	if err != nil {
		t.Fatal(err)
	}
	outline := file["symbols"].([]any)
	if len(outline) != 8 || file["meta"].(core.Meta).Truncated {
		t.Fatalf("complete outline lost declarations: %#v", file)
	}
	included, omitted = 0, 0
	for _, raw := range outline {
		x := raw.(map[string]any)
		if v, _ := x["source"].(string); v != "" {
			included++
		}
		if x["source_omitted"] == "source_limit" {
			omitted++
		}
	}
	if included != 5 || omitted != 3 {
		t.Fatalf("file outline/implementation split broken: %d source %d omitted", included, omitted)
	}

	full, err := e.DocumentSymbols(ctx, map[string]any{
		"path": "worker.py", "include_source": true, "source_limit": 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range full["symbols"].([]any) {
		x := raw.(map[string]any)
		if v, _ := x["source"].(string); v == "" {
			t.Fatalf("body missing: %#v", x)
		}
	}
	limited, err := e.DocumentSymbols(ctx, map[string]any{
		"path": "worker.py", "include_source": true, "limit": 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(limited["symbols"].([]any)) != 3 || !limited["meta"].(core.Meta).Truncated {
		t.Fatalf("explicit document outline limit not honored: %#v", limited)
	}
}
