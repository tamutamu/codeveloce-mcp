package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestTSDeclaringCandidatesPrefersSourceDeclarations(t *testing.T) {
	dir := t.TempDir()
	write := func(rel, body string) projectCandidate {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return projectCandidate{path: full, rel: rel, languageID: "typescript"}
	}
	use := write("bench/use.ts", "import { Handler } from '../src/types'\nconst h: Handler = 1\n")
	test := write("src/types.test.ts", "type Handler = string\n")
	decl := write("src/types.ts", "export type Handler<T> = (c: T) => void\n")
	member := write("src/router.ts", "class R {\n  async Handler<T>(x: T) {}\n}\n")
	got := tsDeclaringCandidates([]projectCandidate{use, test, member, decl}, "Handler", 3)
	if len(got) != 3 || got[0].rel != "src/types.ts" || got[1].rel != "src/types.test.ts" || got[2].rel != "src/router.ts" {
		t.Fatalf("anchors = %#v", got)
	}
}

// Smoke test for the anchored workspace/symbol path on a Hono-shaped solution
// tsconfig. The Hono failure itself (resolve_imports after a find_references
// warm-up missed 1-2 of 7 names in 3 of 4 calls; 0 of 4 with anchoring) did
// not reproduce on this small fixture, so this guards the path, not the bug.
func TestRealSearchFindsDeclarationAfterOtherProjectFileOpened(t *testing.T) {
	if os.Getenv("CODEVELOCE_REAL_LSP") == "" {
		t.Skip("set CODEVELOCE_REAL_LSP=1")
	}
	if _, err := exec.LookPath("typescript-language-server"); err != nil {
		t.Skip("typescript-language-server is not installed")
	}
	root := t.TempDir()
	files := map[string]string{
		"tsconfig.json":               `{"files": [], "references": [{"path": "./tsconfig.build.json"}, {"path": "./tsconfig.spec.json"}, {"path": "./runtime/tsconfig.json"}]}`,
		"tsconfig.build.json":         `{"compilerOptions": {"strict": true, "module": "ESNext", "moduleResolution": "Bundler", "composite": true}, "include": ["src/**/*.ts"], "exclude": ["src/**/*.test.ts"]}`,
		"tsconfig.spec.json":          `{"compilerOptions": {"strict": true, "module": "ESNext", "moduleResolution": "Bundler", "noEmit": true}, "include": ["src"]}`,
		"runtime/tsconfig.json":       `{"compilerOptions": {"strict": true, "module": "ESNext", "moduleResolution": "Bundler"}, "include": ["."]}`,
		"src/types.ts":                "export type MiddlewareHandler = (c: unknown) => void\n",
		"src/app.ts":                  "import type { MiddlewareHandler } from './types'\nexport const m: MiddlewareHandler = () => {}\n",
		"src/helper/cookie.ts":        "export const getCookieBench = () => 2\n",
		"src/helper/consumer.test.ts": "import { getCookieBench } from './cookie'\nexport const y = getCookieBench()\n",
		"runtime/zz.ts":               "import { getCookieBench } from '../src/helper/cookie'\n// MiddlewareHandler\nexport const z = getCookieBench()\n",
	}
	for name, content := range files {
		full := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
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
	ctx := context.Background()
	for i := range 3 {
		// Opens zbench/run.ts (another project) last.
		if _, err := engine.SearchSymbols(ctx, map[string]any{"query": "getCookieBench", "language": "typescript"}); err != nil {
			t.Fatal(err)
		}
		got, err := engine.SearchSymbols(ctx, map[string]any{"query": "MiddlewareHandler", "language": "typescript"})
		if err != nil {
			t.Fatal(err)
		}
		symbols, _ := got["symbols"].([]map[string]any)
		found := false
		for _, s := range symbols {
			if s["path"] == "src/types.ts" && s["name"] == "MiddlewareHandler" {
				found = true
			}
		}
		if !found {
			t.Fatalf("round %d: MiddlewareHandler in src/types.ts missing: %#v", i, symbols)
		}
	}
}
