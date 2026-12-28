package tools

import (
	"context"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"testing"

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
		"src/use.ts":        "import { load } from './lib'\nexport const a = load(1)\n",
		"scripts/run.ts":    "import { load, Store } from '../src/lib'\nexport class Disk implements Store {\n  get() {\n    return load(2)\n  }\n}\n",
		"scripts/helper.ts": "export function helper(): number {\n  return 1\n}\n",
		"scripts/main.ts":   "import { helper } from './helper'\nexport function main() {\n  return helper()\n}\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	if got, out := relationPaths(t, e, "find_references", "src/lib.ts", "load"); !slices.Equal(got, []string{"scripts/run.ts:1", "scripts/run.ts:4", "src/use.ts:1", "src/use.ts:2"}) {
		t.Errorf("references of load: %v %v", got, out["text_mentions"])
	}
	if got, _ := relationPaths(t, e, "find_references", "scripts/helper.ts", "helper"); !slices.Equal(got, []string{"scripts/main.ts:1", "scripts/main.ts:3"}) {
		t.Errorf("references of helper: %v", got)
	}
	// tsserver lists implementations and callers of one project only: the
	// answer has to say what it leaves out, not call itself complete.
	if got, out := relationPaths(t, e, "find_implementations", "src/lib.ts", "Store"); !slices.Contains(got, "scripts/run.ts:2") && !namesUnchecked(out, "scripts/run.ts:2") {
		t.Errorf("implementations of Store: %v %+v", got, out["meta"])
	}
	out, err := e.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{"path": "src/lib.ts", "symbol_path": "load"})
	if err != nil {
		t.Fatal(err)
	}
	if text := fmt.Sprint(out["calls"]); !strings.Contains(text, "scripts/run.ts") && !namesUnchecked(out, "scripts/run.ts:4") {
		t.Errorf("callers of load: %s %+v", text, out["meta"])
	}
	// Nothing outside uses it: complete.
	writeWorkspaceFile(t, root, "src/quiet.ts", "export function quiet(): number {\n  return 1\n}\nexport const q = quiet()\n")
	out, err = e.Hierarchy(context.Background(), "get_incoming_calls", map[string]any{"path": "src/quiet.ts", "symbol_path": "quiet"})
	if err != nil || !out["meta"].(core.Meta).Complete {
		t.Errorf("callers of quiet: %v %v", out, err)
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
