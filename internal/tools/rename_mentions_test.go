package tools

import (
	"strings"
	"testing"
)

func TestRenameMentionsRewritesCommentsAndStringsOnly(t *testing.T) {
	src := strings.Join([]string{
		"/**",
		" * mergePath('/api', '/users') // '/api/users'",
		" */",
		"export const joinRoutePath = (a: string) => a",
		"const other = { mergePath: 1 }  // other.mergePath stays code",
		"describe('mergePath', () => {",
		"  it(`mergePath ${mergePath} x`, () => {})",
		"  const mergePathology = 'mergePathology'",
		"})",
		"",
	}, "\n")
	got, mentions := renameMentions("typescript-javascript", "a.ts", []byte(src), "mergePath", "joinRoutePath")
	want := strings.Join([]string{
		"/**",
		" * joinRoutePath('/api', '/users') // '/api/users'",
		" */",
		"export const joinRoutePath = (a: string) => a",
		"const other = { mergePath: 1 }  // other.joinRoutePath stays code",
		"describe('joinRoutePath', () => {",
		"  it(`joinRoutePath ${mergePath} x`, () => {})",
		"  const mergePathology = 'mergePathology'",
		"})",
		"",
	}, "\n")
	if string(got) != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	var lines []int
	for _, m := range mentions {
		lines = append(lines, m.Line)
	}
	if len(lines) != 4 || lines[0] != 2 || lines[1] != 5 || lines[2] != 6 || lines[3] != 7 {
		t.Fatalf("mention lines = %v", lines)
	}
	if mentions[2].Text != "describe('joinRoutePath', () => {" {
		t.Fatalf("mention text = %q", mentions[2].Text)
	}
}

func TestRenameMentionsGoAndPython(t *testing.T) {
	goSrc := "// Sanitize cleans p.\nfunc Clean(p string) string { return \"Sanitize\" + `Sanitize` + string('S') }\nvar x = Sanitize\n"
	got, mentions := renameMentions("go", "a.go", []byte(goSrc), "Sanitize", "Clean")
	if string(got) != "// Clean cleans p.\nfunc Clean(p string) string { return \"Clean\" + `Clean` + string('S') }\nvar x = Sanitize\n" || len(mentions) != 2 {
		t.Fatalf("go: %q %v", got, mentions)
	}
	pySrc := "def run():\n    \"\"\"Calls run_helper.\n    run_helper again\"\"\"\n    # run_helper here\n    return run_helper('run_helper')\n"
	got, _ = renameMentions("python", "a.py", []byte(pySrc), "run_helper", "assist")
	if string(got) != "def run():\n    \"\"\"Calls assist.\n    assist again\"\"\"\n    # assist here\n    return run_helper('assist')\n" {
		t.Fatalf("python: %q", got)
	}
}

// A plain word is English in comments and a key in strings: renaming
// FastAPI's Dependant.path must not touch ctx["path"] or "the path of".
func TestRenameMentionsSkipPlainWords(t *testing.T) {
	src := "# the path of the route\nctx[\"path\"] = dependant.route_path\n"
	got, mentions := renameMentions("python", "a.py", []byte(src), "path", "route_path")
	if string(got) != src || len(mentions) != 0 {
		t.Fatalf("plain word rewritten: %q %v", got, mentions)
	}
	for name, want := range map[string]bool{"path": false, "dependencies": false, "mergePath": true,
		"Sanitize": true, "create_model_field": true, "_private": false, "v2": true} {
		if identifierShaped(name) != want {
			t.Errorf("identifierShaped(%q) = %v, want %v", name, !want, want)
		}
	}
}

func TestRenameMentionsUnknownLanguageUnchanged(t *testing.T) {
	src := []byte("<!-- mergePath -->")
	got, mentions := renameMentions("html", "a.html", src, "mergePath", "x")
	if string(got) != string(src) || mentions != nil {
		t.Fatalf("html changed: %q", got)
	}
}
