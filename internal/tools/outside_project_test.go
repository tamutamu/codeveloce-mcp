package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

// Files the project configuration leaves out (scripts/, build/, tool
// configuration) use the project's code too. Until 0.21 such a use was missing
// from a list labelled complete, and the text search below the list said it
// was "not a use of this symbol". Hono's build/build.ts was missed that way.

func relationPaths(t *testing.T, e *Engine, name, path, symbol string) ([]string, map[string]any) {
	t.Helper()
	method := map[string]string{"find_references": "references", "find_implementations": "implementation"}[name]
	out, err := e.Relationship(context.Background(), name, "textDocument/"+method, method, map[string]any{"path": path, "symbol_path": symbol, "relation_view": "lines"})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, loc := range out["locations"].([]core.Location) {
		got = append(got, fmt.Sprintf("%s:%d", loc.Path, loc.Range.Start.Line))
	}
	slices.Sort(got)
	return got, out
}

func TestRealReferencesOutsideTheTypeScriptProject(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"tsconfig.json":     `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["src/**/*.ts"]}`,
		"src/lib.ts":        "export function load(n: number): number {\n  return n\n}\nexport interface Store {\n  get(): number\n}\n",
		"src/use.ts":        "import { load, Store } from './lib'\nexport const a = load(1)\nexport const fake: Store = {\n  get: () => 2,\n}\nexport const list: Store[] = []\nexport const empty = {} as Store\n",
		"scripts/run.ts":    "import { load, Store } from '../src/lib'\nexport class Disk implements Store {\n  get() {\n    return load(2)\n  }\n}\nexport const memory: Store = { get: () => 1 }\n",
		"scripts/helper.ts": "export function helper(): number {\n  return 1\n}\n",
		"scripts/main.ts":   "import { helper } from './helper'\nexport function main() {\n  return helper()\n}\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	if got, out := relationPaths(t, e, "find_references", "src/lib.ts", "load"); !slices.Equal(got, []string{"scripts/run.ts:1", "scripts/run.ts:4", "src/use.ts:1", "src/use.ts:2"}) {
		t.Errorf("references of load: %v %v", got, out["text_mentions"])
	}
	if got, _ := relationPaths(t, e, "find_references", "scripts/helper.ts", "helper"); !slices.Equal(got, []string{"scripts/main.ts:1", "scripts/main.ts:3"}) {
		t.Errorf("references of helper: %v", got)
	}
	// tsserver answers implementations and callers from one project; the
	// projects of the other users have to be asked too.
	if got, out := relationPaths(t, e, "find_implementations", "src/lib.ts", "Store"); !slices.Equal(got, []string{"scripts/run.ts:2", "scripts/run.ts:7", "src/use.ts:3"}) || !out["meta"].(core.Meta).Complete {
		t.Errorf("implementations of Store: %v %+v", got, out["meta"])
	}
	if got, meta := callerPlaces(t, e, "src/lib.ts", "load"); !slices.Equal(got, []string{"Disk.get scripts/run.ts:4", "use.ts src/use.ts:2"}) && !slices.Equal(got, []string{"Disk.get scripts/run.ts:4", "src/use.ts src/use.ts:2"}) || !meta.Complete {
		t.Errorf("callers of load: %q %+v", got, meta)
	}
	// Nothing outside uses it: complete.
	writeWorkspaceFile(t, root, "src/quiet.ts", "export function quiet(): number {\n  return 1\n}\nexport const q = quiet()\n")
	out, err := e.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{"path": "src/quiet.ts", "symbol_path": "quiet"})
	if err != nil || !out["meta"].(core.Meta).Complete {
		t.Errorf("callers of quiet: %v %v", out, err)
	}
}

// callerPlaces lists "caller path:line" for every call site.
func callerPlaces(t *testing.T, e *Engine, path, symbol string) ([]string, core.Meta) {
	t.Helper()
	out, err := e.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{"path": path, "symbol_path": symbol})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	calls, _ := out["calls"].([]any)
	for _, c := range calls {
		call := c.(map[string]any)
		for _, site := range call["from_ranges"].([]core.Range) {
			got = append(got, fmt.Sprintf("%v %v:%d", call["name"], call["path"], site.Start.Line))
		}
	}
	slices.Sort(got)
	return got, out["meta"].(core.Meta)
}

