package tools

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestReviewPriorities(t *testing.T) {
	r := reviewReport{tests: []reviewFinding{{Kind: "test"}}, uses: []reviewFinding{{Kind: "use"}}, errors: []reviewFinding{{Kind: "new_error"}}}
	out := r.result(reviewFiles{}, 2)
	f := out["findings"].([]reviewFinding)
	if len(f) != 2 || f[0].Kind != "new_error" || f[1].Kind != "use" || !out["meta"].(core.Meta).Truncated {
		t.Fatalf("%v", out)
	}
}

// A client that iterates over findings must not get null.
func TestReviewWithoutFindingsIsAnEmptyList(t *testing.T) {
	r := reviewReport{}
	encoded, err := json.Marshal(r.result(reviewFiles{}, 50)["findings"])
	if err != nil || string(encoded) != "[]" {
		t.Fatalf("findings = %s, %v", encoded, err)
	}
}

// reviewFixture is one language's version of the same scenario: api declares
// price, use and a test call it, old has an error HEAD already had, and other
// declares an unrelated price that must never be reported.
type reviewFixture struct {
	profile, binary string
	args            []string
	files           map[string]string
	api, use, test  string // paths
	newFile         string // path, content
	newContent      string
	body            [2][2]string // old -> new body edits (staged, unstaged)
	signature       [2]string
	rename          [2]string
	useRenamed      string
	testRenamed     string
	testEdited      string
	// sameDirOld: check_errors checks old with a test-only change (Go
	// checks the whole package directory).
	sameDirOld bool
}

func TestRealReviewChanges(t *testing.T) {
	const goAPI = "package rates\nfunc Price(n int) int {return n+1}\n"
	const goUse = "package rates\nfunc Quote() int {return Price(2)}\n"
	const tsAPI = "export function price(n: number): number {\n  return n + 1\n}\nexport const unit = 1\n"
	const tsUse = "import { price } from './api'\nexport function quote(): number {\n  return price(2)\n}\n"
	const pyAPI = "def price(n: int) -> int:\n    return n + 1\n\n\nUNIT = 1\n"
	const pyUse = "from api import price\n\n\ndef quote() -> int:\n    return price(2)\n"
	for _, fx := range []reviewFixture{{
		profile: "go", binary: "gopls",
		files: map[string]string{
			"go.mod": "module example.org/rates\n\ngo 1.23\n",
			"api.go": goAPI, "use.go": goUse,
			"use_test.go":    "package rates\nfunc check() int {return Price(1)}\n",
			"old.go":         "package rates\nvar broken int = \"old error\"\n",
			"other/other.go": "package other\nfunc Price(i int) int{return i}\nvar x=Price(0)\n",
		},
		api: "api.go", use: "use.go", test: "use_test.go",
		newFile: "new file.go", newContent: "package rates\nvar New = 1\n",
		body:        [2][2]string{{"+1", "+2"}, {"+1", "+3"}},
		signature:   [2]string{"Price(n int)", "Price(n int, extra int)"},
		rename:      [2]string{"Price", "Cost"},
		useRenamed:  strings.Replace(goUse, "Price", "Cost", 1),
		testRenamed: "package rates\nfunc check() int {return Cost(1)}\n",
		testEdited:  "package rates\nfunc check() int {return Price(3)}\n",
		sameDirOld:  true,
	}, {
		profile: "typescript-javascript", binary: "typescript-language-server", args: []string{"--stdio"},
		files: map[string]string{
			"tsconfig.json":  `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["**/*.ts"]}`,
			"api.ts":         tsAPI,
			"use.ts":         tsUse,
			"use.test.ts":    "import { price } from './api'\nexport const check = price(1)\n",
			"old.ts":         "import { unit } from './api'\nexport const broken: number = \"old error\"\nexport const u = unit\n",
			"other/other.ts": "export function price(i: number): number {\n  return i\n}\nexport const x = price(0)\n",
		},
		api: "api.ts", use: "use.ts", test: "use.test.ts",
		newFile: "new file.ts", newContent: "export const fresh = 1\n",
		body:        [2][2]string{{"+ 1", "+ 2"}, {"+ 1", "+ 3"}},
		signature:   [2]string{"price(n: number)", "price(n: number, extra: number)"},
		rename:      [2]string{"function price", "function cost"},
		useRenamed:  strings.ReplaceAll(tsUse, "price", "cost"),
		testRenamed: "import { cost } from './api'\nexport const check = cost(1)\n",
		testEdited:  "import { price } from './api'\nexport const check = price(3)\n",
	}, {
		profile: "python", binary: "pyright-langserver", args: []string{"--stdio"},
		files: map[string]string{
			"pyrightconfig.json": `{"include":["."]}`,
			"api.py":             pyAPI,
			"use.py":             pyUse,
			"test_use.py":        "from api import price\n\nCHECK = price(1)\n",
			"old.py":             "from api import UNIT\n\nBROKEN: int = \"old error\"\nU = UNIT\n",
			"other/other.py":     "def price(i: int) -> int:\n    return i\n\n\nX = price(0)\n",
		},
		api: "api.py", use: "use.py", test: "test_use.py",
		newFile: "new file.py", newContent: "FRESH = 1\n",
		body:        [2][2]string{{"+ 1", "+ 2"}, {"+ 1", "+ 3"}},
		signature:   [2]string{"price(n: int)", "price(n: int, extra: int)"},
		rename:      [2]string{"def price", "def cost"},
		useRenamed:  strings.ReplaceAll(pyUse, "price", "cost"),
		testRenamed: "from api import cost\n\nCHECK = cost(1)\n",
		testEdited:  "from api import price\n\nCHECK = price(3)\n",
	}} {
		t.Run(fx.profile, func(t *testing.T) { reviewScenario(t, fx) })
	}
}

