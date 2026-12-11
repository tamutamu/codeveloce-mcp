package tools

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestDependentFilesFindsImporters(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":                    "module example.com/m\n",
		"src/router.ts":             "export interface Router {}\n",
		"src/router/trie.ts":        "import type { Router } from '../router'\n",
		"src/router/index.ts":       "export * from './trie'\n",
		"src/app.ts":                "import { x } from './router/index.js'\nconst y = await import(\"./other\")\n",
		"src/unrelated.ts":          "import { routerLike } from './routerish'\n",
		"src/test.spec.ts":          "const r = require('./router')\n",
		"pkg/a/a.go":                "package a\n",
		"pkg/a/b.go":                "package a\n",
		"pkg/c/c.go":                "package c\n\nimport (\n\t\"fmt\"\n\t\"example.com/m/pkg/a\"\n)\n\nfunc F() {}\n",
		"pkg/c/uses_field.go":       "package c\n\nfunc H(x T) { x.a.Method() }\n",
		"pkg/d/d.go":                "package d\n\nfunc G() { _ = \"example.com/m/pkg/a\" }\n",
		"py/lib/util.py":            "X = 1\n",
		"py/main.py":                "from py.lib.util import X\n",
		"py/lib/__init__.py":        "from .util import X as X\n",
		"py/lib/sub/deep.py":        "from .. import (\n    other,  # first\n    util,\n)\n",
		"py/lib/sub/unrelated.py":   "from . import util\nimport os, sys\n",
		"py/via_init.py":            "from py.lib import X\n",
		"py/tail.py":                "import lib.util as u\n",
		"py/modname.py":             "from py.lib import util\n",
		"py/other.py":               "from py.lib.utility import X\nimport utilx\n",
		"node_modules/x/index.ts":   "import '../../src/router'\n",
		"src/deep/nested/client.ts": "export { a } from \"../../router\"\n",
	}
	for rel, body := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{Workspace: ws.Root()})

	got := e.dependentFiles([]string{"src/router.ts"})
	want := []string{"src/deep/nested/client.ts", "src/router/trie.ts", "src/test.spec.ts"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("router.ts dependents = %v, want %v", got, want)
	}
	got = e.dependentFiles([]string{"src/router/trie.ts"})
	// index.ts re-exports trie.ts, so the importer of index.ts follows it.
	if !reflect.DeepEqual(got, []string{"src/router/index.ts", "src/app.ts"}) {
		t.Fatalf("trie.ts dependents = %v", got)
	}
	got = e.dependentFiles([]string{"src/router/index.ts"})
	if !reflect.DeepEqual(got, []string{"src/app.ts"}) {
		t.Fatalf("index.ts dependents = %v", got)
	}
	got = e.dependentFiles([]string{"pkg/a/a.go"})
	if !reflect.DeepEqual(got, []string{"pkg/a/b.go", "pkg/c/c.go", "pkg/c/uses_field.go"}) {
		t.Fatalf("go dependents = %v", got)
	}
	got = e.dependentFiles([]string{"py/lib/util.py"})
	if !reflect.DeepEqual(got, []string{"py/lib/__init__.py", "py/lib/sub/deep.py", "py/main.py", "py/modname.py", "py/tail.py", "py/via_init.py"}) {
		t.Fatalf("python dependents = %v", got)
	}
}