// A project that leaves its tests out still has them calling the code.
func TestRealCallersInTestsTheProjectExcludes(t *testing.T) {
	e, _ := assistEngine(t, map[string]string{
		"tsconfig.json":   `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["src/**/*.ts"],"exclude":["src/**/*.test.ts"]}`,
		"src/lib.ts":      "export function load(n: number): number {\n  return n\n}\n",
		"src/use.ts":      "import { load } from './lib'\nexport function use() {\n  return load(1)\n}\n",
		"src/lib.test.ts": "import { load } from './lib'\nexport function check() {\n  return load(2)\n}\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	got, meta := callerPlaces(t, e, "src/lib.ts", "load")
	if !slices.Equal(got, []string{"check src/lib.test.ts:3", "use src/use.ts:3"}) || !meta.Complete {
		t.Errorf("callers of load: %q %+v", got, meta)
	}
}

// A name that hundreds of files of the project spell is not a reason to stop:
// the server already has those files.
func TestRealReferencesToACommonNameAreComplete(t *testing.T) {
	for name, c := range map[string]struct {
		session, server, lib, use string
		ext                       string
		args                      []string
		files                     map[string]string
	}{
		"typescript": {"typescript-javascript", "typescript-language-server", "export function load(): number {\n  return 1\n}\n",
			"import { load } from './lib'\nexport const v%d = load()\n", ".ts", []string{"--stdio"},
			map[string]string{"tsconfig.json": `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["src/**/*.ts"]}`}},
		"go": {"go", "gopls", "package src\n\nfunc load() int { return 1 }\n",
			"package src\n\nvar v%d = load()\n", ".go", nil, map[string]string{"go.mod": "module example.org/m\n\ngo 1.23\n"}},
		"python": {"python", "pyright-langserver", "def load() -> int:\n    return 1\n",
			"from src.lib import load\n\nV%d = load()\n", ".py", []string{"--stdio"},
			map[string]string{"pyrightconfig.json": `{"include":["src"]}`, "src/__init__.py": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			c.files["src/lib"+c.ext] = c.lib
			for i := range projectWarmMaxMatches + 40 {
				c.files[fmt.Sprintf("src/u%03d%s", i, c.ext)] = fmt.Sprintf(c.use, i)
			}
			e, _ := assistEngine(t, c.files, c.session, c.server, c.args...)
			ctx, apply := WithWarmReport(context.Background())
			out, err := e.Relationship(ctx, "find_references", "textDocument/references", "references", map[string]any{"path": "src/lib" + c.ext, "symbol_path": "load", "limit": 2000})
			if err != nil {
				t.Fatal(err)
			}
			apply(out)
			uses := 0
			for _, loc := range out["locations"].([]core.Location) {
				if loc.Path != "src/lib"+c.ext {
					uses++
				}
			}
			meta := out["meta"].(core.Meta)
			if uses < 100 || len(meta.Warnings) != 0 {
				t.Errorf("uses = %d, meta = %+v", uses, meta)
			}
		})
	}
}

func namesUnchecked(out map[string]any, place string) bool {
	meta := out["meta"].(core.Meta)
	return !meta.Complete && strings.Contains(strings.Join(meta.Warnings, "\n"), place)
}

func TestRealReferencesOutsideThePyrightInclude(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"pyrightconfig": {"pyrightconfig.json": `{"include":["src"]}`},
		"pyproject":     {"pyproject.toml": "[project]\nname = \"p\"\n\n[tool.pyright]\ninclude = [\"src\"]\n"},
	} {
		t.Run(name, func(t *testing.T) {
			files["src/__init__.py"] = ""
			files["src/lib.py"] = "def load(n: int) -> int:\n    return n\n"
			files["src/use.py"] = "from src.lib import load\n\nA = load(1)\n"
			files["scripts/run.py"] = "from src.lib import load\n\nprint(load(2))\n"
			e, _ := assistEngine(t, files, "python", "pyright-langserver", "--stdio")
			out, err := e.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{"path": "src/lib.py", "symbol_path": "load"})
			if err != nil || !strings.Contains(fmt.Sprint(out["calls"]), "scripts/run.py") {
				t.Errorf("callers of load: %v %v", out, err)
			}
			if got, out := relationPaths(t, e, "find_references", "src/lib.py", "load"); !slices.Equal(got, []string{"scripts/run.py:1", "scripts/run.py:3", "src/use.py:1", "src/use.py:3"}) {
				t.Errorf("references of load: %v %v", got, out["text_mentions"])
			}
		})
	}
}

