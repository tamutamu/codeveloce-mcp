package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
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
