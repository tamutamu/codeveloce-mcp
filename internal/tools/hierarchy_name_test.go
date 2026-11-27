package tools

import (
	"testing"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
)

func TestColumnOfNameSkipsLongerIdentifiersAndCountsTabsAsOne(t *testing.T) {
	text := []byte("package p\n\t\tif s.Language() == s.Lang() {\n")
	if got, err := columnOfName(text, 2, "Lang"); err != nil || got != 24 {
		t.Fatalf("columnOfName = %d, %v; want 24", got, err)
	}
	if _, err := columnOfName(text, 2, "Missing"); err == nil {
		t.Fatal("a name that is not on the line must be an error")
	}
}

func TestLineAndColumnOfNamePrefersTheDeclaration(t *testing.T) {
	text := []byte("import { compose } from './compose'\ncompose()\nexport const compose = () => 1\n")
	line, column, err := lineAndColumnOfName(text, "compose")
	if err != nil || line != 3 || column != 14 {
		t.Fatalf("lineAndColumnOfName = %d:%d, %v; want 3:14", line, column, err)
	}
	if _, _, err := lineAndColumnOfName(text, "missing"); err == nil {
		t.Fatal("a name that is not in the file must be an error")
	}
}

// Hono's src/compose.ts: a doc comment says "functions ... `koa-compose`"
// before the declaration. The comment line is not where compose is declared.
func TestLineAndColumnOfNameSkipsCommentsThatMentionDeclarationWords(t *testing.T) {
	text := []byte("/**\n * Compose middleware functions into a single function based on `koa-compose` package.\n */\nexport const compose = () => 1\n")
	line, column, err := lineAndColumnOfName(text, "compose")
	if err != nil || line != 4 || column != 14 {
		t.Fatalf("lineAndColumnOfName = %d:%d, %v; want 4:14", line, column, err)
	}
	py := []byte("# def helper is documented here\nx = helper()\ndef helper():\n    pass\n")
	if line, _, err := lineAndColumnOfName(py, "helper"); err != nil || line != 3 {
		t.Fatalf("python declaration line = %d, %v; want 3", line, err)
	}
	goSrc := []byte("// func Run is old\nfunc (s *Server) Run() {}\n")
	if line, _, err := lineAndColumnOfName(goSrc, "Run"); err != nil || line != 2 {
		t.Fatalf("go method line = %d, %v; want 2", line, err)
	}
}

func TestSortImplementationsPutsConcreteTypesFirstByName(t *testing.T) {
	locs := []core.Location{
		{SymbolName: "resources.genericResource", Kind: "type"},
		{SymbolName: "page.Page", Kind: "interface"},
		{Path: "x.go"},
		{SymbolName: "hugolib.targetPathsHolder", Kind: "type"},
	}
	sortImplementations(locs)
	got := []string{locs[0].SymbolName, locs[1].SymbolName, locs[2].SymbolName, locs[3].Path}
	want := []string{"hugolib.targetPathsHolder", "resources.genericResource", "page.Page", "x.go"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// resources/resource.go is package resources, not resource: the directory
// alone made agents answer resource.genericResource.
func TestGoDeclarationNamesTypesAndFuncsWithPackage(t *testing.T) {
	text := []byte("package resources\n\ntype genericResource struct {\n}\n\ntype baseResource interface {\n}\n\ntype Cache[K comparable, V any] struct{}\n\nfunc (r *genericResource) Permalink() string { return \"\" }\n\nfunc New[T any]() {}\n\nvar x = 1\n")
	for _, tc := range []struct {
		line       int
		name, kind string
	}{
		{3, "resources.genericResource", "type"},
		{6, "resources.baseResource", "interface"},
		{9, "resources.Cache", "type"},
		{11, "resources.genericResource.Permalink", "method"},
		{13, "resources.New", "function"},
		{15, "", ""},
	} {
		name, kind := goDeclaration(text, tc.line)
		if name != tc.name || kind != tc.kind {
			t.Errorf("goDeclaration(line %d) = %q, %q; want %q, %q", tc.line, name, kind, tc.name, tc.kind)
		}
	}
}

func TestGoQualifiedNameUsesPackageClauseAndReceiver(t *testing.T) {
	text := []byte("// Package paths is in hugolib/paths.\npackage paths\n\nfunc New() {}\n\nfunc (p *Paths) GetTargetLanguageBasePath() string {\n\treturn p.Lang()\n}\n\nfunc (p *Partition[K, V]) GetOrCreate(key K) {}\n\nfunc (Paths) Lang() string { return \"\" }\n")
	for _, tc := range []struct {
		line   int
		name   string
		want   string
		method bool
	}{
		{4, "New", "paths.New", false},
		{6, "GetTargetLanguageBasePath", "paths.Paths.GetTargetLanguageBasePath", true},
		{10, "GetOrCreate", "paths.Partition.GetOrCreate", true},
		{12, "Lang", "paths.Paths.Lang", true},
		{7, "Lang", "", false},
	} {
		got, method := goQualifiedName(text, tc.line, tc.name)
		if got != tc.want || method != tc.method {
			t.Errorf("goQualifiedName(line %d) = %q, %v; want %q, %v", tc.line, got, method, tc.want, tc.method)
		}
	}
}

func TestTypeScriptCallerNameIncludesTheClass(t *testing.T) {
	text := []byte("export class SubjectDatabaseEntityLoader {\n    /**\n     * Target class where column decorator is used.\n     */\n    async load() {\n        const loadSubjectGroup = async () => {\n            return 1\n        }\n    }\n}\n")
	got, method := tsQualifiedName(text, 6, "loadSubjectGroup")
	if got != "SubjectDatabaseEntityLoader.loadSubjectGroup" || !method {
		t.Fatalf("nested caller = %q, %v", got, method)
	}
	got, method = tsQualifiedName(text, 5, "load")
	if got != "SubjectDatabaseEntityLoader.load" || !method {
		t.Fatalf("method caller = %q, %v", got, method)
	}
	if got, method := tsQualifiedName(text, 1, "SubjectDatabaseEntityLoader"); got != "" || method {
		t.Fatalf("class line was qualified as %q, %v", got, method)
	}
}

// tsserver names a private member "Hono.#addRoute" already; prefixing the
// class again produced "Hono.Hono.#addRoute".
func TestTypeScriptCallerNameIsNotQualifiedTwice(t *testing.T) {
	text := []byte("class Hono {\n  #addRoute(method: string) {\n    return 1\n  }\n}\n")
	if got, _ := tsQualifiedName(text, 2, "Hono.#addRoute"); got != "Hono.#addRoute" {
		t.Fatalf("qualified name = %q", got)
	}
}
