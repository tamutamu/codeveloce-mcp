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

func TestRealSemanticRenameAcrossLanguages(t *testing.T) {
	if os.Getenv("SIMPLE_LSP_REAL_LSP") != "1" {
		t.Skip("requires full real-LSP environment")
	}
	cases := []struct {
		name, profile, binary, setupName, setupContent, defName, defContent, refName, refContent, oldName, newName string
		args                                                                                                       []string
	}{
		{
			name: "typescript", profile: "typescript-javascript", binary: "typescript-language-server", args: []string{"--stdio"},
			setupName: "tsconfig.json", setupContent: `{"compilerOptions":{"strict":true,"moduleResolution":"Bundler","module":"ESNext"},"include":["*.ts"]}`,
			defName: "a.ts", defContent: "export function OldName(): number { return 1; }\n",
			refName: "b.ts", refContent: "import { OldName } from './a';\nexport const value = OldName();\n",
			oldName: "OldName", newName: "NewName",
		},
		{
			name: "python", profile: "python", binary: "pyright-langserver", args: []string{"--stdio"},
			setupName: "pyrightconfig.json", setupContent: `{"include":["."]}`,
			defName: "a.py", defContent: "def old_name() -> int:\n    return 1\n",
			refName: "b.py", refContent: "from a import old_name\nvalue = old_name()\n",
			oldName: "old_name", newName: "new_name",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := exec.LookPath(tc.binary); err != nil {
				t.Skipf("%s is not installed", tc.binary)
			}
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, tc.setupName), []byte(tc.setupContent), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, tc.defName), []byte(tc.defContent), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, tc.refName), []byte(tc.refContent), 0o600); err != nil {
				t.Fatal(err)
			}
			server := config.Server{Command: tc.binary, Args: tc.args, Directory: "."}
			if tc.name == "typescript" {
				if path := os.Getenv("SIMPLE_LSP_TSSERVER_PATH"); path != "" {
					server.InitializationOptions = map[string]any{"tsserver": map[string]any{"path": path}}
				}
			}
			ws, err := workspace.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			engine := New(ws, config.Runtime{RequestTimeout: 30 * time.Second, MaxResults: 100, Servers: map[string][]config.Server{tc.profile: {server}}})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				engine.Sessions.Shutdown(ctx)
			})
			// The first reference query must include unopened files even when
			// the caller specifies a source position rather than a symbol_path.
			// Without a warm-up name, Pyright only returned a local reference.
			column := strings.Index(strings.Split(tc.defContent, "\n")[0], tc.oldName) + 2
			byPosition, err := engine.Relationship(context.Background(), "find_references", "textDocument/references", "references", map[string]any{
				"path": tc.defName, "line": 1, "column": column, "include_declaration": true,
			})
			if err != nil {
				t.Fatalf("cross-file position references: %v", err)
			}
			positionLocations, _ := byPosition["locations"].([]core.Location)
			if len(positionLocations) < 2 {
				t.Fatalf("initial position-based references omitted unopened files: %#v", byPosition)
			}

			references, err := engine.Relationship(context.Background(), "find_references", "textDocument/references", "references", map[string]any{
				"path": tc.defName, "symbol_path": tc.oldName, "include_declaration": true,
			})
			if err != nil {
				t.Fatalf("cross-file references: %v", err)
			}
			locations, _ := references["locations"].([]core.Location)
			if len(locations) < 2 {
				t.Fatalf("project warm-up missed unopened references: %#v", references)
			}

			incoming, err := engine.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{
				"path": tc.defName, "symbol_path": tc.oldName,
			})
			if err != nil {
				t.Fatalf("cross-file incoming calls: %v", err)
			}
			calls, _ := incoming["calls"].([]any)
			if len(calls) < 1 {
				t.Fatalf("project warm-up missed unopened callers: %#v", incoming)
			}

			preview, err := engine.RenameSymbol(context.Background(), map[string]any{
				"path": tc.defName, "symbol_path": tc.oldName, "new_name": tc.newName,
			})
			if err != nil {
				t.Fatalf("rename preview: %v", err)
			}
			if preview["file_count"].(int) < 2 || preview["edit_count"].(int) < 2 {
				t.Fatalf("cross-file rename preview = %#v", preview)
			}
			applied, err := engine.RenameSymbol(context.Background(), map[string]any{
				"path": tc.defName, "symbol_path": tc.oldName, "new_name": tc.newName, "apply": true,
			})
			if err != nil {
				t.Fatalf("rename apply: %v", err)
			}
			if applied["applied"] != true {
				t.Fatalf("rename not applied: %#v", applied)
			}
			for _, name := range []string{tc.defName, tc.refName} {
				content, err := os.ReadFile(filepath.Join(root, name))
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(content), tc.oldName) || !strings.Contains(string(content), tc.newName) {
					t.Fatalf("%s semantic rename incomplete in %s: %s", tc.name, name, content)
				}
			}
		})
	}

	t.Run("typescript_path_alias_project_semantics", func(t *testing.T) {
		if _, err := exec.LookPath("typescript-language-server"); err != nil {
			t.Skip("typescript-language-server is not installed")
		}
		root := t.TempDir()
		if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
			t.Fatal(err)
		}
		tsconfig := `{"compilerOptions":{"strict":true,"moduleResolution":"Bundler","module":"ESNext","paths":{"@/*":["./src/*"]}},"include":["src"]}`
		if err := os.WriteFile(filepath.Join(root, "tsconfig.json"), []byte(tsconfig), 0o600); err != nil {
			t.Fatal(err)
		}
		files := map[string]string{
			"src/theme.ts": `export const useTheme = () => ({ theme: "light" })` + "\n",
			"src/a.ts":     `import { useTheme } from "@/theme"` + "\n" + `export const A = () => useTheme().theme` + "\n",
			"src/b.ts":     `import { useTheme } from "@/theme"` + "\n" + `export const B = () => useTheme().theme` + "\n",
		}
		for name, content := range files {
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		server := config.Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Directory: "."}
		if path := os.Getenv("SIMPLE_LSP_TSSERVER_PATH"); path != "" {
			server.InitializationOptions = map[string]any{"tsserver": map[string]any{"path": path}}
		}
		ws, err := workspace.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		engine := New(ws, config.Runtime{RequestTimeout: 30 * time.Second, MaxResults: 100, Servers: map[string][]config.Server{"typescript-javascript": {server}}})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			engine.Sessions.Shutdown(ctx)
		})
		target := map[string]any{"path": "src/theme.ts", "symbol_path": "useTheme", "include_declaration": true, "limit": 100}
		references, err := engine.Relationship(context.Background(), "find_references", "textDocument/references", "references", target)
		if err != nil {
			t.Fatalf("path-alias references: %v", err)
		}
		locations, _ := references["locations"].([]core.Location)
		if len(locations) < 5 {
			t.Fatalf("TypeScript project semantic prime missed path-alias references: %#v", references)
		}
		preview, err := engine.RenameSymbol(context.Background(), map[string]any{
			"path": "src/theme.ts", "symbol_path": "useTheme", "new_name": "useAppTheme",
		})
		if err != nil {
			t.Fatalf("path-alias rename preview: %v", err)
		}
		if preview["file_count"].(int) < 3 || preview["edit_count"].(int) < 5 {
			t.Fatalf("TypeScript project semantic prime produced partial rename: %#v", preview)
		}
	})

}
