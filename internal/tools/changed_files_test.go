package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestChangedFilesReadsAnyNameAndSkipsOwnReports(t *testing.T) {
	root := t.TempDir()
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("設定.ts", "export const a = 1\n")
	git("init", "-q")
	git("config", "core.quotepath", "true") // the default, which a user setting may hide
	git("add", ".")
	git("commit", "-qm", "base")
	write("設定.ts", "export const a = 2\n")
	write("新規.ts", "export const b = 1\n")
	write("page.html", "<!doctype html><title>Shop</title>")
	write("report.html", "<!doctype html>\n<title>Changes · codeveloce</title>")
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := (&Engine{WS: ws}).changedFiles(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	want := []string{"page.html", "新規.ts", "設定.ts"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("changed files = %q, want %q", got, want)
	}
}
