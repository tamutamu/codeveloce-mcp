package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestUseSiteCoversMultiLineCall(t *testing.T) {
	text := []byte("x = 1\ny = price(a,\n  f(\"(\"),\n  b) + other(c)\nz = price\n")
	site, ok := useSite(text, core.Location{Range: core.Range{Start: core.Position{Line: 2, Column: 5}}})
	if !ok || string(text[site.start:site.end]) != "y = price(a,\n  f(\"(\"),\n  b)" {
		t.Fatalf("%q", text[site.start:site.end])
	}
	site, _ = useSite(text, core.Location{Range: core.Range{Start: core.Position{Line: 5, Column: 5}}})
	if string(text[site.start:site.end]) != "z = price" {
		t.Fatalf("%q", text[site.start:site.end])
	}
	generic := []byte("const v = price<number>(1)\n")
	site, _ = useSite(generic, core.Location{Range: core.Range{Start: core.Position{Line: 1, Column: 11}}})
	if string(generic[site.start:site.end]) != "const v = price<number>(1)" {
		t.Fatalf("%q", generic[site.start:site.end])
	}
}

func TestSiteEditsOnlyReachTheReference(t *testing.T) {
	text := []byte("a = price(1) + price(2)\n")
	site, _ := useSite(text, core.Location{Range: core.Range{Start: core.Position{Line: 1, Column: 16}}})
	edits := siteEdits(text, site, regexp.MustCompile(`price\((\d)\)`), "cost($1, true)", "")
	if len(edits) != 1 || edits[0].text != "cost(2, true)" || string(text[edits[0].start:edits[0].end]) != "price(2)" {
		t.Fatalf("%+v", edits)
	}
}

func TestReindent(t *testing.T) {
	if got := reindent("\n    size(): number {\n      return 0\n    }\n", "  "); got != "  size(): number {\n    return 0\n  }" {
		t.Fatalf("%q", got)
	}
}

type editUsesFixture struct {
	profile, binary string
	args            []string
	files           map[string]string
	path, symbol    string
	find, replace   string
	want            map[string]string // path -> substring after the edit
	keep            map[string]string // path -> substring that must remain
	iface           string            // interface path
	ifaceSymbol     string
	insert          string
	wantInsert      map[string]string
	breaks          string // an edit that leaves a type error, find|replace
}