// gopls answers for one module. What it did not load is not known to be
// something else: it is reported as unchecked and the answer as incomplete.
func TestRealReferencesNameWhatGoplsDidNotLoad(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"go.mod":        "module example.org/m\n\ngo 1.23\n",
		"lib.go":        "package m\n\nfunc Load(n int) int { return n }\n",
		"use.go":        "package m\n\nvar A = Load(1)\n",
		"other.go":      "package m\n\ntype T struct{}\n\nfunc (T) Load() {}\n",
		"tagged.go":     "//go:build integration\n\npackage m\n\nvar B = Load(3)\n",
		"tools/go.mod":  "module example.org/m/tools\n\ngo 1.23\n\nrequire example.org/m v0.0.0\n\nreplace example.org/m => ../\n",
		"tools/main.go": "package main\n\nimport \"example.org/m\"\n\nfunc main() { println(m.Load(2)) }\n",
		"apart/go.mod":  "module example.org/apart\n\ngo 1.23\n",
		"apart/a.go":    "package apart\n\nfunc Load() {}\n",
	}, "go", "gopls")
	got, out := relationPaths(t, e, "find_references", "lib.go", "Load")
	if !slices.Equal(got, []string{"use.go:3"}) {
		t.Errorf("references = %v", got)
	}
	if meta := out["meta"].(core.Meta); meta.Complete || len(meta.Warnings) != 1 || !strings.Contains(meta.Warnings[0], "2 line(s)") {
		t.Errorf("meta = %+v", meta)
	}
	mentions := out["text_mentions"].(map[string]any)
	var unchecked []string
	for _, line := range mentions["unchecked"].(map[string]any)["lines"].([]map[string]any) {
		unchecked = append(unchecked, fmt.Sprintf("%v:%v", line["path"], line["line"]))
	}
	if !slices.Equal(unchecked, []string{"tagged.go:5", "tools/main.go:5"}) {
		t.Errorf("unchecked = %v", unchecked)
	}
	// The method T.Load, and Load of a module that does not depend on this one.
	if mentions["other_declarations"] != 2 || mentions["count"] != 0 {
		t.Errorf("mentions = %v", mentions)
	}

	calls, err := e.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{"path": "lib.go", "symbol_path": "Load"})
	if err != nil || !namesUnchecked(calls, "tools/main.go:5") {
		t.Errorf("callers = %v %v", calls, err)
	}

	git := func(args ...string) {
		t.Helper()
		if b, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=F", "-c", "user.email=f@example.invalid", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s", b)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "base")
	writeWorkspaceFile(t, root, "lib.go", "package m\n\nfunc Load(n int) int { return n + 1 }\n")
	review, err := e.ReviewChanges(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if meta := review["meta"].(core.Meta); meta.Complete || !strings.Contains(strings.Join(meta.Warnings, "\n"), "tools") {
		t.Errorf("review meta = %+v", meta)
	}
}

