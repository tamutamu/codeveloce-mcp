package tools

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestLocationPreviewsExactLineAndUTF8Bound(t *testing.T) {
	root := t.TempDir()
	long := strings.Repeat("x", 235) + "😀tail"
	source := "package proof\nfunc Handle() {\n  useCall()\n  " + long + "\n}\n"
	if err := os.WriteFile(filepath.Join(root, "proof.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{})
	locations := []core.Location{
		{Path: "proof.go", Range: core.Range{Start: core.Position{Line: 3, Column: 3}}},
		{Path: "proof.go", Range: core.Range{Start: core.Position{Line: 4, Column: 3}}},
	}
	if err := e.populateLocationPreviews(locations); err != nil {
		t.Fatal(err)
	}
	if locations[0].Preview != "  useCall()" {
		t.Fatalf("unexpected preview: %q", locations[0].Preview)
	}
	if !strings.HasSuffix(locations[1].Preview, "…") || !strings.HasPrefix(locations[1].Preview, "  xxxx") {
		t.Fatalf("not safely abbreviated: %q", locations[1].Preview)
	}
}

func TestLocationPreviewsRejectMissingAndInvalidPath(t *testing.T) {
	ws, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{})
	for _, item := range []core.Location{
		{Path: "../outside.go", Range: core.Range{Start: core.Position{Line: 1, Column: 1}}},
		{Path: "missing.go", Range: core.Range{Start: core.Position{Line: 1, Column: 1}}},
	} {
		if err := e.populateLocationPreviews([]core.Location{item}); err == nil {
			t.Fatalf("unexpected success for %q", item.Path)
		}
	}
}

func TestParenDepth(t *testing.T) {
	for line, want := range map[string]int{
		"field = create_model_field(":                      1,
		"f(a, \"(\", g(b)":                                 1,
		"this.#node.insert(x)":                             0,
		"call(x, // a ( comment":                           1,
		"return expanded.length === 0 ? [path] : expanded": 0,
	} {
		if got := parenDepth(line, 0); got != want {
			t.Errorf("%q: got %d, want %d", line, got, want)
		}
	}
}

func TestReferencePreviewContinuesOpenCall(t *testing.T) {
	root := t.TempDir()
	src := "x = make(\n    name=n,\n    type_=t,\n)\ny = make(a)\n"
	if err := os.WriteFile(filepath.Join(root, "a.py"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{})
	locs := []core.Location{{Path: "a.py", Range: core.Range{Start: core.Position{Line: 1}}}, {Path: "a.py", Range: core.Range{Start: core.Position{Line: 5}}}}
	if err := e.populateLinePreviews(locs, true); err != nil {
		t.Fatal(err)
	}
	if locs[0].Preview != "x = make(\n    name=n,\n    type_=t,\n)" || locs[1].Preview != "y = make(a)" {
		t.Fatalf("previews = %q, %q", locs[0].Preview, locs[1].Preview)
	}
}

// A few uses get the lines around them, once each; imports and tests do not,
// and a long list gets none.
func TestFewReferencesQuoteTheirSurroundings(t *testing.T) {
	root := t.TempDir()
	var src strings.Builder
	src.WriteString("import { f } from './f'\n")
	for i := 2; i <= 30; i++ {
		fmt.Fprintf(&src, "line%d()\n", i)
	}
	for name, text := range map[string]string{"a.ts": src.String(), "a.test.ts": "f()\n"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{})
	at := func(path string, line int) core.Location {
		return core.Location{Path: path, Range: core.Range{Start: core.Position{Line: line}}}
	}
	locs := []core.Location{at("a.ts", 1), at("a.ts", 10), at("a.ts", 13), at("a.test.ts", 1)}
	if err := e.populateLinePreviews(locs, true); err != nil {
		t.Fatal(err)
	}
	if locs[0].Context != nil || locs[3].Context != nil {
		t.Fatalf("import or test quoted: %v %v", locs[0].Context, locs[3].Context)
	}
	if got := strings.Join(locs[1].Context, "|"); got != "6: line6()|7: line7()|8: line8()|9: line9()|11: line11()|12: line12()|14: line14()|15: line15()|16: line16()" {
		t.Fatalf("first use context = %q", got)
	}
	if got := strings.Join(locs[2].Context, "|"); got != "17: line17()|18: line18()|19: line19()" {
		t.Fatalf("second use repeats lines: %q", got)
	}
	var many []core.Location
	for line := 2; line <= 9; line++ {
		many = append(many, at("a.ts", line))
	}
	if err := e.populateLinePreviews(many, true); err != nil {
		t.Fatal(err)
	}
	for _, loc := range many {
		if loc.Context != nil {
			t.Fatalf("a long list was quoted: %v", loc.Context)
		}
	}
}

func TestIdentifierAt(t *testing.T) {
	text := []byte("x = create_model_field(type_=int)\n# naïve\n")
	for _, tc := range []struct {
		line, col int
		want      string
	}{{0, 4, "create_model_field"}, {0, 21, "create_model_field"}, {0, 23, "type_"}, {0, 2, ""}, {1, 3, ""}, {5, 0, ""}} {
		if got := identifierAt(text, protocol.Position{Line: tc.line, Character: tc.col}); got != tc.want {
			t.Errorf("%d:%d = %q, want %q", tc.line, tc.col, got, tc.want)
		}
	}
}
