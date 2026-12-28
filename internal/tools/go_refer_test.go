package tools

import "testing"

// Files gopls did not load are only worth naming when a line in them can refer
// to the symbol: Hugo reported 206 "unchecked" lines for a function called New.
func TestGoTargetCanRefer(t *testing.T) {
	pkgLevel := &goTarget{name: "Load", dir: "lib", pkg: "lib", importPath: "example.org/m/lib"}
	member := &goTarget{name: "Load", dir: "lib", pkg: "lib", importPath: "example.org/m/lib", member: true}
	const imports = "package x\nimport (\n\t\"errors\"\n\t\"example.org/m/lib\"\n)\n"
	const alias = "package x\nimport l \"example.org/m/lib\"\n"
	const dot = "package x\nimport . \"example.org/m/lib\"\n"
	const none = "package x\nimport \"errors\"\n"
	for _, tc := range []struct {
		target  *goTarget
		rel     string
		content string
		line    string
		want    bool
	}{
		{pkgLevel, "lib/tagged.go", "package lib\n", "var B = Load(3)", true},
		{pkgLevel, "x/a.go", imports, "lib.Load(1)", true},
		{pkgLevel, "x/a.go", imports, "other.Load()", false},
		{pkgLevel, "x/a.go", imports, "func Load() {}", false},
		{pkgLevel, "x/a.go", alias, "l.Load(1)", true},
		{pkgLevel, "x/a.go", dot, "Load(1)", true},
		{pkgLevel, "x/a.go", none, "lib.Load(1)", false},
		{member, "x/a.go", none, "store.Load()", true},
		{member, "x/a.go", none, "return a.b().Load()", true},
		{member, "x/a.go", imports, "v := T{Load: 1}", true},
		{member, "x/a.go", imports, "errors.Load()", false},
		{member, "x/a.go", none, "func Load() {}", false},
		{member, "x/a.go", none, "func (t T) Load() {}", false},
		{nil, "x/a.go", none, "func Load() {}", true},
	} {
		if got := tc.target.canRefer(tc.rel, []byte(tc.content))([]byte(tc.line)); got != tc.want {
			t.Errorf("member=%v %s %q = %v, want %v", tc.target != nil && tc.target.member, tc.rel, tc.line, got, tc.want)
		}
	}
}
