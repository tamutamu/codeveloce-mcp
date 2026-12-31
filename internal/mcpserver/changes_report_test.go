package mcpserver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func editedFile(path, before, after string) changeFile {
	b, a := sourceLines(before), sourceLines(after)
	var edits [][4]int
	for i := range b {
		if b[i] != a[i] {
			edits = append(edits, [4]int{i, i + 1, i, i + 1})
		}
	}
	return changeFile{Path: path, Status: "modified", Before: b, After: a, Edits: edits}
}

// Lines on which only one name changes the same way are grouped, so a person
// reads the rest first. A changed value or keyword is never such a line.
func TestRenamedLinesAreGrouped(t *testing.T) {
	files := []changeFile{
		editedFile("a.go", "x := load(1)\ny := load(2)\n", "x := fetch(1)\ny := fetch(2)\n"),
		editedFile("b.go", "z := load(3)\nretries := 3\n", "z := fetch(3)\nretries := 5\n"),
		editedFile("c.go", "a = true\nb = true\nc = true\n", "a = false\nb = false\nc = false\n"),
		editedFile("d.go", "v = min(1)\n", "v = max(1)\n"),
	}
	groups := groupRenames(files)
	want := []renameGroup{{Before: "load", After: "fetch", Lines: 3, Files: []string{"a.go", "b.go"}}}
	if !reflect.DeepEqual(groups, want) {
		t.Fatalf("groups = %+v", groups)
	}
	var only []bool
	for _, f := range files {
		only = append(only, f.RenameOnly)
	}
	if !reflect.DeepEqual(only, []bool{true, false, false, false}) {
		t.Errorf("rename only = %v", only)
	}
}

func TestChangeReportNeedsWhatAndWhy(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := tools.New(ws, config.Runtime{})
	var store changeStore
	file := filepath.Join(root, "a.txt")
	if err := os.WriteFile(file, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.run(context.Background(), e, map[string]any{"paths": []string{"a.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"base": snap["snapshot"], "output": "r.html", "what": "changed it"}
	if _, err := store.run(context.Background(), e, args); err == nil || !strings.Contains(err.Error(), "why") {
		t.Fatalf("without why: %v", err)
	}
	args["why"], args["unchecked"] = "理由です", "not run on Windows"
	out, err := store.run(context.Background(), e, args)
	if err != nil {
		t.Fatal(err)
	}
	// No Git repository: that is said, not shown as a clean check.
	if text, _ := out["checks"].(string); !strings.Contains(text, "not checked") {
		t.Errorf("checks = %v", out["checks"])
	}
	html, _ := os.ReadFile(filepath.Join(root, "r.html"))
	for _, want := range []string{"changed it", "理由です", "not run on Windows"} {
		if !strings.Contains(string(html), want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestRealChangeReportListsWhatWasMissed(t *testing.T) {
	if os.Getenv("CODEVELOCE_REAL_LSP") == "" {
		t.Skip("set CODEVELOCE_REAL_LSP=1")
	}
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.org/m\n\ngo 1.23\n")
	write("lib.go", "package m\n\nfunc Load() int { return 1 }\n")
	write("use.go", "package m\n\nvar A = Load()\n")
	write("other.go", "package m\n\nfunc Other() int { return 1 }\n\nvar B = Other()\n")
	for _, a := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.name=T", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "base"}} {
		if b, err := exec.Command("git", append([]string{"-C", root}, a...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s", b)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := tools.New(ws, config.Runtime{Workspace: root, RequestTimeout: 30 * time.Second, MaxResults: 100,
		Servers: map[string][]config.Server{"go": {{Command: "gopls", Directory: "."}}}})
	t.Cleanup(func() { e.Sessions.Shutdown(context.Background()) })
	write("lib.go", "package m\n\nfunc Load() string { return \"1\" }\n\nvar bad int = Load()\n")
	write("other.go", "package m\n\nfunc Other() int { return 2 }\n\nvar B = Other()\n")
	var def definition
	for _, d := range definitions() {
		if d.name == "visualize_changes" {
			def = d
		}
	}
	// Through the catalog: the review takes its own lock.
	done := make(chan error, 1)
	var out map[string]any
	go func() {
		var err error
		out, err = def.call(context.Background(), e, map[string]any{"base": "HEAD", "paths": []string{"lib.go"}, "output": "r.html", "what": "w", "why": "y"})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(90 * time.Second):
		t.Fatal("report did not return")
	}
	html, _ := os.ReadFile(filepath.Join(root, "r.html"))
	// Load's caller was not edited; Other is not part of this report.
	if !strings.Contains(string(html), `"use.go"`) || strings.Contains(string(html), "Other (other.go") {
		t.Errorf("findings: %v\n%s", out["checks"], html[strings.Index(string(html), "const report="):][:900])
	}
	if text := out["checks"].(string); !strings.Contains(text, "1 error") || !strings.Contains(text, "1 use") {
		t.Errorf("checks = %q", text)
	}
	if _, ok := out["meta"].(core.Meta); ok {
		t.Error("the report's own result is not a partial list")
	}
}

func TestFileWithAnErrorIsNotMarkedNameOnly(t *testing.T) {
	files := []changeFile{{Path: "a.ts", RenameOnly: true}, {Path: "b.ts", RenameOnly: true}}
	changeChecks{Errors: []changeFinding{{Path: "b.ts", Line: 3}}}.keepErrorFiles(files)
	if !files[0].RenameOnly || files[1].RenameOnly {
		t.Fatalf("name only = %v, %v; want true, false", files[0].RenameOnly, files[1].RenameOnly)
	}
}
