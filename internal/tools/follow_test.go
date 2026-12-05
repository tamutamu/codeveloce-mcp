package tools

import "testing"

func TestFollowForward(t *testing.T) {
	cases := []struct {
		name, text   string
		want         string
		line, column int
	}{
		{"method wrapper", "  query(key?: string) {\n    return getQueryParam(this.url, key)\n  }", "getQueryParam", 11, 12},
		{"member chain", "  run(x: number) {\n    return this.inner.exec(x)\n  }", "exec", 11, 23},
		{"awaited", "  async load() {\n    return await fetchAll()\n  }", "fetchAll", 11, 18},
		{"void wrapper", "function log(m: string) {\n  write(m)\n}", "write", 11, 3},
		{"function keyword", "export function f(a: number) {\n  return g<number>(a)\n}", "g", 11, 10},
		{"alias", "export const getQueryParam = _getQueryParam as (k: string) => string", "_getQueryParam", 10, 30},
		{"member alias", "export const parse = utils.parseUrl", "parseUrl", 10, 28},
		{"arrow expression", "export const f = (a: number): number => impl(a)", "impl", 10, 41},
		{"arrow block", "export const f = (a: number) => {\n  return impl(a)\n}", "impl", 11, 10},
		{"real work", "function f(a: number) {\n  const b = a * 2\n  if (b > 3) return b\n  log(b)\n  return g(b)\n}", "", 0, 0},
		{"call inside an expression", "function f(s: string) {\n  const t = String(s)\n  return t.toUpperCase() + '!'\n}", "", 0, 0},
		{"arrow doing work", "export const f = (a: string) => a.trim().length > 0", "", 0, 0},
		{"multi-line call", "function f(a: number) {\n  return g(\n    a, ')'\n  )\n}", "g", 11, 10},
		{"value", "export const limit = 10", "", 0, 0},
		{"interface", "export interface Shape {\n  area(): number\n}", "", 0, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := &followDecl{text: c.text, startLine: 10}
			got := d.forward()
			if c.want == "" {
				if got != nil {
					t.Fatalf("forward = %+v, want nil", got)
				}
				return
			}
			if got == nil || got.name != c.want || got.line != c.line || got.column != c.column {
				t.Fatalf("forward = %+v, want %s at %d:%d", got, c.want, c.line, c.column)
			}
		})
	}
}

func TestFollowBodyLinesTruncates(t *testing.T) {
	d := &followDecl{text: "a\nb\nc\n"}
	if got, cut := d.bodyLines(2); got != "a\nb" || !cut {
		t.Fatalf("bodyLines(2) = %q, %v", got, cut)
	}
	if got, cut := d.bodyLines(3); got != "a\nb\nc" || cut {
		t.Fatalf("bodyLines(3) = %q, %v", got, cut)
	}
}

func TestColumnOfNameSkipsStringText(t *testing.T) {
	cases := []struct {
		line string
		want int
	}{
		{"    return c.text(`by c.req.param: ${c.req.param('path')}`)", 44},
		{"const s = 'param' + param(x)", 21},
		{"log(\"a ${param}\", param)", 19},
		{"const t = `x ${ {a: 1}.a } param`", 28}, // only in text: first occurrence
		{"param(1)", 1},
	}
	for _, c := range cases {
		got, err := columnOfName([]byte(c.line), 1, "param")
		if err != nil || got != c.want {
			t.Errorf("columnOfName(%q) = %d, %v; want %d", c.line, got, err, c.want)
		}
	}
}
