package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func sampleReview() review {
	return review{Base: "abc1234", Total: 6, Findings: []reviewItem{
		{Kind: "new_error", Path: "a.go", Line: 4, Column: 2, Reason: "undefined: Old"},
		{Kind: "use", Path: "config/all.go", Line: 921, Column: 9, Reason: "(*Configs).Init (page/matcher.go:365)"},
		{Kind: "use", Path: "config/all.go", Line: 930, Column: 9, Reason: "(*Configs).Init (page/matcher.go:365)"},
		{Kind: "implementation", Path: "x.go", Line: 3, Column: 6, Reason: "Reader (io.go:10)"},
		{Kind: "use", Path: "y.go", Line: 8, Column: 1, Reason: "HEAD Gone (io.go:20)"},
		{Kind: "test", Path: "page/matcher_test.go", Line: 133, Column: 5, Reason: "(*Configs).Init (page/matcher.go:365)"},
	}}
}

func TestReviewMarkdownGroupsByChangedDeclaration(t *testing.T) {
	want := `### codeveloce review: 1 new error, 4 unchanged places to check

**New errors**
- a.go:4 undefined: Old

**` + "`(*Configs).Init`" + `** changed (page/matcher.go:365). Not changed with it:
- config/all.go:921, 930
- tests: page/matcher_test.go:133

**` + "`Reader`" + `** changed (io.go:10). Not changed with it:
- x.go:3 (implementation)

**` + "`Gone`" + `** was removed or renamed (io.go:20). Still used at:
- y.go:8

Compared with abc1234. These places still compile or are listed as errors; whether they are still correct is for you to decide. No tests were run.
`
	if got := sampleReview().markdown(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Errors of files outside the project must neither fail the run nor be
// written on the diff.
func TestReviewErrorsWithoutProjectConfig(t *testing.T) {
	r := review{Base: "abc1234", Findings: []reviewItem{{Kind: "unconfigured_error", Path: "scripts/run.ts", Line: 1, Column: 22, Reason: "Cannot find module '@/lib'."}}}
	if r.count("new_error") != 0 || r.annotations() != "" {
		t.Errorf("new=%d annotations=%q", r.count("new_error"), r.annotations())
	}
	got := r.markdown()
	if strings.Contains(got, "nothing left") || !strings.Contains(got, "may not be real") || !strings.Contains(got, "- scripts/run.ts:1 Cannot find module '@/lib'.") {
		t.Errorf("got:\n%s", got)
	}
}

func TestReviewMarkdownSaysWhenNothingIsLeft(t *testing.T) {
	got := review{Base: "abc1234"}.markdown()
	if !strings.HasPrefix(got, "### codeveloce review: nothing left to check\n") {
		t.Errorf("got:\n%s", got)
	}
	// A partial answer must not read as an all-clear.
	got = review{Base: "abc1234", Warnings: []string{"x.go: outside diagnostic coverage"}}.markdown()
	if strings.Contains(got, "nothing left") || !strings.Contains(got, "Incomplete") || !strings.Contains(got, "outside diagnostic coverage") {
		t.Errorf("got:\n%s", got)
	}
}

func TestReviewAnnotations(t *testing.T) {
	want := `::error file=a.go,line=4,col=2,title=New error::undefined: Old
::warning file=config/all.go,line=921,col=9,title=Not changed with (*Configs).Init::This change edits (*Configs).Init (page/matcher.go:365) but not this use. Is it still correct?
::warning file=config/all.go,line=930,col=9,title=Not changed with (*Configs).Init::This change edits (*Configs).Init (page/matcher.go:365) but not this use. Is it still correct?
::warning file=x.go,line=3,col=6,title=Not changed with Reader::This change edits Reader (io.go:10) but not this implementation. Is it still correct?
::warning file=y.go,line=8,col=1,title=Still uses Gone::This change removes or renames Gone (io.go:20), which is still used here.
`
	if got := sampleReview().annotations(); got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// Paths and messages come from the pull request: they must not be able to
// end the command or start another one.
func TestReviewAnnotationsEscape(t *testing.T) {
	r := review{Findings: []reviewItem{{Kind: "new_error", Path: "a,b:c%.go", Line: 1, Column: 1, Reason: "50% bad\n::error::fake\r"}}}
	want := "::error file=a%2Cb%3Ac%25.go,line=1,col=1,title=New error::50%25 bad%0A::error::fake%0D\n"
	if got := r.annotations(); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// GitHub shows at most ten annotations of a kind per step.
func TestReviewAnnotationsStopAtTen(t *testing.T) {
	var r review
	for i := range 25 {
		r.Findings = append(r.Findings, reviewItem{Kind: "use", Path: "a.go", Line: i + 1, Column: 1, Reason: "F (b.go:1)"})
	}
	if got := strings.Count(r.annotations(), "::warning "); got != 10 {
		t.Errorf("%d warnings", got)
	}
}

func TestRealReviewCommand(t *testing.T) {
	if v := os.Getenv("CODEVELOCE_REAL_LSP"); v != "1" && v != "go" {
		t.Skip("set CODEVELOCE_REAL_LSP=1 or go")
	}
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, b)
		}
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.org/p\n\ngo 1.23\n")
	write("api.go", "package p\n\nfunc Price(n int) int { return n }\n")
	write("use.go", "package p\n\nfunc Quote() int { return Price(2) }\n")
	run("init", "-q", "-b", "main")
	run("add", ".")
	run("commit", "-qm", "base")
	run("checkout", "-qb", "topic")
	write("api.go", "package p\n\nfunc Price(n int) int { return n * 2 }\n")
	run("commit", "-qam", "change")
	// The base branch moved on; its own change is not part of the review.
	run("checkout", "-q", "main")
	write("later.go", "package p\n\nfunc Later() int { return 1 }\n")
	run("add", ".")
	run("commit", "-qm", "later")
	run("checkout", "-q", "topic")

	summary := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	var out bytes.Buffer
	if err := runReview([]string{"--workspace", root, "--base", "main", "--format", "github"}, &out); err != nil {
		t.Fatal(err)
	}
	if want := "::warning file=use.go,line=3,"; !strings.HasPrefix(out.String(), want) || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("annotations = %q", out.String())
	}
	if text, _ := os.ReadFile(summary); !strings.Contains(string(text), "- use.go:3") || strings.Contains(string(text), "later.go") {
		t.Errorf("summary:\n%s", text)
	}

	write("api.go", "package p\n\nfunc Price(n, m int) int { return n * m }\n")
	run("commit", "-qam", "break")
	out.Reset()
	err := runReview([]string{"--workspace", root, "--base", "main", "--fail-on-error"}, &out)
	if err == nil || !strings.Contains(err.Error(), "1 new error") {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(out.String(), "**New errors**\n- use.go:3") {
		t.Errorf("output:\n%s", out.String())
	}
	if err := runReview([]string{"--workspace", root, "--base", "nope"}, &out); err == nil || !strings.Contains(fmt.Sprint(err), "nope") {
		t.Errorf("unknown base: %v", err)
	}
}
