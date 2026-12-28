package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

// A pull-request checkout has nothing uncommitted: the change is the commits
// since the base. The scenario is Hugo 96777d9b, which began to use a
// parameter it had ignored: the call in use.go compiles, passes the tests it
// has, and now means something else.
func TestRealReviewAgainstABaseCommit(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"go.mod": "module example.org/rates\n\ngo 1.23\n",
		"api.go": "package rates\n\nfunc Price(n int, _ bool) int { return n }\n",
		"use.go": "package rates\n\nfunc Quote() int { return Price(2, true) }\n",
		"old.go": "package rates\n\nvar broken int = \"old error\"\n",
	}, "go", "gopls")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, b, err)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-qm", "base")
	if err := os.WriteFile(filepath.Join(root, "api.go"), []byte("package rates\n\nfunc Price(n int, taxed bool) int {\n\tif taxed {\n\t\treturn n * 2\n\t}\n\treturn n\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("commit", "-qam", "change")
	review := func(base string) (map[string]any, []reviewFinding) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		e.Base = base
		out, err := e.ReviewChanges(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out, out["findings"].([]reviewFinding)
	}
	if out, f := review(""); len(f) != 0 {
		t.Fatalf("a clean checkout has findings against HEAD: %v", out)
	}
	out, f := review("HEAD^")
	if !out["meta"].(core.Meta).Complete {
		t.Errorf("incomplete: %v", out)
	}
	if got := out["changes"].(reviewFiles).Committed; !slices.Equal(got, []string{"api.go"}) {
		t.Errorf("committed = %v", got)
	}
	if len(f) != 1 || f[0].Kind != "use" || f[0].Path != "use.go" || f[0].Line != 3 {
		t.Errorf("findings = %+v", f)
	}
	if out["preexisting_errors"] != 1 {
		t.Errorf("the error the base already had is not recognised: %v", out)
	}
	if _, err := func() (any, error) { e.Base = "no-such-ref"; return e.ReviewChanges(context.Background(), nil) }(); err == nil {
		t.Error("an unknown base was accepted")
	}
}
