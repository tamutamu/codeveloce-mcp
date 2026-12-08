package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestGoBuildTagRewritesPackageLevelUses(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":                "module example.com/m\n",
		"log/log.go":            "package log\n\nfunc NewDefault() int { return 1 }\n",
		"log/tagged.go":         "//go:build extra\n\npackage log\n\nvar x = NewDefault() + other.NewDefault()\n",
		"deploy/deploy.go":      "//go:build withdeploy\n\npackage deploy\n\nimport \"example.com/m/log\"\n\nvar a = log.NewDefault()\nvar b = log.NewDefaultLogger()\n",
		"deploy/aliased.go":     "//go:build withdeploy\n\npackage deploy\n\nimport (\n\tlg \"example.com/m/log\"\n)\n\nvar c = lg.NewDefault()\nvar d = log.NewDefault()\n",
		"deploy/untagged.go":    "package deploy\n\nimport \"example.com/m/log\"\n\nvar e = log.NewDefault()\n",
		"other/noimport_tag.go": "//go:build withdeploy\n\npackage other\n\nvar f = log.NewDefault()\n",
	}
	for rel, body := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{Workspace: ws.Root()})
	decl := []byte(files["log/log.go"])
	plan := []plannedEditFile{{path: "log/log.go", original: decl}, {path: "deploy/untagged.go", original: []byte(files["deploy/untagged.go"])}}

	got := map[string]string{}
	for _, rw := range e.goBuildTagRewrites(ws.Root(), "NewDefault", "NewDefaultLogger", plan) {
		got[rw.file.path] = string(rw.file.updated)
	}
	want := map[string]string{
		"log/tagged.go":     "//go:build extra\n\npackage log\n\nvar x = NewDefaultLogger() + other.NewDefault()\n",
		"deploy/deploy.go":  "//go:build withdeploy\n\npackage deploy\n\nimport \"example.com/m/log\"\n\nvar a = log.NewDefaultLogger()\nvar b = log.NewDefaultLogger()\n",
		"deploy/aliased.go": "//go:build withdeploy\n\npackage deploy\n\nimport (\n\tlg \"example.com/m/log\"\n)\n\nvar c = lg.NewDefaultLogger()\nvar d = log.NewDefault()\n",
	}
	if len(got) != len(want) {
		t.Fatalf("rewritten files = %v", got)
	}
	for path, body := range want {
		if got[path] != body {
			t.Fatalf("%s:\n%s\nwant:\n%s", path, got[path], body)
		}
	}

	method := []plannedEditFile{{path: "log/log.go", original: []byte("package log\n\nfunc (c *C) NewDefault() int { return 1 }\n")}}
	if rw := e.goBuildTagRewrites(ws.Root(), "NewDefault", "NewDefaultLogger", method); len(rw) != 0 {
		t.Fatalf("a method's uses were rewritten: %v", rw)
	}
}
