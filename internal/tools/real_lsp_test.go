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

func TestRealGoMonorepoSearchesEveryServer(t *testing.T) {
	if os.Getenv("CODEVELOCE_REAL_LSP") != "1" && os.Getenv("CODEVELOCE_REAL_LSP") != "go" {
		t.Skip("requires real gopls")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for name, fn := range map[string]string{"a": "AlphaA", "b": "AlphaB"} {
		dir := filepath.Join(root, "apps", name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/"+name+"\n\ngo 1.26.0\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".go"), []byte("package "+name+"\nfunc "+fn+"() {}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{Workspace: root, MaxResults: 100, RequestTimeout: 30 * time.Second, Servers: map[string][]config.Server{
		"go": {{Command: "gopls", Directory: "apps/a"}, {Command: "gopls", Directory: "apps/b"}},
	}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		e.Sessions.Shutdown(ctx)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	for _, path := range []string{"apps/a/a.go", "apps/b/b.go"} {
		if _, err := e.DocumentSymbols(ctx, map[string]any{"path": path}); err != nil {
			t.Fatalf("monorepo document symbols %s: %v", path, err)
		}
	}
	// The low-level workspace tool must aggregate every configured server too.
	workspaceResult, err := e.SearchSymbols(ctx, map[string]any{"language": "go", "query": "AlphaB", "detail": "full"})
	if err != nil {
		t.Fatalf("monorepo workspace search: %v", err)
	}
	summaries, ok := workspaceResult["symbols"].([]core.SymbolSummary)
	if !ok {
		t.Fatalf("unexpected search result: %#v", workspaceResult)
	}
	foundB := false
	for _, summary := range summaries {
		if summary.Path == "apps/b/b.go" && summary.Name == "AlphaB" {
			foundB = true
		}
	}
	if !foundB {
		t.Fatalf("workspace search missed second server: %#v", workspaceResult)
	}
}

// TestRealLanguageServers drives the operations behind the six public tools
// against gopls, typescript-language-server and Pyright: search, definition
// from path + name only, references across files, incoming calls, and a
// rename preview. Every fixture declares Add in one file and calls it from
// another, so a server that answers only for open files fails.
func TestRealLanguageServers(t *testing.T) {
	if os.Getenv("CODEVELOCE_REAL_LSP") == "" {
		t.Skip("set CODEVELOCE_REAL_LSP=1 (all) or go (Go only)")
	}
	cases := []struct {
		name, language, profile, binary string
		args                            []string
		files                           map[string]string
		decl, user, caller              string
	}{
		{"go", "go", "go", "gopls", nil, map[string]string{
			"go.mod": "module example.com/fixture\n\ngo 1.26.0\n",
			"add.go": "package fixture\n\n// Add is documented: function add.\nfunc Add(a int, b int) int { return a + b }\n",
			"use.go": "package fixture\n\nfunc Twice(v int) int { return Add(v, v) }\n",
		}, "add.go", "use.go", "Twice"},
		{"typescript", "typescript", "typescript-javascript", "typescript-language-server", []string{"--stdio"}, map[string]string{
			"tsconfig.json": "{\"compilerOptions\":{\"strict\":true},\"include\":[\"*.ts\"]}\n",
			"add.ts":        "/** Add: function add. */\nexport function Add(a: number, b: number) { return a + b }\n",
			"use.ts":        "import { Add } from './add'\nexport function Twice(v: number) { return Add(v, v) }\n",
		}, "add.ts", "use.ts", "Twice"},
		{"python", "python", "python", "pyright-langserver", []string{"--stdio"}, map[string]string{
			"pyrightconfig.json": "{\"include\":[\".\"]}\n",
			"add.py":             "# def Add is documented here\ndef Add(a: int, b: int) -> int:\n    return a + b\n",
			"use.py":             "from add import Add\n\n\ndef Twice(v: int) -> int:\n    return Add(v, v)\n",
		}, "add.py", "use.py", "Twice"},
	}
	for _, tc := range cases {
		if os.Getenv("CODEVELOCE_REAL_LSP") == "go" && tc.name != "go" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			if _, err := exec.LookPath(tc.binary); err != nil {
				t.Fatalf("%s not installed: %v", tc.binary, err)
			}
			root := t.TempDir()
			for name, content := range tc.files {
				if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			ws, err := workspace.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			server := config.Server{Command: tc.binary, Args: tc.args, Directory: "."}
			if tc.name == "typescript" && os.Getenv("CODEVELOCE_TSSERVER_PATH") != "" {
				server.InitializationOptions = map[string]any{"tsserver": map[string]any{"path": os.Getenv("CODEVELOCE_TSSERVER_PATH")}}
			}
			engine := New(ws, config.Runtime{Workspace: root, RequestTimeout: 30 * time.Second, MaxResults: 100,
				Servers: map[string][]config.Server{tc.profile: {server}}})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				engine.Sessions.Shutdown(ctx)
			})
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()

			found, err := engine.SearchSymbols(ctx, map[string]any{"query": "Add"})
			if err != nil {
				t.Fatalf("search_symbols: %v", err)
			}
			if symbols, _ := found["symbols"].([]map[string]any); len(symbols) == 0 || symbols[0]["path"] != tc.decl {
				t.Fatalf("search_symbols = %#v", found)
			}

			// A doc comment above the declaration mentions "function"/"def";
			// the name alone must still resolve the declaration line.
			def, err := engine.Relationship(ctx, "get_definition", "textDocument/definition", "definition", map[string]any{"path": tc.decl, "name": "Add"})
			if err != nil {
				t.Fatalf("get_definition: %v", err)
			}
			if locs, _ := def["locations"].([]core.Location); len(locs) != 1 || locs[0].Path != tc.decl {
				t.Fatalf("get_definition = %#v", def)
			}

			refs, err := engine.Relationship(ctx, "find_references", "textDocument/references", "references", map[string]any{"path": tc.decl, "symbol_path": "Add"})
			if err != nil {
				t.Fatalf("find_references: %v", err)
			}
			sawUser := false
			for _, loc := range refs["locations"].([]core.Location) {
				sawUser = sawUser || loc.Path == tc.user
			}
			if !sawUser {
				t.Fatalf("find_references missed %s: %#v", tc.user, refs)
			}

			calls, err := engine.Hierarchy(ctx, "get_incoming_calls", map[string]any{"path": tc.decl, "symbol_path": "Add"})
			if err != nil {
				t.Fatalf("get_incoming_calls: %v", err)
			}
			sawCaller := false
			for _, item := range calls["calls"].([]any) {
				if entry, ok := item.(map[string]any); ok && strings.HasSuffix(entry["name"].(string), tc.caller) {
					sawCaller = true
				}
			}
			if !sawCaller {
				t.Fatalf("get_incoming_calls missed %s: %#v", tc.caller, calls)
			}

			preview, err := engine.RenameSymbol(ctx, map[string]any{"path": tc.decl, "symbol_path": "Add", "new_name": "Sum", "apply": false})
			if err != nil {
				t.Fatalf("rename preview: %v", err)
			}
			if files, _ := preview["file_count"].(int); files < 2 {
				t.Fatalf("rename preview did not cover both files: %#v", preview)
			}
		})
	}
}
