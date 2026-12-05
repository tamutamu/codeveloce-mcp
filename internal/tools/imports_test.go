package tools

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestExportsName(t *testing.T) {
	cases := []struct {
		profile, decl, name string
		exported, typeOnly  bool
	}{
		{"typescript-javascript", "export const timingSafeEqual = async (", "timingSafeEqual", true, false},
		{"typescript-javascript", "export class HTTPException extends Error {", "HTTPException", true, false},
		{"typescript-javascript", "export type MiddlewareHandler<", "MiddlewareHandler", true, true},
		{"typescript-javascript", "export interface Env {", "Env", true, true},
		{"typescript-javascript", "export abstract class Base {", "Base", true, false},
		{"typescript-javascript", "const local = 1", "local", false, false},
		{"python", "def parse(x):", "parse", true, false},
		{"python", "def _hidden(x):", "_hidden", false, false},
		{"python", "    def method(self):", "method", false, false},
		{"go", "func Parse(s string) error {", "Parse", true, false},
		{"go", "func parse(s string) error {", "parse", false, false},
	}
	for _, c := range cases {
		exported, typeOnly := exportsName(c.profile, c.decl, c.name)
		if exported != c.exported || typeOnly != c.typeOnly {
			t.Errorf("exportsName(%s, %q) = %v, %v; want %v, %v", c.profile, c.decl, exported, typeOnly, c.exported, c.typeOnly)
		}
	}
}

func TestModuleSpecifierTypeScript(t *testing.T) {
	plain, js := importStyle{quote: "'"}, importStyle{quote: "'", extension: ".js"}
	cases := []struct {
		target, declared string
		style            importStyle
		want             string
	}{
		{"src/middleware/csrf/index.ts", "src/utils/buffer.ts", plain, "../../utils/buffer"},
		{"src/middleware/csrf/index.ts", "src/helper/cookie/index.ts", plain, "../../helper/cookie"},
		{"src/middleware/csrf/index.ts", "src/middleware/csrf/token.ts", plain, "./token"},
		{"src/a.ts", "src/b.ts", js, "./b.js"},
		{"src/a.ts", "src/lib/index.ts", js, "./lib/index.js"},
		{"src/a.ts", "node_modules/x/index.d.ts", plain, ""},
	}
	for _, c := range cases {
		if got := moduleSpecifier(nil, "typescript-javascript", c.target, c.declared, c.style); got != c.want {
			t.Errorf("moduleSpecifier(%s, %s) = %q, want %q", c.target, c.declared, got, c.want)
		}
	}
	if got := moduleSpecifier(nil, "python", "app/main.py", "app/util/text.py", plain); got != "app.util.text" {
		t.Errorf("python module = %q", got)
	}
	if got := moduleSpecifier(nil, "python", "app/main.py", "app/util/__init__.py", plain); got != "app.util" {
		t.Errorf("python package = %q", got)
	}
}

func TestImportedNames(t *testing.T) {
	text := []byte("import { a, type B, c as d } from './x'\nimport type { E } from './y'\nimport f from './z'\n")
	got := importedNames(text)
	want := map[string]bool{"a": true, "B": true, "d": true, "E": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("importedNames = %v, want %v", got, want)
	}
}

func TestImportLineFollowsStyle(t *testing.T) {
	s := importStyle{quote: `"`, semicolon: true}
	if got := s.line("typescript-javascript", "./types", []string{"Env", "Next"}, true); got != `import type { Env, Next } from "./types";` {
		t.Fatalf("line = %s", got)
	}
	if got := s.line("python", "app.util", []string{"a", "b"}, false); got != "from app.util import a, b" {
		t.Fatalf("python line = %s", got)
	}
}

func TestPathDistance(t *testing.T) {
	if near, far := pathDistance("src/a/x.ts", "src/a/y.ts"), pathDistance("src/a/x.ts", "lib/b/y.ts"); near != 0 || far != 4 {
		t.Fatalf("near=%d far=%d", near, far)
	}
}

func TestInsertImports(t *testing.T) {
	cases := []struct {
		name, profile, before, want string
	}{
		{"after last import", "typescript-javascript",
			"/** @module */\nimport { a } from './a'\nimport {\n  b,\n} from './b'\n\nexport const x = 1\n",
			"/** @module */\nimport { a } from './a'\nimport {\n  b,\n} from './b'\nimport { c } from './c'\n\nexport const x = 1\n"},
		{"after leading comment", "typescript-javascript",
			"/**\n * @module\n */\n\nexport const x = 1\n",
			"/**\n * @module\n */\nimport { c } from './c'\n\nexport const x = 1\n"},
		{"no trailing newline", "typescript-javascript",
			"import { a } from './a'",
			"import { a } from './a'\nimport { c } from './c'\n"},
		{"python", "python",
			"import os\nfrom app.x import (\n    a,\n)\n\nprint(1)\n",
			"import os\nfrom app.x import (\n    a,\n)\nimport { c } from './c'\n\nprint(1)\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.WriteFile(filepath.Join(root, "f.ts"), []byte(c.before), 0o644); err != nil {
				t.Fatal(err)
			}
			ws, err := workspace.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			e := New(ws, config.Runtime{Workspace: root})
			if err := e.insertImports(context.Background(), "f.ts", []byte(c.before), c.profile, []string{"import { c } from './c'"}); err != nil {
				t.Fatal(err)
			}
			got, _ := os.ReadFile(filepath.Join(root, "f.ts"))
			if string(got) != c.want {
				t.Fatalf("got:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}
