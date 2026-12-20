package tools

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestTSClauseNames(t *testing.T) {
	for clause, want := range map[string][]string{
		"{ getPath }":                          {"getPath"},
		"{ a,\n  type B,\n  c as d }":          {"a", "B", "c"},
		"{ checkOptionalParameter as expand }": {"checkOptionalParameter"},
	} {
		got, all := tsClauseNames(clause)
		if all || !slices.Equal(got, want) {
			t.Errorf("%q: got %v all=%v, want %v", clause, got, all, want)
		}
	}
	// A default or namespace import takes whatever the module changed.
	for _, clause := range []string{"Hono", "* as url", "Hono, { getPath }", "{ default as Hono }"} {
		if _, all := tsClauseNames(clause); !all {
			t.Errorf("%q: not treated as everything", clause)
		}
	}
}

func TestTSAffectedReadsImportedNames(t *testing.T) {
	visible := map[string]*exportChange{
		"src/utils/url":          {names: map[string]bool{"checkOptionalParameter": true}},
		"src/router/trie-router": {names: map[string]bool{}},
	}
	for _, tc := range []struct {
		name, content string
		want          bool
	}{
		{"unchanged name", "import { getPath } from './utils/url'\n", false},
		{"changed name", "import {\n  getPath,\n  checkOptionalParameter as expand,\n} from './utils/url'\n", true},
		{"type-only changed name", "import type { checkOptionalParameter } from './utils/url'\n", true},
		{"module without type changes", "import { TrieRouter } from './router/trie-router'\n", false},
		{"namespace import", "import * as url from './utils/url'\n", true},
		{"dynamic import", "const m = await import('./utils/url')\n", true},
		{"unrelated module", "import { x } from './other'\n", false},
		{"commented import is still read", "// import { checkOptionalParameter } from './utils/url'\nimport { getPath } from './utils/url'\n", true},
	} {
		if got := tsAffected([]byte(tc.content), "src/a.ts", visible); got != tc.want {
			t.Errorf("%s: affected = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestTSReexportedPassesOnChangedNames(t *testing.T) {
	visible := map[string]*exportChange{"src/router/reg-exp-router/router": {names: map[string]bool{"RegExpRouter": true}}}
	got := tsReexported([]byte("export { RegExpRouter as Router, Other } from './router'\nexport { PreparedRegExpRouter } from './prepared-router'\n"), "src/router/reg-exp-router/index.ts", visible)
	if got.all || !got.names["Router"] || got.names["Other"] || got.names["RegExpRouter"] {
		t.Fatalf("named re-export: %+v", got)
	}
	star := tsReexported([]byte("export * from './router'\n"), "src/router/reg-exp-router/index.ts", visible)
	if star.all || !star.names["RegExpRouter"] {
		t.Fatalf("star re-export: %+v", star)
	}
	ns := tsReexported([]byte("export * as r from './router'\n"), "src/router/reg-exp-router/index.ts", visible)
	if !ns.all {
		t.Fatalf("namespace re-export: %+v", ns)
	}
	if !tsTruncated("{ a: string; ... 5 more ...; z: number }") || tsTruncated("(...paths: string[]) => string") {
		t.Fatal("truncation marker")
	}
}

func TestTSCommentOnly(t *testing.T) {
	lines := []string{"/**", " * mergePath('/a', '/b')", " */", "export const x = 1", "// note"}
	if !tsCommentOnly(lines, lineRange{1, 3}) || !tsCommentOnly(lines, lineRange{5, 5}) {
		t.Fatal("comment lines not recognized")
	}
	if tsCommentOnly(lines, lineRange{3, 4}) || tsCommentOnly(lines, lineRange{0, 1}) {
		t.Fatal("code counted as comment")
	}
}

func TestPyAffectedReadsImportedNames(t *testing.T) {
	visible := map[string]*exportChange{
		"fastapi.dependencies.models": {names: map[string]bool{"Dependant": true}},
		"fastapi.routing":             {names: map[string]bool{}},
	}
	for _, tc := range []struct {
		name, content string
		want          bool
	}{
		{"changed name", "from fastapi.dependencies.models import Dependant\n", true},
		{"unchanged name", "from fastapi.dependencies.models import ModelField\n", false},
		{"parenthesized list", "from fastapi.dependencies.models import (\n    ModelField,\n    Dependant as D,\n)\n", true},
		{"relative import", "from .models import Dependant\n", true},
		{"module without type changes", "from fastapi.routing import APIRouter\n", false},
		{"star import", "from fastapi.dependencies.models import *\n", true},
		{"module import", "import fastapi.dependencies.models as m\n", true},
		{"parent package import", "import fastapi\n", true},
		{"submodule from package", "from fastapi.dependencies import models\n", true},
		{"unrelated", "import os\nfrom typing import Any\n", false},
	} {
		if got := pyAffected([]byte(tc.content), "fastapi/dependencies/utils.py", visible); got != tc.want {
			t.Errorf("%s: affected = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestPyReexportedPassesOnBoundNames(t *testing.T) {
	visible := map[string]*exportChange{"pkg.models": {names: map[string]bool{"Dependant": true}}}
	got := pyReexported([]byte("from .models import Dependant as Dep, Other\n"), "pkg/__init__.py", visible)
	if got.all || !got.names["Dep"] || got.names["Other"] || got.names["Dependant"] {
		t.Fatalf("named re-export: %+v", got)
	}
	star := pyReexported([]byte("from .models import *\n"), "pkg/__init__.py", visible)
	if !star.names["Dependant"] {
		t.Fatalf("star re-export: %+v", star)
	}
	if pyModuleKey("pkg/sub/__init__.py") != "pkg.sub" || pyModuleKey("pkg/models.py") != "pkg.models" {
		t.Fatal("module keys")
	}
	if !pyCommentOnly([]string{"# a", "", "  # b"}, lineRange{1, 3}) || pyCommentOnly([]string{"x = 1"}, lineRange{1, 1}) {
		t.Fatal("comment lines")
	}
}

// A declaration that mentions one whose signature changed is compared next:
// its inferred type can follow it. One that does not, or one already
// compared, is not.
func TestSurfaceExpansionFollowsChangedNames(t *testing.T) {
	text := []byte("export function f() { return 1 }\nexport const g = () => f()\nexport const h = () => g()\nexport const k = 2\nexport class C {\n  m() { return f() }\n}\n")
	syms := []reviewSymbol{
		{key: "f", name: "f", line: 1, endLine: 1}, {key: "g", name: "g", line: 2, endLine: 2},
		{key: "h", name: "h", line: 3, endLine: 3}, {key: "k", name: "k", line: 4, endLine: 4},
		{key: "C", name: "C", line: 5, endLine: 7}, {key: "C.m", name: "m", line: 6, endLine: 6},
	}
	got := surfaceExpansion(map[string]bool{"f": true}, map[string]bool{"f": true}, syms, text, map[string]bool{"f": true})
	if !got["g"] || !got["C"] || !got["C.m"] || got["h"] || got["k"] || got["f"] {
		t.Fatalf("expansion = %v", got)
	}
	// Nothing changed: nothing more to compare (a body edit stops here).
	if got := surfaceExpansion(map[string]bool{}, map[string]bool{}, syms, text, map[string]bool{"f": true}); len(got) != 0 {
		t.Fatalf("expansion without a change = %v", got)
	}
}

// A changed file no dependent or other changed file names is not compared:
// a test file, typically.
func TestImportedByReadsModuleStems(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"src/utils/url.ts":      "export const f = 1\n",
		"src/utils/url.test.ts": "import { f } from './url'\n",
		"src/router.ts":         "import { f } from './utils/url'\nimport { g } from './pkg'\n",
		"src/pkg/index.ts":      "export const g = 2\n",
	}
	for rel, text := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	imported := importedBy(root, []string{"src/utils/url.ts", "src/utils/url.test.ts", "src/pkg/index.ts"}, []string{"src/router.ts"})
	if !imported("src/utils/url.ts") || !imported("src/pkg/index.ts") {
		t.Fatal("an imported module was skipped")
	}
	if imported("src/utils/url.test.ts") {
		t.Fatal("a test file nothing imports was compared")
	}
}

// An edit inside the body of a method that returns nothing cannot change
// what importers see; one touching the signature, or a body that returns a
// value now or did before, can.
func TestVoidBodyEdit(t *testing.T) {
	cur := []byte("export class R {\n  add(path: string) {\n    const o = expand(path)\n    for (const p of o.length ? o : [path]) {\n      this.insert(p)\n    }\n  }\n}\n")
	syms := []reviewSymbol{{key: "R", kind: 5, line: 1, endLine: 8}, {key: "R.add", kind: 6, line: 2, endLine: 7}}
	headNoReturn := []byte("export class R {\n  add(path: string) {\n    for (const p of expand(path) || [path]) {\n      this.insert(p)\n    }\n  }\n}\n")
	if !voidBodyEdit(syms, "R.add", []lineRange{{3, 4}}, []lineRange{{3, 3}}, cur, headNoReturn) {
		t.Fatal("a body-only edit of a void method was compared")
	}
	if voidBodyEdit(syms, "R.add", []lineRange{{2, 3}}, []lineRange{{2, 2}}, cur, headNoReturn) {
		t.Fatal("an edit of the signature line was skipped")
	}
	headReturned := []byte("export class R {\n  add(path: string) {\n    return expand(path)\n  }\n}\n")
	if voidBodyEdit(syms, "R.add", []lineRange{{3, 4}}, []lineRange{{3, 3}}, cur, headReturned) {
		t.Fatal("a body that returned a value at HEAD was skipped")
	}
	if voidBodyEdit(syms, "R", []lineRange{{3, 4}}, nil, cur, headNoReturn) {
		t.Fatal("a class was treated as a function")
	}
	py := []byte("def run(x):\n    y = x\n    print(y)\n\nz = 1\n")
	pySyms := []reviewSymbol{{key: "run", kind: 12, line: 1, endLine: 3}}
	if !voidBodyEdit(pySyms, "run", []lineRange{{2, 2}}, []lineRange{{2, 2}}, py, py) {
		t.Fatal("a Python body edit without a return was compared")
	}
}
