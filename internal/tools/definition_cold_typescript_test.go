package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

// The first request to a fresh tsserver can arrive before the tsconfig project
// has loaded. A definition request then ran against an inferred project that
// could not resolve the path alias and answered with an empty, "complete"
// location list. The model reads that as "no declaration" and falls back to rg.
func TestFirstDefinitionAfterStartResolvesThroughTheProject(t *testing.T) {
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server is not installed")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	tsconfig := `{"compilerOptions":{"strict":true,"moduleResolution":"Bundler","module":"ESNext","paths":{"@/*":["./src/*"]}},"include":["src"]}`
	files := map[string]string{
		"tsconfig.json": tsconfig,
		"src/theme.ts":  "export class Theme {\n\tcurrent(): string {\n\t\treturn \"light\"\n\t}\n}\n",
		"src/a.ts":      "import { Theme } from \"@/theme\"\n\nexport const name = new Theme().current()\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	server := config.Server{Command: "typescript-language-server", Args: []string{"--stdio"}, Directory: "."}
	if path := os.Getenv("CODEVELOCE_TSSERVER_PATH"); path != "" {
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
	got, err := engine.Relationship(context.Background(), "get_definition", "textDocument/definition", "definition", map[string]any{
		"path": "src/a.ts", "line": 3, "name": "current",
	})
	if err != nil {
		t.Fatal(err)
	}
	locations, _ := got["locations"].([]core.Location)
	if len(locations) != 1 || locations[0].Path != "src/theme.ts" || locations[0].Range.Start.Line != 2 {
		t.Fatalf("first definition after start did not reach src/theme.ts line 2: %#v", got)
	}
	// A failing test names the function. The line is often wrong or absent.
	// One lookup must still reach the declaration, instead of a run of errors.
	for _, in := range []map[string]any{
		{"path": "src/a.ts", "line": 1, "name": "current"},
		{"path": "src/a.ts", "name": "current"},
	} {
		got, err = engine.Relationship(context.Background(), "get_definition", "textDocument/definition", "definition", in)
		if err != nil {
			t.Fatal(err)
		}
		locations, _ = got["locations"].([]core.Location)
		if len(locations) != 1 || locations[0].Path != "src/theme.ts" {
			t.Fatalf("definition with %v did not reach src/theme.ts: %#v", in, got)
		}
	}
}
