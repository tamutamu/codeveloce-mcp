package tools

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestRealFollowDefinitionAndResolveImportsTypeScript(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["**/*.ts"]}`,
		"lib/impl.ts":   "export function work(s: string): string\nexport function work(s: number): string\nexport function work(s: string | number): string {\n  const t = String(s)\n  return bang(t.toUpperCase()) + '?'\n}\nconst bang = (v: string): string => v + '!'\n",
		"lib/index.ts":  "import { work } from './impl'\nexport const run = work\n",
		"req.ts":        "import { run } from './lib/index'\nexport class Req {\n  get(v: string) {\n    return run(v)\n  }\n}\n",
		"app.ts":        "import { Req } from './req'\nexport const out = new Req().get('x')\n",

		"utils/buffer.ts":      "export const timingSafeEqual = (a: string, b: string): boolean => a === b\n",
		"other/deep/crypto.ts": "export const timingSafeEqual = (a: string, b: string): boolean => a == b\n",
		"types.ts":             "export type Handler = () => void\n",
		"mw/existing.ts":       "import { Handler } from \"../types\";\nexport const h: Handler = () => {};\n",
		"mw/existing.test.ts":  "export const timingSafeEqual = 1\n",
		"local/notexported.ts": "const Hidden = 1\nexport const shown = Hidden\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	followed, err := e.FollowDefinition(ctx, map[string]any{"path": "app.ts", "name": "get", "line": 2})
	if err != nil {
		t.Fatalf("follow_definition: %v", err)
	}
	hops := followed["hops"].([]map[string]any)
	var chain []string
	for _, h := range hops {
		chain = append(chain, h["path"].(string)+" "+h["name"].(string)+" "+h["role"].(string))
	}
	want := []string{"req.ts get forwards to run", "lib/index.ts run forwards to work", "lib/impl.ts work implementation"}
	if !reflect.DeepEqual(chain, want) {
		t.Fatalf("chain = %q, want %q (stopped=%v)", chain, want, followed["stopped"])
	}
	if body, _ := followed["body"].(string); !strings.Contains(body, "toUpperCase") || followed["body_start"] != 3 {
		t.Fatalf("body = %q from %v, want the overload implementation", body, followed["body_start"])
	}
	helpers, _ := followed["helpers"].([]map[string]any)
	if len(helpers) != 1 || helpers[0]["name"] != "bang" || !strings.Contains(helpers[0]["body"].(string), "v + '!'") {
		t.Fatalf("helpers = %v", followed["helpers"])
	}
	if _, stopped := followed["stopped"]; stopped {
		t.Fatalf("complete chain reported a stop: %v", followed["stopped"])
	}

	resolved, err := e.ResolveImports(ctx, map[string]any{"path": "mw/new.ts", "names": []any{"timingSafeEqual", "Handler", "Hidden", "Nope"}})
	if err != nil {
		t.Fatalf("resolve_imports: %v", err)
	}
	wantLines := []string{`import type { Handler } from "../types";`, `import { timingSafeEqual } from "../utils/buffer";`}
	if got := resolved["imports"].([]string); !reflect.DeepEqual(got, wantLines) {
		t.Fatalf("imports = %q, want %q", got, wantLines)
	}
	amb, _ := resolved["ambiguous"].([]map[string]any)
	if len(amb) != 1 || amb[0]["name"] != "timingSafeEqual" || !reflect.DeepEqual(amb[0]["also"], []string{"../other/deep/crypto"}) {
		t.Fatalf("ambiguous = %v", resolved["ambiguous"])
	}
	if got := resolved["not_found"]; !reflect.DeepEqual(got, []string{"Hidden", "Nope"}) {
		t.Fatalf("not_found = %v", got)
	}

	again, err := e.ResolveImports(ctx, map[string]any{"path": "mw/existing.ts", "names": []any{"Handler"}})
	if err != nil {
		t.Fatalf("resolve_imports on existing file: %v", err)
	}
	if got := again["already_imported"]; !reflect.DeepEqual(got, []string{"Handler"}) {
		t.Fatalf("already_imported = %v (%v)", got, again)
	}

	// apply=true writes the lines; the file then type-checks.
	if err := os.WriteFile(filepath.Join(root, "mw/use.ts"), []byte("import { Handler } from \"../types\";\nexport const h: Handler = () => {};\nexport const same = timingSafeEqual('a', 'b');\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	applied, err := e.ResolveImports(ctx, map[string]any{"path": "mw/use.ts", "names": []any{"timingSafeEqual", "Handler"}, "apply": true})
	if err != nil || applied["applied"] != true {
		t.Fatalf("resolve_imports apply: %v %v", applied, err)
	}
	written, _ := os.ReadFile(filepath.Join(root, "mw/use.ts"))
	if !strings.HasPrefix(string(written), "import { Handler } from \"../types\";\nimport { timingSafeEqual } from \"../utils/buffer\";\n") {
		t.Fatalf("written:\n%s", written)
	}
	checked, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"mw/use.ts"}})
	if err != nil {
		t.Fatalf("check_errors: %v", err)
	}
	if ds := checked["diagnostics"].([]core.Diagnostic); len(ds) != 0 {
		t.Fatalf("errors after apply: %+v", ds)
	}
}
