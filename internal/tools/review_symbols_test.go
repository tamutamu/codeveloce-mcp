package tools

import (
	"fmt"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

func TestParseDiffHunks(t *testing.T) {
	diff := []byte(`diff --git a/a.ts b/a.ts
--- a/a.ts
+++ b/a.ts
@@ -3 +3,2 @@ x
-old
+new
+more
@@ -10,2 +11,0 @@
-gone
-gone
diff --git a/d.ts b/d.ts
--- a/d.ts
+++ b/d.ts
@@ -2,2 +2,2 @@
--- sql comment
-x
++++ counter
+y
@@ -9 +9 @@
-z
\ No newline at end of file
+w
diff --git a/b.go b/b.go
new file mode 100644
--- /dev/null
+++ b/b.go
@@ -0,0 +1,4 @@
+package b
diff --git a/c.py b/c.py
deleted file mode 100644
--- a/c.py
+++ /dev/null
@@ -1,5 +0,0 @@
-x
`)
	old, cur := parseDiffHunks(diff)
	got := fmt.Sprint(old["a.ts"], cur["a.ts"], old["b.go"], cur["b.go"], old["c.py"], cur["c.py"], old["d.ts"], cur["d.ts"])
	if want := "[{3 3} {10 11}] [{3 4} {11 11}] [] [{1 4}] [{1 5}] [] [{2 3} {9 9}] [{2 3} {9 9}]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func sym(name string, kind, start, end int, children ...protocol.DocumentSymbol) protocol.DocumentSymbol {
	r := protocol.Range{Start: protocol.Position{Line: start - 1}, End: protocol.Position{Line: end - 1}}
	return protocol.DocumentSymbol{Name: name, Kind: kind, Range: r, SelectionRange: r, Children: children}
}

func TestTouchedSymbols(t *testing.T) {
	tree := []protocol.DocumentSymbol{
		sym("Box", symbolClass, 3, 12,
			sym("size", 8, 4, 4),
			sym("put", 6, 5, 8, sym("local", 13, 6, 6)),
			sym("take", 6, 9, 11)),
		sym("helper", 12, 14, 18, sym("tmp", 13, 15, 15)),
	}
	syms := flattenReviewSymbols("a.ts", tree)
	if len(syms) != 5 {
		t.Fatalf("locals must not be flattened: %+v", syms)
	}
	keys := func(rs []lineRange) string {
		var out []string
		for _, s := range touchedSymbols(syms, rs) {
			out = append(out, s.key)
		}
		return fmt.Sprint(out)
	}
	for _, tc := range []struct {
		ranges []lineRange
		want   string
	}{
		{[]lineRange{{6, 6}}, "[Box.put]"},
		{[]lineRange{{3, 3}}, "[Box]"},
		{[]lineRange{{15, 15}, {6, 6}}, "[Box.put helper]"},
		{[]lineRange{{1, 1}}, "[]"},
		{[]lineRange{{4, 9}}, "[Box.size Box.put Box.take]"},
	} {
		if got := keys(tc.ranges); got != tc.want {
			t.Errorf("%v: got %s, want %s", tc.ranges, got, tc.want)
		}
	}
}

func TestInImport(t *testing.T) {
	lines := []string{"import {", "  price,", "  unit", "} from './api'", "import \"fmt\"", "var x = Price", "from api import (", "    price,", ")", "call(price)"}
	for line, want := range map[int]bool{2: true, 3: true, 5: true, 6: false, 8: true, 10: false} {
		if got := inImport(lines, line); got != want {
			t.Errorf("line %d: got %v", line, got)
		}
	}
}

func TestIsProjectTestFile(t *testing.T) {
	for path, want := range map[string]bool{"a/test_api.py": true, "api_test.py": true, "testing.py": false, "x.spec.tsx": true, "x.test.mjs": true, "contest.ts": false, "api_test.go": true} {
		if got := isProjectTestFile(path); got != want {
			t.Errorf("%s: got %v", path, got)
		}
	}
}
