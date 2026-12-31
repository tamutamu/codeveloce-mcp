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

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

// An edit breaks an importer, then is undone on disk: each check reports the
// current state (the push path once missed the importer's error and then kept
// a stale one). A package without installed dependencies is not checked.
func TestRealCheckErrorsTypeScriptFollowsEdits(t *testing.T) {
	shape := "export function area(side: number): number {\n  return side * side\n}\n"
	e, root := assistEngine(t, map[string]string{
		"package.json":       `{"name":"demo"}`,
		"node_modules/.keep": "",
		"tsconfig.json":      `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"shape.ts":           shape,
		"use.ts":             "import { area } from './shape'\nexport const a: number = area(2)\n",
		"bench/package.json": `{"dependencies":{"mitata":"^0.1.6"}}`,
		"bench/run.ts":       "import { run } from 'mitata'\nimport { area } from '../shape'\nrun(area)\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(root, "shape.ts"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check := func() map[string]any {
		t.Helper()
		got, err := e.CheckErrors(ctx, map[string]any{})
		if err != nil {
			t.Fatalf("check_errors: %v", err)
		}
		return got
	}

	write("export function area(side: number): string {\n  return String(side * side)\n}\n")
	broken := check()
	ds := broken["diagnostics"].([]core.Diagnostic)
	if len(ds) != 1 || ds[0].Path != "use.ts" || ds[0].Severity != "error" {
		t.Fatalf("broken: diagnostics = %+v", ds)
	}
	if pkgs := broken["uninstalled_dependents"].(map[string]int); pkgs["bench"] != 1 {
		t.Fatalf("uninstalled_dependents = %v", pkgs)
	}

	write(shape + "// unchanged API\n")
	if ds := check()["diagnostics"].([]core.Diagnostic); len(ds) != 0 {
		t.Fatalf("after undo: diagnostics = %+v", ds)
	}
}

// A language whose server is not installed leaves its files unchecked, named
// in a warning, instead of failing the check of the other languages.
func TestRealCheckErrorsSkipsLanguageWithoutServer(t *testing.T) {
	if os.Getenv("CODEVELOCE_REAL_LSP") == "" {
		t.Skip("set CODEVELOCE_REAL_LSP=1")
	}
	root := t.TempDir()
	for name, content := range map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"use.ts":        "export const a: number = 'x'\n",
		"tool.py":       "print(1)\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{Workspace: root, RequestTimeout: 30 * time.Second, MaxResults: 100, DiagnosticsWait: 2 * time.Second,
		Servers: map[string][]config.Server{
			"typescript-javascript": {{Command: "typescript-language-server", Args: []string{"--stdio"}, Directory: "."}},
			"python":                {{Command: "codeveloce-no-such-language-server", Directory: "."}},
		}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		e.Sessions.Shutdown(ctx)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	got, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"use.ts", "tool.py", "gone.ts"}})
	if err != nil {
		t.Fatalf("check_errors: %v", err)
	}
	ds := got["diagnostics"].([]core.Diagnostic)
	if len(ds) != 1 || ds[0].Path != "use.ts" {
		t.Fatalf("diagnostics = %+v", ds)
	}
	meta := got["meta"].(core.Meta)
	joined := strings.Join(meta.Warnings, "\n")
	if meta.Complete || !strings.Contains(joined, "1 python file(s) not checked") || !strings.Contains(joined, "no such file: gone.ts") {
		t.Fatalf("meta = %+v", meta)
	}
	if files := got["files"].([]string); len(files) != 1 || files[0] != "use.ts" {
		t.Fatalf("files = %v", files)
	}
}

// Pyright: diagnostics are pulled for opened files, so each check describes
// the files on disk, also for an importer that was not edited, and again when
// nothing changed (a second pull must not read as "no errors").
func TestRealCheckErrorsPythonFollowsEdits(t *testing.T) {
	shape := "def area(side: int) -> int:\n    return side * side\n"
	e, root := assistEngine(t, map[string]string{
		"pyproject.toml": "[project]\nname = \"demo\"\n",
		"shape.py":       shape,
		"use.py":         "from shape import area\n\ntotal: int = area(2)\n",
	}, "python", "pyright-langserver", "--stdio")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	check := func(want int) {
		t.Helper()
		got, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"shape.py", "use.py"}})
		if err != nil {
			t.Fatalf("check_errors: %v", err)
		}
		ds := got["diagnostics"].([]core.Diagnostic)
		if len(ds) != want || !got["meta"].(core.Meta).Complete {
			t.Fatalf("want %d diagnostics, got %+v, meta %+v", want, ds, got["meta"])
		}
		if want == 1 && (ds[0].Path != "use.py" || ds[0].Severity != "error") {
			t.Fatalf("diagnostics = %+v", ds)
		}
	}
	check(0)
	if err := os.WriteFile(filepath.Join(root, "shape.py"), []byte("def area(side: int) -> str:\n    return str(side * side)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	check(1)
	check(1)
	if err := os.WriteFile(filepath.Join(root, "shape.py"), []byte(shape), 0o644); err != nil {
		t.Fatal(err)
	}
	check(0)
}

// An importer's error that the committed content of the changed file also
// produces was there before the change: it is counted, not listed. The error
// the change causes in another importer is listed.
func TestRealCheckErrorsSeparatesErrorsFromBeforeTheChange(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"package.json":       `{"name":"demo"}`,
		"node_modules/.keep": "",
		"tsconfig.json":      `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"shape.ts":           "export function area(side: number): number {\n  return side * side\n}\n",
		"use.ts":             "import { area } from './shape'\nexport const a: number = area(2)\n",
		"legacy.ts":          "import { area } from './shape'\nexport const broken: number = 'already wrong'\nexport const b = area(1)\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := os.WriteFile(filepath.Join(root, "shape.ts"), []byte("export function area(side: number): string {\n  return String(side * side)\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for round := 0; round < 2; round++ {
		got, err := e.CheckErrors(ctx, map[string]any{})
		if err != nil {
			t.Fatalf("check_errors: %v", err)
		}
		ds := got["diagnostics"].([]core.Diagnostic)
		if len(ds) != 1 || ds[0].Path != "use.ts" || got["preexisting_errors"].(int) != 1 {
			t.Fatalf("round %d: diagnostics = %+v, preexisting = %v", round, ds, got["preexisting_errors"])
		}
	}
	// The overlay is gone: the server answers for the file on disk again.
	described, err := e.DescribeSymbol(ctx, map[string]any{"path": "shape.ts", "name": "area", "line": 1})
	if err != nil {
		t.Fatalf("describe_symbol: %v", err)
	}
	if hover := described["symbol"].(map[string]any)["hover"].(string); !strings.Contains(hover, "string") {
		t.Fatalf("hover after the check = %q", hover)
	}
}

// Two sessions of one daemon check at once while one of them compares with
// the committed tree: each still reports the files on disk.
func TestRealCheckErrorsConcurrentChecksSeeTheFilesOnDisk(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"package.json":       `{"name":"demo"}`,
		"node_modules/.keep": "",
		"tsconfig.json":      `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"shape.ts":           "export function area(side: number): number {\n  return side * side\n}\n",
		"use.ts":             "import { area } from './shape'\nexport const a: number = area(2)\n",
		"legacy.ts":          "import { area } from './shape'\nexport const broken: number = 'already wrong'\nexport const b = area(1)\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "shape.ts"), []byte("export function area(side: number): string {\n  return String(side * side)\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() {
			got, err := e.CheckErrors(ctx, map[string]any{})
			if err == nil {
				ds := got["diagnostics"].([]core.Diagnostic)
				if len(ds) != 1 || ds[0].Path != "use.ts" {
					err = fmt.Errorf("diagnostics = %+v", ds)
				}
			}
			errs <- err
		}()
	}
	for i := 0; i < 8; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
}

// An applied rename asks for the diagnostics its files had before the write
// only for the files reporting something afterwards. The old content is shown
// to Pyright for that, and the file on disk is checked again afterwards.
func TestRealDiagnosticsWithContentShowsTheReplacedText(t *testing.T) {
	before := "from shape import area\n\nold_error: int = 'x'\ntotal: int = area(2)\n"
	e, root := assistEngine(t, map[string]string{
		"pyproject.toml": "[project]\nname = \"demo\"\n",
		"shape.py":       "def area(side: int) -> int:\n    return side * side\n",
		"use.py":         before,
	}, "python", "pyright-langserver", "--stdio")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	rename := map[string]string{
		"shape.py": "def surface(side: int) -> int:\n    return side * side\n",
		"use.py":   "from shape import surface\n\nold_error: int = 'x'\ntotal: int = surface(2)\nnew_error: int = 'y'\n",
	}
	originals := map[string][]byte{}
	for rel, text := range rename {
		old, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Fatal(err)
		}
		originals[rel] = old
		if err := os.WriteFile(filepath.Join(root, rel), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	after, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"shape.py", "use.py"}})
	if err != nil {
		t.Fatalf("check_errors: %v", err)
	}
	if n := len(after["diagnostics"].([]core.Diagnostic)); n != 2 {
		t.Fatalf("after the rename: %+v", after["diagnostics"])
	}
	old, ok := e.DiagnosticsWithContent(ctx, originals, []string{"use.py"})
	if !ok || len(old) != 1 || old[0].Path != "use.py" || old[0].Range.Start.Line != 3 {
		t.Fatalf("before the rename: ok=%v %+v", ok, old)
	}
	// The servers see the files on disk again.
	again, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"use.py"}})
	if err != nil {
		t.Fatalf("check_errors: %v", err)
	}
	if n := len(again["diagnostics"].([]core.Diagnostic)); n != 2 {
		t.Fatalf("after the overlay: %+v", again["diagnostics"])
	}
}

// An importer is checked only when a name it imports changed its type: a
// method body edit checks none, a changed return type checks the importers
// of that function (and a namespace import), an inferred return type that
// changed counts too.
func TestRealCheckErrorsSkipsImportersWhoseImportsKeptTheirType(t *testing.T) {
	shape := "export function area(side: number): number {\n  return side * side\n}\n\nexport function label(n: number) {\n  return 'n' + n\n}\n\nexport class Box {\n  size(): number {\n    return 1\n  }\n}\n\nexport const viaLabel = () => label(3)\n"
	e, root := assistEngine(t, map[string]string{
		"package.json":       `{"name":"demo"}`,
		"node_modules/.keep": "",
		"tsconfig.json":      `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"shape.ts":           shape,
		"usesArea.ts":        "import { area } from './shape'\nexport const a: number = area(2)\n",
		"usesLabel.ts":       "import { label } from './shape'\nexport const l: string = label(2)\n",
		"usesBox.ts":         "import { Box } from './shape'\nexport const b: number = new Box().size()\n",
		"star.ts":            "import * as s from './shape'\nexport const n: number = s.area(1)\n",
		"usesVia.ts":         "import { viaLabel } from './shape'\nexport const v: string = viaLabel()\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	check := func(content string) (checked []string, skipped int, diags []core.Diagnostic) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "shape.ts"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := e.CheckErrors(ctx, map[string]any{})
		if err != nil {
			t.Fatalf("check_errors: %v", err)
		}
		for _, f := range got["files"].([]string) {
			if f != "shape.ts" {
				checked = append(checked, f)
			}
		}
		if got["dependents"].(int) != len(checked) {
			t.Fatalf("dependents = %v, files %v", got["dependents"], got["files"])
		}
		return checked, got["unaffected_dependents"].(int), got["diagnostics"].([]core.Diagnostic)
	}
	deps, skipped, diags := check(strings.Replace(shape, "return 1", "return 2", 1))
	if len(deps) != 0 || skipped != 5 || len(diags) != 0 {
		t.Fatalf("method body edit: checked %v, skipped %d, diagnostics %+v", deps, skipped, diags)
	}
	deps, skipped, diags = check(strings.Replace(shape, "area(side: number): number {\n  return side * side", "area(side: number): string {\n  return String(side * side)", 1))
	slices.Sort(deps)
	if !slices.Equal(deps, []string{"star.ts", "usesArea.ts"}) || skipped != 3 {
		t.Fatalf("return type change: checked %v, skipped %d", deps, skipped)
	}
	if len(diags) != 2 || diags[0].Path == "usesLabel.ts" || diags[1].Path == "usesLabel.ts" {
		t.Fatalf("return type change: diagnostics %+v", diags)
	}
	deps, _, _ = check(strings.Replace(shape, "return 'n' + n", "return n", 1))
	slices.Sort(deps)
	// viaLabel's own text did not change, but its inferred type follows label.
	if !slices.Equal(deps, []string{"star.ts", "usesLabel.ts", "usesVia.ts"}) {
		t.Fatalf("inferred return type change: checked %v", deps)
	}
	// The servers see the files on disk again: the hover is the current one.
	described, err := e.DescribeSymbol(ctx, map[string]any{"path": "shape.ts", "name": "label", "line": 5})
	if err != nil {
		t.Fatalf("describe_symbol: %v", err)
	}
	if hover := described["symbol"].(map[string]any)["hover"].(string); !strings.Contains(hover, "number") || strings.Contains(hover, "string") {
		t.Fatalf("hover after the check = %q", hover)
	}
}

// A short reference list carries the lines around each use and the
// declaration whose uses they are.
func TestRealFewReferencesQuoteContextAndDeclaration(t *testing.T) {
	e, _ := assistEngine(t, map[string]string{
		"package.json":       `{"name":"demo"}`,
		"node_modules/.keep": "",
		"tsconfig.json":      `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"shape.ts":           "export function area(side: number): number {\n  return side * side\n}\n",
		"use.ts":             "import { area } from './shape'\n\nconst before = 1\nexport const a: number = area(2) + before\n",
		"other.ts":           "// area of a circle\nexport const area = 3\n",
		"README.md":          "Call area(side).\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	out, err := e.Relationship(ctx, "find_references", "textDocument/references", "references", map[string]any{"path": "shape.ts", "symbol_path": "area", "relation_view": "lines"})
	if err != nil {
		t.Fatalf("find_references: %v", err)
	}
	decl, _ := out["declaration"].(map[string]any)
	if decl == nil || decl["path"] != "shape.ts" || decl["start"] != 1 || decl["end"] != 3 || len(decl["lines"].([]string)) != 3 {
		t.Fatalf("declaration = %v", out["declaration"])
	}
	var use *core.Location
	for i, loc := range out["locations"].([]core.Location) {
		if loc.Path == "use.ts" && loc.Range.Start.Line == 4 {
			use = &out["locations"].([]core.Location)[i]
		}
	}
	if use == nil || !slices.Contains(use.Context, "3: const before = 1") {
		t.Fatalf("use context = %+v", out["locations"])
	}
	// The text search beyond the references: the other declaration and the
	// comment in other.ts, and the README; not the uses or the declaration.
	mentions, _ := out["text_mentions"].(map[string]any)
	docs, _ := mentions["docs"].(map[string]any)
	if mentions == nil || mentions["count"] != 2 || docs == nil || docs["count"] != 1 {
		t.Fatalf("text_mentions = %v", mentions)
	}
}

// Python: an importer is checked only when a name it imports (directly or
// through a package's __init__.py) changed its type.
func TestRealCheckErrorsSkipsPythonImportersWhoseImportsKeptTheirType(t *testing.T) {
	models := "class Dependant:\n    path: str = ''\n\n\ndef build() -> Dependant:\n    return Dependant()\n\n\ndef other() -> int:\n    return 1\n"
	e, root := assistEngine(t, map[string]string{
		"pyproject.toml":   "[project]\nname = \"demo\"\n",
		"pkg/__init__.py":  "from .models import Dependant\n",
		"pkg/models.py":    models,
		"pkg/use_dep.py":   "from pkg.models import Dependant\n\nx: str = Dependant().path\n",
		"pkg/use_other.py": "from pkg.models import other\n\ny: int = other()\n",
		"pkg/via_init.py":  "from pkg import Dependant\n\nz: str = Dependant().path\n",
	}, "python", "pyright-langserver", "--stdio")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	check := func(content string) (checked []string, diags []core.Diagnostic) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, "pkg/models.py"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := e.CheckErrors(ctx, map[string]any{})
		if err != nil {
			t.Fatalf("check_errors: %v", err)
		}
		for _, f := range got["files"].([]string) {
			if f != "pkg/models.py" {
				checked = append(checked, f)
			}
		}
		slices.Sort(checked)
		return checked, got["diagnostics"].([]core.Diagnostic)
	}
	// A body edit of other(): its type is the same, nobody is checked.
	deps, _ := check(strings.Replace(models, "return 1", "return 2", 1))
	if len(deps) != 0 {
		t.Fatalf("body edit: checked %v", deps)
	}
	// The field rename changes Dependant: its importers, also through the
	// package, are checked and report the error; use_other.py is not.
	deps, diags := check(strings.Replace(models, "    path: str", "    route_path: str", 1))
	if !slices.Equal(deps, []string{"pkg/__init__.py", "pkg/use_dep.py", "pkg/via_init.py"}) {
		t.Fatalf("field rename: checked %v", deps)
	}
	if len(diags) != 2 {
		t.Fatalf("field rename: diagnostics %+v", diags)
	}
}

// What Git prints for a change depends on the folder it runs in, the file
// names and the user's configuration. Each of these cases once made
// check_errors answer "0 errors" for an importer that no longer compiled.
func TestRealCheckErrorsFindsBrokenImportersWhateverGitPrints(t *testing.T) {
	const (
		text   = "export function name(id: number): string {\n  return 'u' + id\n}\n"
		number = "export function name(id: number): number {\n  return id\n}\n"
	)
	for _, c := range []struct {
		name, file, config string
		change             func(root string) error
	}{
		{"subfolder", "store", "", nil},
		{"mnemonic prefix", "store", "diff.mnemonicPrefix", nil},
		{"no prefix", "store", "diff.noprefix", nil},
		{"quoted name", "設定", "core.quotepath", nil},
		{"moved", "store", "", func(root string) error {
			return os.Rename(filepath.Join(root, "src/store.ts"), filepath.Join(root, "src/moved.ts"))
		}},
		{"deleted", "store", "", func(root string) error { return os.Remove(filepath.Join(root, "src/store.ts")) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, root := assistEngine(t, map[string]string{
				"tsconfig.json":         `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["src"]}`,
				"src/" + c.file + ".ts": text,
				"src/use.ts":            "import { name } from './" + c.file + "'\nexport const a: string = name(1)\n",
			}, "typescript-javascript", "typescript-language-server", "--stdio")
			// The repository starts above the workspace.
			setup := [][]string{{"init", "-q"}, {"add", filepath.Base(root)}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false", "commit", "-qm", "init"}}
			if c.config != "" {
				setup = append(setup, []string{"config", c.config, "true"})
			}
			for _, args := range setup {
				if out, err := exec.Command("git", append([]string{"-C", filepath.Dir(root)}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			if c.change == nil {
				c.change = func(root string) error {
					return os.WriteFile(filepath.Join(root, "src", c.file+".ts"), []byte(number), 0o644)
				}
			}
			if err := c.change(root); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
			defer cancel()
			for range 2 { // the second check starts from what the first left on the server
				got, err := e.CheckErrors(ctx, map[string]any{})
				if err != nil {
					t.Fatalf("check_errors: %v", err)
				}
				if ds := got["diagnostics"].([]core.Diagnostic); len(ds) != 1 || ds[0].Path != "src/use.ts" {
					t.Fatalf("diagnostics = %+v, want one in src/use.ts", ds)
				}
			}
		})
	}
}

func TestRealCheckErrorsFindsImportersOfMovedPythonModule(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"pyproject.toml":  "[tool.pyright]\n",
		"pkg/__init__.py": "",
		"pkg/store.py":    "def name(id: int) -> str:\n    return 'u'\n",
		"pkg/use.py":      "from pkg.store import name\n\na: str = name(1)\n",
	}, "python", "pyright-langserver", "--stdio")
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "-c", "commit.gpgsign=false", "commit", "-qm", "init"}} {
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	if err := os.Rename(filepath.Join(root, "pkg/store.py"), filepath.Join(root, "pkg/moved.py")); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, err := e.CheckErrors(ctx, map[string]any{})
		if err != nil {
			t.Fatalf("check_errors: %v", err)
		}
		if ds := got["diagnostics"].([]core.Diagnostic); len(ds) == 0 || ds[0].Path != "pkg/use.py" {
			t.Fatalf("diagnostics = %+v, want one in pkg/use.py", ds)
		}
	}
}
