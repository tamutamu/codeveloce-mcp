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

// Hono-style solution tsconfigs put production sources in a build project that
// excludes *.test.ts, and tests in a separate spec project. find_references
// must still return test edit sites: agents rename and update call sites there.
func TestReferencesIncludeTestProjectFiles(t *testing.T) {
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server is not installed")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"tsconfig.json": `{
  "files": [],
  "references": [
    { "path": "./tsconfig.build.json" },
    { "path": "./tsconfig.spec.json" }
  ]
}`,
		"tsconfig.build.json": `{
  "compilerOptions": {"strict": true, "module": "ESNext", "moduleResolution": "Bundler"},
  "include": ["src/**/*.ts"],
  "exclude": ["src/**/*.test.ts"]
}`,
		"tsconfig.spec.json": `{
  "compilerOptions": {"strict": true, "module": "ESNext", "moduleResolution": "Bundler", "noEmit": true},
  "include": ["src"]
}`,
		"src/util.ts":      "export function joinRoute(base: string, path: string): string {\n  return base + path\n}\n",
		"src/app.ts":       "import { joinRoute } from \"./util\"\nexport function mount(base: string) {\n  return joinRoute(base, \"/\")\n}\n",
		"src/util.test.ts": "import { joinRoute } from \"./util\"\n\ntest(\"joins\", () => {\n  expect(joinRoute(\"/\", \"a\")).toBe(\"/a\")\n})\n",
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
	engine := New(ws, config.Runtime{RequestTimeout: 45 * time.Second, MaxResults: 100, Servers: map[string][]config.Server{"typescript-javascript": {server}}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		engine.Sessions.Shutdown(ctx)
	})

	got, err := engine.Relationship(context.Background(), "find_references", "textDocument/references", "references", map[string]any{
		"path": "src/util.ts", "symbol_path": "joinRoute", "relation_view": "lines",
	})
	if err != nil {
		t.Fatal(err)
	}
	locs, _ := got["locations"].([]core.Location)
	var paths []string
	sawTest, sawApp := false, false
	for _, loc := range locs {
		paths = append(paths, loc.Path)
		if strings.HasSuffix(loc.Path, "util.test.ts") {
			sawTest = true
		}
		if strings.HasSuffix(loc.Path, "app.ts") {
			sawApp = true
		}
	}
	if !sawApp {
		t.Fatalf("missing production reference among %#v", paths)
	}
	if !sawTest {
		t.Fatalf("missing test-project reference among %#v", paths)
	}
}
