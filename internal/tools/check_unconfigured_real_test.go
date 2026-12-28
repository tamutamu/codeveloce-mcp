package tools

import (
	"context"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func checkPaths(t *testing.T, e *Engine, paths ...any) ([]string, []string, map[string]any) {
	t.Helper()
	out, err := e.CheckErrors(context.Background(), map[string]any{"paths": paths})
	if err != nil {
		t.Fatal(err)
	}
	list := func(key string) (got []string) {
		ds, _ := out[key].([]core.Diagnostic)
		for _, d := range ds {
			got = append(got, d.Path)
		}
		return got
	}
	return list("diagnostics"), list("outside_project"), out
}

// tsserver checks a file that no tsconfig.json includes with default settings,
// so a script configured by another file (tsconfig.scripts.json) showed
// "Cannot find module" errors its own build does not have.
func TestRealCheckErrorsSetsApartFilesOutsideTheProject(t *testing.T) {
	e, _ := assistEngine(t, map[string]string{
		"tsconfig.json":         `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["src/**/*.ts"]}`,
		"tsconfig.scripts.json": `{"compilerOptions":{"strict":true,"module":"commonjs","paths":{"@/*":["./src/*"]}},"include":["scripts"]}`,
		"src/lib.ts":            "export function load(): number {\n  return 1\n}\n",
		"src/bad.ts":            "export const y: number = 'text'\n",
		"scripts/run.ts":        "import { load } from '@/lib'\nexport const a = load()\n",
		"scripts/broken.ts":     "export const x = (\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	errors, outside, out := checkPaths(t, e, "scripts/run.ts")
	if len(errors) != 0 || len(outside) != 1 || outside[0] != "scripts/run.ts" {
		t.Errorf("script: errors %v, outside %v: %v", errors, outside, out["diagnostics"])
	}
	// A syntax error does not depend on the settings.
	if errors, _, _ = checkPaths(t, e, "scripts/broken.ts"); len(errors) == 0 {
		t.Error("syntax error of a script was set apart")
	}
	if errors, outside, _ = checkPaths(t, e, "src/bad.ts"); len(errors) != 1 || len(outside) != 0 {
		t.Errorf("project file: errors %v, outside %v", errors, outside)
	}
}

// Without any tsconfig.json or jsconfig.json the default settings are the
// project's settings.
func TestRealCheckErrorsWithoutAnyProjectConfig(t *testing.T) {
	e, _ := assistEngine(t, map[string]string{
		"package.json": `{"name":"p"}`,
		"a.ts":         "export const y: number = 'text'\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	if errors, outside, _ := checkPaths(t, e, "a.ts"); len(errors) != 1 || len(outside) != 0 {
		t.Errorf("errors %v, outside %v", errors, outside)
	}
}
