package mcpserver

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestVisualizeChanges(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if data, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%s %v", data, err)
		}
	}
	write := func(name, txt string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(txt), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	write("a b.go", "old\nkeep\n")
	write("deleted", "gone\n")
	write("unrelated", "private\n")
	git("add", ".")
	git("-c", "user.name=Test", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "commit", "-qm", "base")
	write("a b.go", "new\nkeep\n")
	git("add", "a b.go")
	write("a b.go", "new\nkeep\nlast")
	if err := os.Remove(filepath.Join(root, "deleted")); err != nil {
		t.Fatal(err)
	}
	write("created", "</script><script>oops()</script>\n")
	write("unrelated", "do-not-embed\n")
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := tools.New(ws, config.Runtime{})
	var def definition
	for _, d := range definitions() {
		if d.name == "visualize_changes" {
			def = d
		}
	}
	if def.call == nil {
		t.Fatal("missing visualize_changes")
	}
	args := map[string]any{"base": "HEAD", "paths": []string{"a b.go", "created", "deleted"}, "output": "demo.html", "what": "w", "why": "y", "notes": []map[string]any{
		{"path": "a b.go", "line": 3, "text": "choice </script><script>oops()</script>"},
		{"path": "deleted", "side": "before", "line": 1, "text": "removed"},
	}}
	call := func() error { _, err := def.call(context.Background(), engine, args); return err }
	if err := call(); err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(filepath.Join(root, "demo.html"))
	if err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"choice", "removed", "gone", "last", "old", "new"} {
		if !strings.Contains(string(html), word) {
			t.Errorf("missing %s", word)
		}
	}
	for _, word := range []string{"</script><script>oops", "do-not-embed"} {
		if strings.Contains(string(html), word) {
			t.Errorf("leaked %s", word)
		}
	}
	if call() == nil {
		t.Fatal("overwrote report")
	}
	args["output"] = "bad.html"
	args["notes"] = []map[string]any{{"path": "deleted", "line": 1, "text": "wrong side"}}
	if call() == nil {
		t.Fatal("accepted invalid note")
	}
	delete(args, "notes")
	write("binary", "\x00data")
	for _, bad := range []string{"binary", "../escape", "*", "missing", ".git/config"} {
		args["paths"] = []string{bad}
		if call() == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "bad.html")); !os.IsNotExist(err) {
		t.Fatal("invalid report written")
	}
}

func TestVisualizeChangesTurn(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := tools.New(ws, config.Runtime{})
	var store changeStore
	ctx := context.WithValue(context.Background(), changeSessionKey{}, new(mcp.ServerSession))
	write := func(text string) {
		if err := os.WriteFile(filepath.Join(root, "work.go"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	snapshot := func() string {
		out, err := store.run(ctx, engine, map[string]any{"paths": []string{"work.go", "new.go"}})
		if err != nil {
			t.Fatal(err)
		}
		return out["snapshot"].(string)
	}
	write("local edits\n")
	first := snapshot()
	write("turn one\n")
	second := snapshot()
	write("turn two\n")
	args := map[string]any{"base": second, "output": "two.html", "what": "w", "why": "y"}
	if _, err := store.run(ctx, engine, args); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, "two.html"))
	if err != nil || !strings.Contains(string(data), "turn one") || !strings.Contains(string(data), "turn two") || strings.Contains(string(data), "local edits") {
		t.Fatal("wrong turn baseline")
	}
	args["base"] = first
	args["output"] = "other.html"
	other := context.WithValue(ctx, changeSessionKey{}, new(mcp.ServerSession))
	if _, err := store.run(other, engine, args); err == nil {
		t.Fatal("another session used the snapshot")
	}
	if _, err := new(changeStore).run(ctx, engine, args); err == nil {
		t.Fatal("accepted unknown snapshot")
	}
	if _, err := store.run(ctx, engine, args); err != nil {
		t.Fatal(err)
	}
}

func TestChangeRanges(t *testing.T) {
	for _, tc := range []struct {
		before, after string
		want          [4]int
	}{
		{"", "a\n", [4]int{0, 0, 0, 1}},
		{"a\nb\n", "a\n", [4]int{1, 2, 1, 1}},
		{"a\n", "a", [4]int{0, 1, 0, 1}},
		{"a\nb\n", "a\nx\ny\n", [4]int{1, 2, 1, 3}},
	} {
		edits, err := changeRanges(context.Background(), t.TempDir(), tc.before, tc.after)
		if err != nil || len(edits) != 1 || edits[0] != tc.want {
			t.Fatalf("%q -> %q: %v, %v", tc.before, tc.after, edits, err)
		}
	}
}

// The report is read by people who may not know Japanese; only the text the
// caller supplies may be in another language.
func TestChangeReportInterfaceIsEnglish(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := tools.New(ws, config.Runtime{})
	var store changeStore
	ctx := context.WithValue(context.Background(), changeSessionKey{}, new(mcp.ServerSession))
	file := filepath.Join(root, "work.go")
	if err := os.WriteFile(file, []byte("old\n"), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := store.run(ctx, engine, map[string]any{"paths": []string{"work.go"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("new\n"), 0600); err != nil {
		t.Fatal(err)
	}
	args := map[string]any{"base": snap["snapshot"], "what": "w", "why": "y", "output": "out.html", "notes": []map[string]any{{"path": "work.go", "line": 1, "text": "why"}}}
	if _, err := store.run(ctx, engine, args); err != nil {
		t.Fatal(err)
	}
	html, err := os.ReadFile(filepath.Join(root, "out.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(html), `<html lang="en">`) {
		t.Error("report does not declare English")
	}
	for i, line := range strings.Split(string(html), "\n") {
		if strings.ContainsFunc(line, func(r rune) bool {
			return unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Han) || r == '\u3000' || r >= '\uff01' && r <= '\uff5e'
		}) {
			t.Errorf("line %d is not English: %s", i+1, line)
		}
	}
}
