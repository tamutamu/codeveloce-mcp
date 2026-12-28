package tools

import (
	"context"
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

// An update of a module no file imports (an indirect one) can still change
// types other packages show. Nothing is checked for it, and that has to be
// said: "no source file imports them" alone read as safe.
func TestUncheckedDependencyUpdatesSayToBuild(t *testing.T) {
	gomod := "module example.org/m\n\ngo 1.23\n\nrequire example.org/direct v1.0.0\n\nrequire example.org/indirect v1.%d.0 // indirect\n"
	lock := `{"packages":{"node_modules/left":{"version":"1.0.0"},"node_modules/left/node_modules/deep":{"version":"%s"}}}`
	root := t.TempDir()
	write := func(rel, content string) { writeWorkspaceFile(t, root, rel, content) }
	write("go.mod", strings.Replace(gomod, "%d", "0", 1))
	write("main.go", "package main\n\nimport _ \"example.org/direct\"\n\nfunc main() {}\n")
	write("package-lock.json", strings.Replace(lock, "%s", "1.0.0", 1))
	write("pnpm-lock.yaml", "a: 1\n")
	write("a.ts", "import 'left'\n")
	commitFixture(t, root)
	write("go.mod", strings.Replace(gomod, "%d", "1", 1))
	write("package-lock.json", strings.Replace(lock, "%s", "2.0.0", 1))
	write("pnpm-lock.yaml", "a: 2\n")

	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	server := []config.Server{{Command: "unused", Directory: "."}}
	e := New(ws, config.Runtime{Workspace: root, Servers: map[string][]config.Server{"go": server, "typescript-javascript": server}})
	impact := e.dependencyImpact(context.Background(), []string{"go.mod", "package-lock.json", "pnpm-lock.yaml"})
	warnings := strings.Join(impact.warnings, "\n")
	for _, want := range []string{
		"go.mod: no source file imports example.org/indirect, so what its update changes was not checked: build the project to confirm",
		"package-lock.json: no source file imports deep, so what its update changes was not checked: build the project to confirm",
		"pnpm-lock.yaml changed: which packages it moved is not read, so their importers were not checked: build the project to confirm",
	} {
		if !strings.Contains(warnings, want) {
			t.Errorf("missing %q in\n%s", want, warnings)
		}
	}
	// A lock file is read or warned about, never reported as "not a source file".
	if len(impact.manifests) != 3 {
		t.Errorf("manifests = %v", impact.manifests)
	}
}
