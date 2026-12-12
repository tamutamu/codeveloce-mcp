package tools

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestReviewDeclarations(t *testing.T) {
	input := []byte("package p\ntype Box[T any] struct{}\nfunc (b *Box[T]) Put(x T) {}\nfunc local(){}\ntype Public interface { Run() }\nconst A=1\nvar B string\n")
	got, err := reviewDeclarations("example.go", input)
	if err != nil || len(got) != 5 || got["Box.Put"].line != 3 || !got["Public"].iface || got["A"].line != 6 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestReviewTreeRejectsUnsafeEntries(t *testing.T) {
	for _, name := range []string{"../bad.go", "/bad.go", "link.go"} {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		h := &tar.Header{Name: name, Mode: 0600, Typeflag: tar.TypeReg}
		if name == "link.go" {
			h.Typeflag = tar.TypeSymlink
			h.Linkname = "/etc/hosts"
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := extractReviewTree(&b, t.TempDir()); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

func TestReviewPriorities(t *testing.T) {
	r := reviewReport{tests: []reviewFinding{{Kind: "test"}}, uses: []reviewFinding{{Kind: "use"}}, errors: []reviewFinding{{Kind: "new_error"}}}
	out := r.result(reviewFiles{}, 2)
	f := out["findings"].([]reviewFinding)
	if len(f) != 2 || f[0].Kind != "new_error" || f[1].Kind != "use" || !out["meta"].(core.Meta).Truncated {
		t.Fatalf("%v", out)
	}
}

func TestRealReviewChanges(t *testing.T) {
	const api = "package rates\nfunc Price(n int) int {return n+1}\n"
	const use = "package rates\nfunc Quote() int {return Price(2)}\n"
	e, root := assistEngine(t, map[string]string{
		"go.mod": "module example.org/rates\n\ngo 1.23\n",
		"api.go": api, "use.go": use,
		"use_test.go":    "package rates\nfunc check() int {return Price(1)}\n",
		"old.go":         "package rates\nvar broken int = \"old error\"\n",
		"other/other.go": "package other\nfunc Price(i int) int{return i}\nvar x=Price(0)\n",
	}, "go", "gopls")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		b, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, b, err)
		}
		return string(b)
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "fixture")
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	run := func() ([]reviewFinding, map[string]any) {
		t.Helper()
		before := git("diff", "HEAD")
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		out, err := e.ReviewChanges(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := git("diff", "HEAD"); got != before {
			t.Fatal("review changed checkout")
		}
		t.Logf("report: %+v", out)
		if !out["meta"].(core.Meta).Complete {
			t.Errorf("unexpected incomplete result: %v", out)
		}
		return out["findings"].([]reviewFinding), out
	}
	has := func(fs []reviewFinding, kind, path string) bool {
		return slices.ContainsFunc(fs, func(x reviewFinding) bool {
			return x.Kind == kind && x.Path == path && x.Line > 0 && x.Column > 0 && x.Reason != ""
		})
	}
	if f, _ := run(); len(f) != 0 {
		t.Fatal("clean checkout has findings")
	}
	write("api.go", strings.Replace(api, "+1", "+2", 1))
	git("add", "api.go")
	write("api.go", strings.Replace(api, "+1", "+3", 1))
	write("new file.go", "package rates\nvar New = 1\n")
	f, out := run()
	status := out["changes"].(reviewFiles)
	if fmt.Sprint(status) != "{[api.go] [api.go] [new file.go]}" || !has(f, "use", "use.go") || !has(f, "test", "use_test.go") || len(f) != 2 || out["preexisting_errors"] != 1 {
		t.Fatal(out)
	}
	write("api.go", strings.Replace(api, "Price(n int)", "Price(n int, extra int)", 1))
	f, _ = run()
	if len(f) < 2 || f[0].Kind != "new_error" || !has(f, "new_error", "use.go") || has(f, "new_error", "old.go") {
		t.Fatal(f)
	}
	write("api.go", strings.Replace(api, "Price", "Cost", 1))
	f, _ = run()
	if !has(f, "use", "use.go") || !has(f, "new_error", "use.go") {
		t.Fatal(f)
	}
	write("use.go", strings.Replace(use, "Price", "Cost", 1))
	write("use_test.go", "package rates\nfunc check() int {return Cost(1)}\n")
	f, _ = run()
	if len(f) != 1 || !has(f, "test", "use_test.go") {
		t.Fatal(f)
	}
	git("restore", "--source=HEAD", "--staged", "--worktree", "api.go", "use.go")
	if err := os.Remove(filepath.Join(root, "new file.go")); err != nil {
		t.Fatal(err)
	}
	write("use_test.go", "package rates\nfunc check() int {return Price(3)}\n")
	f, out = run()
	if len(f) != 0 || out["preexisting_errors"] != 1 {
		t.Fatal(out)
	}
}
