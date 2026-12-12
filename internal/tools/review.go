package tools

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

type reviewDecl struct {
	name, path, body string
	line, column     int
	iface            bool
}

type reviewFinding struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Reason string `json:"reason"`
}

type reviewSource struct {
	engine *Engine
	path   string
}

type reviewReport struct {
	lines               map[reviewSource][]string
	warnings            []string
	errors, uses, tests []reviewFinding
	existing            int
}

func (r *reviewReport) warn(message string) {
	if !slices.Contains(r.warnings, message) {
		r.warnings = append(r.warnings, message)
	}
}

func (r *reviewReport) result(files reviewFiles, limit int) map[string]any {
	findings := slices.Concat(r.errors, r.uses, r.tests)
	truncated := len(findings) > limit
	if truncated {
		r.warn(fmt.Sprintf("%d more findings; increase limit", len(findings)-limit))
	}
	return map[string]any{"changes": files, "findings": findings[:min(limit, len(findings))], "total": len(findings), "preexisting_errors": r.existing, "meta": core.Meta{Complete: len(r.warnings) == 0, Truncated: truncated, Warnings: r.warnings}}
}

// Use the syntax tree to identify edited declarations. References and
// implementations are resolved by the language server, never by name alone.
func reviewDeclarations(path string, src []byte) (map[string]reviewDecl, error) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	result := map[string]reviewDecl{}
	add := func(name *ast.Ident, key string, n ast.Node, iface bool) {
		if !name.IsExported() {
			return
		}
		var buf bytes.Buffer
		if err := format.Node(&buf, fs, n); err != nil {
			return
		}
		pos := fs.PositionFor(name.Pos(), false)
		result[key] = reviewDecl{key, path, buf.String(), pos.Line, len([]rune(string(src[pos.Offset-pos.Column+1:pos.Offset]))) + 1, iface}
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			key := d.Name.Name
			if d.Recv != nil {
				typ := d.Recv.List[0].Type
				if ptr, ok := typ.(*ast.StarExpr); ok {
					typ = ptr.X
				}
				switch v := typ.(type) {
				case *ast.IndexExpr:
					typ = v.X
				case *ast.IndexListExpr:
					typ = v.X
				}
				id, ok := typ.(*ast.Ident)
				if !ok {
					continue
				}
				key = id.Name + "." + key
			}
			add(d.Name, key, d, false)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					_, iface := s.Type.(*ast.InterfaceType)
					add(s.Name, s.Name.Name, s, iface)
				case *ast.ValueSpec:
					for _, id := range s.Names {
						add(id, id.Name, s, false)
					}
				}
			}
		}
	}
	return result, nil
}

func reviewRead(e *Engine, path string) ([]byte, error) {
	if e == nil {
		return nil, nil
	}
	info, err := os.Lstat(filepath.Join(e.WS.Root(), path))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
		return nil, fmt.Errorf("not a regular source file under 4 MiB")
	}
	return readWorkspaceFile(e.WS, path)
}