func reviewScenario(t *testing.T, fx reviewFixture) {
	if only := os.Getenv("CODEVELOCE_REAL_LSP"); only == "go" && fx.profile != "go" {
		t.Skip("Go only")
	}
	e, root := assistEngine(t, fx.files, fx.profile, fx.binary, fx.args...)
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
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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
	unrelated := func(fs []reviewFinding) bool {
		return slices.ContainsFunc(fs, func(x reviewFinding) bool { return strings.HasPrefix(x.Path, "other/") })
	}
	api := fx.files[fx.api]
	if f, _ := run(); len(f) != 0 {
		t.Fatal("clean checkout has findings")
	}
	write(fx.api, strings.Replace(api, fx.body[0][0], fx.body[0][1], 1))
	git("add", fx.api)
	write(fx.api, strings.Replace(api, fx.body[1][0], fx.body[1][1], 1))
	write(fx.newFile, fx.newContent)
	f, out := run()
	status := out["changes"].(reviewFiles)
	// A TypeScript or Python importer that imports nothing whose type
	// changed (a body edit) is not checked, so the old error of old.ts or
	// old.py is not counted there. Go importers are not narrowed.
	wantExisting := 1
	if fx.profile == "typescript-javascript" || fx.profile == "python" {
		wantExisting = 0
	}
	if want := (reviewFiles{Staged: []string{fx.api}, Unstaged: []string{fx.api}, Untracked: []string{fx.newFile}}); !reflect.DeepEqual(status, want) || !has(f, "use", fx.use) || !has(f, "test", fx.test) || len(f) != 2 || out["preexisting_errors"] != wantExisting {
		t.Fatal("body change:", out)
	}
	write(fx.api, strings.Replace(api, fx.signature[0], fx.signature[1], 1))
	f, _ = run()
	if len(f) < 2 || f[0].Kind != "new_error" || !has(f, "new_error", fx.use) || slices.ContainsFunc(f, func(x reviewFinding) bool { return x.Kind == "new_error" && strings.HasPrefix(x.Path, "old.") }) || unrelated(f) {
		t.Fatal("signature change:", f)
	}
	write(fx.api, strings.Replace(api, fx.rename[0], fx.rename[1], 1))
	f, _ = run()
	if !has(f, "use", fx.use) || !has(f, "new_error", fx.use) || unrelated(f) {
		t.Fatal("rename:", f)
	}
	write(fx.use, fx.useRenamed)
	write(fx.test, fx.testRenamed)
	f, _ = run()
	if len(f) != 1 || !has(f, "test", fx.test) {
		t.Fatal("rename with updated uses:", f)
	}
	git("restore", "--source=HEAD", "--staged", "--worktree", fx.api, fx.use, fx.test)
	if err := os.Remove(filepath.Join(root, fx.newFile)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, fx.api)); err != nil {
		t.Fatal(err)
	}
	f, _ = run()
	// tsserver does not resolve an import to a file that exists only as an
	// open document, and Pyright does so only some of the time, so there the
	// deleted module may show as an error in each importer instead of a HEAD
	// use. Either way the importer is reported.
	if !(has(f, "use", fx.use) || fx.profile != "go" && has(f, "new_error", fx.use)) || unrelated(f) {
		t.Fatal("deleted file:", f)
	}
	git("restore", "--source=HEAD", "--worktree", fx.api)
	write(fx.test, fx.testEdited)
	f, out = run()
	if len(f) != 0 || fx.sameDirOld && out["preexisting_errors"] != 1 {
		t.Fatal("test-only change:", out)
	}
}
