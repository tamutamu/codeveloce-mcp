package tools

import (
	"context"
	"fmt"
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
