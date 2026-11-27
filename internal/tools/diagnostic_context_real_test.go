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

func TestPyrightDiagnosticsReturnCurrentCodeAndKeepEveryError(t *testing.T) {
	if _, err := exec.LookPath("pyright-langserver"); err != nil {
		t.Skip("requires pyright-langserver")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("requires node")
	}

	root := t.TempDir()
	source := filepath.Join(root, "checks.py")
	files := map[string]string{
		config.ConfigFile: "python:\n  command: pyright-langserver\n  args: [--stdio]\n",
		"checks.py":       "def first() -> int:\n    return 'wrong'\n\ndef second() -> int:\n    return 'bad'\n",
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
	cfg, err := config.Load(config.Runtime{Workspace: root, RequestTimeout: 20 * time.Second, MaxResults: 50})
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, cfg)
	defer e.Sessions.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()

	result, err := e.Diagnostics(ctx, map[string]any{
		"path": "checks.py", "relation_view": "source", "source_limit": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	ds := result["diagnostics"].([]core.Diagnostic)
	if len(ds) < 2 {
		t.Fatalf("expected at least two real Pyright errors: %#v", result)
	}
	included, omitted := 0, 0
	for _, d := range ds {
		if d.Path != "checks.py" || d.Range.Start.Line < 2 {
			t.Fatalf("invalid diagnostic: %#v", d)
		}
		if d.SourceCode != "" {
			included++
			if !strings.Contains(d.SourceCode, "def first()") && !strings.Contains(d.SourceCode, "def second()") {
				t.Fatalf("code source was not a function body: %#v", d)
			}
		}
		if d.SourceOmitted == "source_limit" {
			omitted++
		}
		if d.Source == "source_code" {
			t.Fatal("diagnostic producer incorrectly overwritten by source body")
		}
	}
	if included != 1 || omitted < 1 {
		t.Fatalf("source budget lost position information: included=%d omitted=%d diagnostics=%#v", included, omitted, ds)
	}

	lineResult, err := e.Diagnostics(ctx, map[string]any{
		"path": "checks.py", "relation_view": "lines",
	})
	if err != nil {
		t.Fatal(err)
	}
	got := lineResult["diagnostics"].([]core.Diagnostic)
	if len(got) != len(ds) {
		t.Fatalf("error count changed with line previews: %d != %d", len(got), len(ds))
	}
	for _, d := range got {
		if d.Preview == "" || !strings.Contains(d.Preview, "return") {
			t.Fatalf("missing matching code line: %#v", d)
		}
		if d.SourceCode != "" {
			t.Fatalf("line-only view unexpectedly returned whole source: %#v", d)
		}
	}

	// The next request must reflect the new on-disk text, not old editor state.
	if err := os.WriteFile(source, []byte("def first() -> int:\n    return 1\n\ndef second() -> int:\n    return 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	current, err := e.Diagnostics(ctx, map[string]any{"path": "checks.py", "relation_view": "source"})
	if err != nil {
		t.Fatal(err)
	}
	if stale := current["diagnostics"].([]core.Diagnostic); len(stale) != 0 {
		t.Fatalf("stale diagnostics after changing source: %#v", stale)
	}

	// Unscoped module-level errors have no enclosing LSP function.
	// The response must still show their precise source line.
	if err := os.WriteFile(source, []byte("broken = unknown_python_name\n"), 0600); err != nil {
		t.Fatal(err)
	}
	unscoped, err := e.Diagnostics(ctx, map[string]any{"path": "checks.py", "relation_view": "source"})
	if err != nil {
		t.Fatal(err)
	}
	unscopedErrors := unscoped["diagnostics"].([]core.Diagnostic)
	if len(unscopedErrors) == 0 {
		t.Fatal("module-level undefined name diagnostic missing")
	}
	foundPreview := false
	for _, d := range unscopedErrors {
		if d.SourceUnavailable != "" && strings.Contains(d.Preview, "unknown_python_name") {
			foundPreview = true
		}
	}
	if !foundPreview {
		t.Fatalf("source-unavailable diagnostic must preserve its actual line: %#v", unscopedErrors)
	}

	_, err = e.Diagnostics(ctx, map[string]any{"relation_view": "source"})
	if err == nil {
		t.Fatal("source without file should be rejected")
	}
	_, err = e.Diagnostics(ctx, map[string]any{"path": "checks.py", "relation_view": "source", "source_limit": -1})
	if err == nil {
		t.Fatal("invalid source_limit should be rejected")
	}
}
