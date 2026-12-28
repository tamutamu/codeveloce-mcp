package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestTargetWarmNameIsTheSourceIdentifier(t *testing.T) {
	e := &Engine{}
	for symbolPath, want := range map[string]string{
		"NewDefault":                     "NewDefault",
		"Partition.GetOrCreate":          "GetOrCreate",
		"(*Partition[K, V]).GetOrCreate": "GetOrCreate",
		"Partition/GetOrCreate":          "GetOrCreate",
		"createUser#2":                   "createUser",
	} {
		if got := e.targetWarmName(map[string]any{"symbol_path": symbolPath}); got != want {
			t.Errorf("targetWarmName(%q) = %q, want %q", symbolPath, got, want)
		}
	}
}

func TestIdentifierHitsIgnoresLongerNames(t *testing.T) {
	line := []byte("a := loggers.NewDefault(); b := NewDefaultLogger(); c := xNewDefault")
	if got := identifierHits(line, []byte("NewDefault")); got != 1 {
		t.Fatalf("hits = %d, want 1", got)
	}
}

func TestGoBuildConstrainedOnlyBeforePackageClause(t *testing.T) {
	if !goBuildConstrained([]byte("// Copyright\n\n//go:build withdeploy\n\npackage deploy\n")) {
		t.Fatal("tagged file not detected")
	}
	if goBuildConstrained([]byte("package deploy\n\n//go:build not-a-constraint\n")) {
		t.Fatal("a comment after the package clause is not a build constraint")
	}
}

// A semantic rename that left a build-tagged caller must list it. A same-named
// function in a file gopls loaded is another declaration: counted, not listed.
func TestRenameLeftoversListsOnlyFilesTheServerSkipped(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":            "module example.com/m\n\ngo 1.22\n",
		"loggers/logger.go": "package loggers\n\nfunc NewDefault() int { return 1 }\n",
		"app/app.go":        "package app\n\nimport \"example.com/m/loggers\"\n\nvar A = loggers.NewDefault()\n",
		"deploy/deploy.go":  "//go:build withdeploy\n\npackage deploy\n\nimport \"example.com/m/loggers\"\n\nvar D = loggers.NewDefault()\n",
		"fs/fs.go":          "package fs\n\nfunc NewDefault() int { return 2 }\n",
		"README.md":         "NewDefault is documented here.\n",
	}
	for name, content := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := New(ws, config.Runtime{})
	profile, err := language.FromPath("loggers/logger.go")
	if err != nil {
		t.Fatal(err)
	}
	edits := []fileEditPreview{
		{Path: "loggers/logger.go", Edits: []editPreview{{Range: core.Range{Start: core.Position{Line: 3, Column: 6}}}}},
		{Path: "app/app.go", Edits: []editPreview{{Range: core.Range{Start: core.Position{Line: 5, Column: 17}}}}},
	}
	out, ok := engine.renameLeftovers(context.Background(), profile, ws.Root(), "NewDefault", edits, nil, nil)
	if !ok {
		t.Fatal("no leftover report")
	}
	lines := out["lines"].([]map[string]any)
	if out["count"] != 1 || len(lines) != 1 || out["other_declarations"] != 1 {
		t.Fatalf("leftovers = %#v", out)
	}
	if deploy := lines[0]; deploy["path"] != "deploy/deploy.go" || deploy["line"] != 7 || deploy["build_tag"] != true {
		t.Fatalf("build-tagged caller not reported: %#v", lines)
	}
	docs, _ := out["docs"].(map[string]any)
	if docs["count"] != 1 || docs["file_count"] != 1 || len(docs["paths"].([]string)) != 1 {
		t.Fatalf("documentation mention not reported: %#v", out["docs"])
	}
	if lines, _ := docs["lines"].([]map[string]any); len(lines) != 1 || lines[0]["path"] != "README.md" || lines[0]["line"] != 1 {
		t.Fatalf("documentation line not quoted: %#v", docs["lines"])
	}
}

func TestRenameChangedLinesQuoteTheWrittenText(t *testing.T) {
	got := renameChangedLines([]plannedEditFile{
		{path: "a.ts", original: []byte("import { old } from './x'\nkeep()\nold()\n"), updated: []byte("import { next } from './x'\nkeep()\nnext()\n")},
		{path: "b.ts", original: []byte("old\n"), updated: []byte("next\nmore\n")},
	})
	lines, _ := got["lines"].([]map[string]any)
	if got["count"] != 3 || len(lines) != 3 {
		t.Fatalf("got %v", got)
	}
	if lines[0]["line"] != 1 || lines[0]["text"] != "import { next } from './x'" || lines[1]["line"] != 3 {
		t.Fatalf("changed lines: %v", lines)
	}
	if lines[2]["path"] != "b.ts" || lines[2]["line"] != nil {
		t.Fatalf("a file whose line count changed is listed by path: %v", lines[2])
	}
}

func TestClipLineCutsAtARuneBoundary(t *testing.T) {
	long := strings.Repeat("あ", 100)
	got := clipLine([]byte(long))
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "…") || len(got) > renameLeftoverLineText+len("…") {
		t.Fatalf("clipLine = %q", got)
	}
}
