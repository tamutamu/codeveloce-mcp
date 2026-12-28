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

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

// A dependency update changes no source file, and used to be answered with
// "no changed source files" while the build was broken.

func commitFixture(t *testing.T, root string) {
	t.Helper()
	for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"commit", "-qm", "base"}} {
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=F", "-c", "user.email=f@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, b)
		}
	}
}

// reviewAndCheck returns the error places of check_errors and the findings and
// warnings of review_changes.
func reviewAndCheck(t *testing.T, e *Engine) (checked []string, findings []string, warnings string) {
	t.Helper()
	out, err := e.CheckErrors(context.Background(), map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range out["diagnostics"].([]core.Diagnostic) {
		if d.Severity == "error" {
			checked = append(checked, fmt.Sprintf("%s:%d", d.Path, d.Range.Start.Line))
		}
	}
	review, err := e.ReviewChanges(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range review["findings"].([]reviewFinding) {
		findings = append(findings, fmt.Sprintf("%s %s:%d", f.Kind, f.Path, f.Line))
	}
	slices.Sort(checked)
	slices.Sort(findings)
	return slices.Compact(checked), slices.Compact(findings), strings.Join(review["meta"].(core.Meta).Warnings, "\n")
}

func TestRealGoDependencyChange(t *testing.T) {
	gomod := "module example.org/app\n\ngo 1.23\n\nrequire example.org/dep v0.0.0\n\nreplace example.org/dep => ./v%d\n"
	e, root := assistEngine(t, map[string]string{
		"go.mod":    fmt.Sprintf(gomod, 1),
		"main.go":   "package main\n\nimport \"example.org/dep\"\n\nfunc main() { dep.Old() }\n",
		"other.go":  "package main\n\nfunc other() {}\n",
		"v1/go.mod": "module example.org/dep\n\ngo 1.23\n",
		"v1/dep.go": "package dep\n\nfunc Old() {}\n",
		"v2/go.mod": "module example.org/dep\n\ngo 1.23\n",
		"v2/dep.go": "package dep\n\nfunc New() {}\n",
	}, "go", "gopls")
	commitFixture(t, root)
	if checked, findings, warnings := reviewAndCheck(t, e); len(checked)+len(findings) != 0 || warnings != "" {
		t.Fatalf("clean: %v %v %q", checked, findings, warnings)
	}
	writeWorkspaceFile(t, root, "go.mod", fmt.Sprintf(gomod, 2))
	checked, findings, warnings := reviewAndCheck(t, e)
	if !slices.Equal(checked, []string{"main.go:5"}) || !slices.Equal(findings, []string{"dependency_error main.go:5"}) || warnings != "" {
		t.Errorf("after the update: %v %v %q", checked, findings, warnings)
	}
}

func TestRealTypeScriptDependencyChange(t *testing.T) {
	pkg := `{"name":"app","dependencies":{%s}}`
	e, root := assistEngine(t, map[string]string{
		".gitignore":                     "node_modules\n",
		"package.json":                   fmt.Sprintf(pkg, `"left":"^1.0.0"`),
		"tsconfig.json":                  `{"compilerOptions":{"strict":true,"module":"commonjs","moduleResolution":"node10","ignoreDeprecations":"6.0"},"include":["src/**/*.ts"]}`,
		"src/a.ts":                       "import { pad } from 'left'\nexport const a = pad('x')\n",
		"src/b.ts":                       "export const b = 1\n",
		"node_modules/left/package.json": `{"name":"left","version":"1.0.0","types":"index.d.ts"}`,
		"node_modules/left/index.d.ts":   "export declare function pad(s: string): string\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	commitFixture(t, root)
	if checked, findings, warnings := reviewAndCheck(t, e); len(checked)+len(findings) != 0 || warnings != "" {
		t.Fatalf("clean: %v %v %q", checked, findings, warnings)
	}

	// The new version is installed and needs a second argument.
	writeWorkspaceFile(t, root, "package.json", fmt.Sprintf(pkg, `"left":"^2.0.0"`))
	writeWorkspaceFile(t, root, "node_modules/left/package.json", `{"name":"left","version":"2.0.0","types":"index.d.ts"}`)
	writeWorkspaceFile(t, root, "node_modules/left/index.d.ts", "export declare function pad(s: string, width: number): string\n")
	checked, findings, warnings := reviewAndCheck(t, e)
	if !slices.Equal(checked, []string{"src/a.ts:2"}) || !slices.Equal(findings, []string{"dependency_error src/a.ts:2"}) || warnings != "" {
		t.Errorf("after the update: %v %v %q", checked, findings, warnings)
	}

	// Declared but not installed: the answer comes from the old types.
	writeWorkspaceFile(t, root, "package.json", fmt.Sprintf(pkg, `"left":"^3.0.0"`))
	if _, _, warnings := reviewAndCheck(t, e); !strings.Contains(warnings, "left") || !strings.Contains(warnings, "install") {
		t.Errorf("not installed: %q", warnings)
	}

	// Removed from package.json but still in node_modules: no type error, yet
	// the import breaks on the next clean install.
	writeWorkspaceFile(t, root, "package.json", fmt.Sprintf(pkg, ``))
	writeWorkspaceFile(t, root, "node_modules/left/index.d.ts", "export declare function pad(s: string): string\n")
	checked, findings, _ = reviewAndCheck(t, e)
	if !slices.Equal(checked, []string{"src/a.ts:1"}) || !slices.Equal(findings, []string{"dependency_error src/a.ts:1"}) {
		t.Errorf("after the removal: %v %v", checked, findings)
	}
}

func TestRealPythonDependencyRemoved(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"requirements.txt":         "typing-extensions>=4\n",
		"typing_extensions.py":     "",
		"app.py":                   "import typing_extensions\n\nX = typing_extensions\n",
		"other.py":                 "Y = 1\n",
		"sub/requirements-dev.txt": "",
	}, "python", "pyright-langserver", "--stdio")
	commitFixture(t, root)
	if err := os.Remove(filepath.Join(root, "sub/requirements-dev.txt")); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, root, "requirements.txt", "")
	checked, findings, warnings := reviewAndCheck(t, e)
	if !slices.Equal(checked, []string{"app.py:1"}) || !slices.Equal(findings, []string{"dependency_error app.py:1"}) {
		t.Errorf("after the removal: %v %v %q", checked, findings, warnings)
	}
}

// Settings and the compiler's own packages change what every file means, and
// no file imports them.
func TestRealTypeScriptSettingsChange(t *testing.T) {
	config := `{"compilerOptions":{"strict":%v},"include":["src/**/*.ts"]}`
	e, root := assistEngine(t, map[string]string{
		"tsconfig.json": fmt.Sprintf(config, false),
		"src/a.ts":      "export function f(x) {\n  return x\n}\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	commitFixture(t, root)
	writeWorkspaceFile(t, root, "tsconfig.json", fmt.Sprintf(config, true))
	checked, findings, warnings := reviewAndCheck(t, e)
	if !slices.Equal(checked, []string{"src/a.ts:1"}) || !slices.Equal(findings, []string{"dependency_error src/a.ts:1"}) || warnings != "" {
		t.Errorf("strict: %v %v %q", checked, findings, warnings)
	}
}

func TestGlobalDependencyChecksEveryFile(t *testing.T) {
	for dep, want := range map[string]bool{"typescript": true, "@types/node": true, "left": false} {
		if got := affectsEveryFile(dep, false); got != want {
			t.Errorf("%s: %v", dep, got)
		}
	}
	if affectsEveryFile("@types/left", true) {
		t.Error("types of an imported package concern its importers")
	}
}