// A second tsconfig project is as much outside as a loose script, and the
// call graph has to name the same callers as the list.
func TestRealCallersFromAnotherTsconfigProject(t *testing.T) {
	e, _ := assistEngine(t, map[string]string{
		"tsconfig.json":       `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["src/**/*.ts"]}`,
		"tools/tsconfig.json": `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"src/lib.ts":          "export function load(n: number): number {\n  return n\n}\nexport interface Store {\n  get(): number\n}\n",
		"src/use.ts":          "import { load } from './lib'\nexport function use() {\n  return load(1)\n}\n",
		"tools/run.ts":        "import { load, Store } from '../src/lib'\nexport class Disk implements Store {\n  get() {\n    return load(2)\n  }\n}\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	got, meta := callerPlaces(t, e, "src/lib.ts", "load")
	if !slices.Equal(got, []string{"Disk.get tools/run.ts:4", "use src/use.ts:3"}) || !meta.Complete {
		t.Errorf("callers of load: %q %+v", got, meta)
	}
	if got, out := relationPaths(t, e, "find_implementations", "src/lib.ts", "Store"); !slices.Equal(got, []string{"tools/run.ts:2"}) || !out["meta"].(core.Meta).Complete {
		t.Errorf("implementations of Store: %v %+v", got, out["meta"])
	}
	graph, err := e.CallGraph(context.Background(), map[string]any{"path": "src/lib.ts", "symbol_path": "load"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, n := range graph.Nodes {
		if n.Level < 0 {
			paths = append(paths, n.Path)
		}
	}
	slices.Sort(paths)
	if !slices.Equal(paths, []string{"src/use.ts", "tools/run.ts"}) {
		t.Errorf("call graph callers: %v %v", paths, graph.Meta.Warnings)
	}
}

// Nothing watches the disk, so gopls learns of a file written after it loaded
// the module only when it is told.
func TestRealReferencesSeeAGoFileWrittenLater(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"go.mod": "module example.org/m\n\ngo 1.23\n",
		"lib.go": "package m\n\nfunc Load() int { return 1 }\n",
		"use.go": "package m\n\nvar A = Load()\n",
	}, "go", "gopls")
	if got, _ := relationPaths(t, e, "find_references", "lib.go", "Load"); !slices.Equal(got, []string{"use.go:3"}) {
		t.Fatalf("references = %v", got)
	}
	writeWorkspaceFile(t, root, "later.go", "package m\n\nvar B = Load()\n")
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, root, "sub/sub.go", "package sub\n\nimport \"example.org/m\"\n\nvar C = m.Load()\n")
	if got, _ := relationPaths(t, e, "find_references", "lib.go", "Load"); !slices.Equal(got, []string{"later.go:3", "sub/sub.go:5", "use.go:3"}) {
		t.Errorf("after new files: %v", got)
	}
}

// Rename refuses a partial result, so the cap must not count the files the
// project has already loaded.
func TestRealRenameOfACommonNameInTheProject(t *testing.T) {
	files := map[string]string{
		"tsconfig.json":  `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["src/**/*.ts"]}`,
		"src/lib.ts":     "export function load(): number {\n  return 1\n}\n",
		"scripts/run.ts": "import { load } from '../src/lib'\nexport const r = load()\n",
	}
	for i := range projectWarmMaxMatches + 40 {
		files[fmt.Sprintf("src/u%03d.ts", i)] = fmt.Sprintf("import { load } from './lib'\nexport const v%d = load()\n", i)
	}
	e, root := assistEngine(t, files, "typescript-javascript", "typescript-language-server", "--stdio")
	if _, err := e.RenameSymbol(context.Background(), map[string]any{"path": "src/lib.ts", "symbol_path": "load", "new_name": "fetch", "apply": true}); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"scripts/run.ts", "src/u000.ts", fmt.Sprintf("src/u%03d.ts", projectWarmMaxMatches+39)} {
		if data, err := os.ReadFile(filepath.Join(root, rel)); err != nil || strings.Contains(string(data), "load") {
			t.Errorf("%s: %s %v", rel, data, err)
		}
	}
}

// A tree moved into the module keeps its old times, and a file renamed after
// gopls loaded it is a new one to gopls.
func TestRealReferencesSeeMovedGoFiles(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"go.mod": "module example.org/m\n\ngo 1.23\n",
		"lib.go": "package m\n\nfunc Load() int { return 1 }\n",
		"use.go": "package m\n\nvar A = Load()\n",
	}, "go", "gopls")
	if got, _ := relationPaths(t, e, "find_references", "lib.go", "Load"); !slices.Equal(got, []string{"use.go:3"}) {
		t.Fatalf("references = %v", got)
	}
	staged := t.TempDir()
	file := filepath.Join(staged, "tree", "b", "c", "deep.go")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("package c\n\nimport \"example.org/m\"\n\nvar D = m.Load()\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	for p := file; p != staged; p = filepath.Dir(p) {
		if err := os.Chtimes(p, old, old); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(filepath.Join(staged, "tree"), filepath.Join(root, "tree")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "use.go"), filepath.Join(root, "used.go")); err != nil {
		t.Fatal(err)
	}
	if got, _ := relationPaths(t, e, "find_references", "lib.go", "Load"); !slices.Equal(got, []string{"tree/b/c/deep.go:5", "used.go:3"}) {
		t.Errorf("after the moves: %v", got)
	}
}