// ReviewChanges compares the current Go worktree to an isolated HEAD. It
// neither runs tests nor edits the checkout. Missing evidence stays explicit.
func (e *Engine) ReviewChanges(ctx context.Context, in map[string]any) (map[string]any, error) {
	limit, err := core.ClampLimit(intVal(in, "limit"), 100, 10)
	if err != nil {
		return nil, err
	}
	files, paths, err := reviewStatus(ctx, e.WS.Root())
	if err != nil {
		return nil, err
	}
	r := &reviewReport{}
	if len(paths) == 0 {
		return r.result(files, limit), nil
	}
	if !e.Sessions.Configured("go") {
		return nil, core.NewError(core.UnsupportedLanguage, "review_changes requires a Go language server")
	}
	base, cleanup, err := e.reviewBase(ctx)
	if err != nil {
		r.warn("HEAD unavailable; diagnostics and unchanged uses cannot be confirmed: " + err.Error())
	} else {
		defer cleanup()
	}
	if len(paths) > baselineMaxChanged {
		paths = paths[:baselineMaxChanged]
		r.warn("only the first 40 changed Go files were inspected")
	}
	var current, old []reviewDecl
	for _, p := range paths {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var versions [2]map[string]reviewDecl
		for i, engine := range []*Engine{base, e} {
			src, err := reviewRead(engine, p)
			if err != nil {
				r.warn(p + ": " + err.Error())
				continue
			}
			if src == nil || strings.HasSuffix(p, "_test.go") {
				continue
			}
			if goBuildConstrained(src) {
				r.warn(p + ": build-constrained file skipped")
				continue
			}
			versions[i], err = reviewDeclarations(p, src)
			if err != nil {
				r.warn(p + ": incomplete Go syntax")
			}
		}
		for _, key := range slices.Sorted(maps.Keys(versions[1])) {
			decl := versions[1][key]
			if prev := versions[0][key]; prev.body != decl.body {
				current = append(current, decl)
				if prev.iface {
					old = append(old, prev)
				}
			}
		}
		for _, key := range slices.Sorted(maps.Keys(versions[0])) {
			if _, ok := versions[1][key]; !ok {
				old = append(old, versions[0][key])
			}
		}
	}
	scope := slices.Concat(paths, e.dependentFiles(paths))
	if base != nil {
		scope = append(scope, base.dependentFiles(paths)...)
	}
	slices.Sort(scope)
	scope = slices.Compact(scope)
	now, checked := r.diagnostics(ctx, e, scope)
	prior, priorChecked := r.diagnostics(ctx, base, scope)
	// Match diagnostics as a multiset so a second identical error is retained.
	counts := map[string]int{}
	for _, d := range prior {
		if line := r.matchLine(base, e, d.Path, d.Range.Start.Line); line > 0 {
			counts[fmt.Sprintf("%s\x00%d:%d:%s", d.Path, line, d.Range.Start.Column, d.Message)]++
		}
	}
	for _, d := range now {
		key := fmt.Sprintf("%s\x00%d:%d:%s", d.Path, d.Range.Start.Line, d.Range.Start.Column, d.Message)
		if counts[key] > 0 {
			counts[key]--
			r.existing++
			continue
		}
		kind := "new_error"
		if base == nil || !priorChecked[d.Path] && !slices.Contains(files.Untracked, d.Path) {
			kind = "current_error"
			if base != nil {
				if _, err := os.Stat(filepath.Join(base.WS.Root(), d.Path)); os.IsNotExist(err) {
					kind = "new_error"
				}
			}
		}
		r.errors = append(r.errors, reviewFinding{kind, d.Path, d.Range.Start.Line, d.Range.Start.Column, d.Message})
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	e.OverlayMu.RLock()
	defer e.OverlayMu.RUnlock()
	seen := map[reviewFinding]bool{}
	for i, d := range slices.Concat(current, old) {
		if i >= 24 {
			r.warn("only the first 24 changed declarations were inspected")
			break
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		source := e
		if i >= len(current) {
			source = base
		}
		if source == nil {
			continue
		}
		r.related(ctx, d, source, e, base, checked, seen)
	}
	return r.result(files, limit), nil
}

func (r *reviewReport) diagnostics(ctx context.Context, e *Engine, scope []string) ([]core.Diagnostic, map[string]bool) {
	checked := map[string]bool{}
	if e == nil {
		return nil, checked
	}
	var paths []string
	for _, p := range scope {
		if !strings.HasSuffix(p, ".go") {
			continue
		}
		if _, err := e.WS.Resolve(p); err == nil {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return nil, checked
	}
	out, err := e.CheckErrors(ctx, map[string]any{"paths": paths})
	if err != nil {
		r.warn(err.Error())
		return nil, checked
	}
	for _, w := range out["meta"].(core.Meta).Warnings {
		r.warn(w)
	}
	for _, p := range out["files"].([]string) {
		checked[p] = true
	}
	for _, p := range out["build_tagged"].([]string) {
		r.warn(p + ": build tags not checked")
	}
	var errors []core.Diagnostic
	for _, d := range out["diagnostics"].([]core.Diagnostic) {
		if d.Severity == "error" {
			errors = append(errors, d)
		}
	}
	return errors, checked
}

func (r *reviewReport) related(ctx context.Context, d reviewDecl, source, current, base *Engine, checked map[string]bool, seen map[reviewFinding]bool) {
	queries := []string{"references"}
	if d.iface {
		queries = append(queries, "implementation")
	}
	for _, capability := range queries {
		name, kind := "find_references", "use"
		if capability == "implementation" {
			name, kind = "find_implementations", "implementation"
		}
		args := map[string]any{"path": d.path, "line": d.line, "column": d.column, "relation_view": "lines"}
		out, err := source.Relationship(ctx, name, "textDocument/"+capability, capability, args)
		if err != nil {
			r.warn(d.name + " " + name + ": " + err.Error())
			continue
		}
		if !out["meta"].(core.Meta).Complete {
			r.warn(d.name + " " + name + " incomplete")
		}
		for _, loc := range out["locations"].([]core.Location) {
			if loc.Path == d.path && loc.Range.Start.Line == d.line && loc.Range.Start.Column == d.column {
				continue
			}
			test := strings.HasSuffix(loc.Path, "_test.go")
			pos := loc.Range.Start
			reason := fmt.Sprintf("%s (%s:%d)", d.name, d.path, d.line)
			if source == base {
				reason = "HEAD " + reason
			}
			if source == base || !test && base != nil {
				other := base
				if source == base {
					other = current
				}
				line := r.matchLine(source, other, loc.Path, pos.Line)
				if line == 0 {
					continue
				}
				if source == base {
					pos.Line = line
				}
			}
			if !checked[loc.Path] && !test {
				r.warn(loc.Path + ": outside diagnostic coverage")
			}
			finding := reviewFinding{kind, loc.Path, pos.Line, pos.Column, reason}
			if test {
				finding.Kind = "test"
			}
			if seen[finding] {
				continue
			}
			seen[finding] = true
			if test {
				r.tests = append(r.tests, finding)
			} else {
				r.uses = append(r.uses, finding)
			}
		}
	}
}

// A declaration edit can shift otherwise untouched uses in the same file.
// Compare full source lines, since previews may be clipped.
func (r *reviewReport) sourceLines(e *Engine, path string) []string {
	if r.lines == nil {
		r.lines = make(map[reviewSource][]string)
	}
	key := reviewSource{e, path}
	if lines, ok := r.lines[key]; ok {
		return lines
	}
	src, err := reviewRead(e, path)
	var lines []string
	if err != nil {
		r.warn(path + ": " + err.Error())
	} else if src != nil {
		lines = strings.Split(strings.ReplaceAll(string(src), "\r\n", "\n"), "\n")
	}
	r.lines[key] = lines
	return lines
}

func (r *reviewReport) matchLine(from, to *Engine, path string, line int) int {
	a, b := r.sourceLines(from, path), r.sourceLines(to, path)
	if line < 1 || line > len(a) {
		return 0
	}
	text := a[line-1]
	if line <= len(b) && b[line-1] == text {
		return line
	}
	i := slices.Index(b, text)
	if i < 0 {
		return 0
	}
	if slices.Contains(b[i+1:], text) || slices.Index(a, text) != line-1 || slices.Contains(a[line:], text) {
		r.warn(path + ": ambiguous moved line")
		return 0
	}
	return i + 1
}