func TestRealEditUses(t *testing.T) {
	for _, fx := range []editUsesFixture{{
		profile: "typescript-javascript", binary: "typescript-language-server", args: []string{"--stdio"},
		files: map[string]string{
			"tsconfig.json": `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["**/*.ts"]}`,
			"api.ts":        "export function price(n: number, opts?: { tax: boolean }): number {\n  return n\n}\nexport interface Shape {\n  area(): number\n}\n",
			"use.ts":        "import { price } from './api'\nexport const a = price(1)\nexport const b = price(\n  2,\n)\n",
			"other.ts":      "export function price(n: number): number {\n  return n\n}\nexport const c = price(3)\n",
			"square.ts":     "import { Shape } from './api'\nexport class Square implements Shape {\n  area() {\n    return 1\n  }\n}\nexport class Dot implements Shape { area() { return 0 } }\n",
		},
		path: "api.ts", symbol: "price", find: `price\(\s*(\d+),?\s*\)`, replace: "price($1, { tax: true })",
		want:  map[string]string{"use.ts": "price(1, { tax: true })"},
		keep:  map[string]string{"other.ts": "price(3)"},
		iface: "api.ts", ifaceSymbol: "Shape",
		insert:     "name(): string {\n  return '{name}'\n}",
		wantInsert: map[string]string{"square.ts": "    return 1\n  }\n  name(): string {\n    return 'Square'\n  }\n}"},
	}, {
		profile: "python", binary: "pyright-langserver", args: []string{"--stdio"},
		files: map[string]string{
			"pyrightconfig.json": `{"include":["."]}`,
			"api.py":             "def price(n: int, tax: bool = False) -> int:\n    return n\n",
			"use.py":             "from api import price\n\nA = price(1)\nB = price(\n    2,\n)\n",
			"other.py":           "def price(n: int) -> int:\n    return n\n\n\nC = price(3)\n",
		},
		path: "api.py", symbol: "price", find: `price\(\s*(\d+),?\s*\)`, replace: "price($1, tax=True)",
		want: map[string]string{"use.py": "B = price(2, tax=True)"},
		keep: map[string]string{"other.py": "price(3)"},
	}, {
		profile: "go", binary: "gopls",
		files: map[string]string{
			"go.mod":     "module example.org/shop\n\ngo 1.23\n",
			"api.go":     "package shop\n\nfunc Price(n int) int { return n }\n\ntype Shape interface{ Area() int }\n",
			"use.go":     "package shop\n\nvar A = Price(1)\n",
			"sq.go":      "package shop\n\ntype Square struct{ side int }\n\nfunc (s Square) Area() int { return s.side }\n\nvar _ Shape = Square{}\n",
			"grp.go":     "package shop\n\ntype (\n\tTri struct{}\n\tHex struct{}\n)\n\nfunc (Tri) Area() int { return 3 }\n",
			"other/o.go": "package other\n\nfunc Price(n int) int { return n }\n\nvar C = Price(3)\n",
		},
		path: "api.go", symbol: "Price", find: `Price\((\d+)\)`, replace: "Price($1 * 2)",
		want:  map[string]string{"use.go": "Price(1 * 2)"},
		keep:  map[string]string{"other/o.go": "Price(3)"},
		iface: "api.go", ifaceSymbol: "Shape",
		insert:     "func (s {name}) Name() string { return \"{name}\" }",
		wantInsert: map[string]string{"sq.go": "type Square struct{ side int }\n\nfunc (s Square) Name() string { return \"Square\" }\n"},
		breaks:     `Price\(1 \* 2\)|Price("x")`,
	}} {
		t.Run(fx.profile, func(t *testing.T) {
			if only := os.Getenv("CODEVELOCE_REAL_LSP"); only == "go" && fx.profile != "go" {
				t.Skip("Go only")
			}
			e, root := assistEngine(t, fx.files, fx.profile, fx.binary, fx.args...)
			for _, args := range [][]string{{"init", "-q"}, {"add", "-A"}, {"-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init"}} {
				if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			read := func(p string) string {
				b, err := os.ReadFile(filepath.Join(root, p))
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			call := func(in map[string]any) map[string]any {
				t.Helper()
				ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
				defer cancel()
				out, err := e.EditUses(ctx, in)
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("%+v", out)
				return out
			}
			before := read(fx.path)
			preview := call(map[string]any{"path": fx.path, "symbol_path": fx.symbol, "find": fx.find, "replace": fx.replace})
			if preview["applied"] != false || preview["edit_count"].(int) < len(fx.want) || read(fx.path) != before {
				t.Fatal("preview:", preview)
			}
			for p := range fx.want {
				if read(p) != fx.files[p] {
					t.Fatal("preview wrote", p)
				}
			}
			out := call(map[string]any{"path": fx.path, "symbol_path": fx.symbol, "find": fx.find, "replace": fx.replace, "apply": true})
			if out["applied"] != true || len(out["errors"].([]core.Diagnostic)) != 0 {
				t.Fatal("apply:", out)
			}
			for p, want := range fx.want {
				if got := read(p); !strings.Contains(got, want) {
					t.Errorf("%s: want %q in\n%s", p, want, got)
				}
			}
			for p, keep := range fx.keep {
				if got := read(p); !strings.Contains(got, keep) {
					t.Errorf("%s: same-named symbol edited:\n%s", p, got)
				}
			}
			if fx.insert != "" {
				out := call(map[string]any{"path": fx.iface, "symbol_path": fx.ifaceSymbol, "insert": fx.insert, "apply": true})
				if out["applied"] != true || len(out["unmatched"].([]map[string]any)) != 0 {
					t.Fatal("insert:", out)
				}
				for p, want := range fx.wantInsert {
					if got := read(p); !strings.Contains(got, want) {
						t.Errorf("%s: want %q in\n%s", p, want, got)
					}
				}
			}
			if fx.breaks != "" {
				parts := strings.SplitN(fx.breaks, "|", 2)
				out := call(map[string]any{"path": fx.path, "symbol_path": fx.symbol, "find": parts[0], "replace": parts[1], "apply": true})
				if len(out["errors"].([]core.Diagnostic)) == 0 {
					t.Fatal("errors after a breaking edit not reported:", out)
				}
			}
		})
	}
}
