package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

// check_errors also checks the files importing the changed ones. On Hono a
// changed return type in utils/url.ts sent 24 importers to tsserver, 10 s,
// most of it hono.test.ts, which imports getPath and RegExpRouter: neither
// changed its type (the router edit was inside a method body). On FastAPI a
// field rename done with sed sent 300 importers to Pyright (26 s, cut at the
// limit), since fastapi/__init__.py re-exports routing.py. An importer can
// only get a new error from a name it imports whose type changed, so for
// TypeScript and Python the changed declarations' signatures are compared
// with HEAD (the server's hover, with the committed content shown to it) and
// an importer whose imported names all kept their type is not checked.
// Declarations of the same file that mention a changed one are compared too:
// their inferred type can follow it. Anything that cannot be told apart that
// way counts as changed.

// exportChange is what a module's importers can see change: some top-level
// names, or anything (all).
type exportChange struct {
	all   bool
	names map[string]bool
}

func (c *exportChange) empty() bool { return c == nil || !c.all && len(c.names) == 0 }

// surfaceMaxHovers bounds the declarations compared per file; past it the
// file counts as changed whole.
const surfaceMaxHovers = 120

// tsStatement matches an import or export statement with a module specifier,
// its clause spanning lines: `import { a,\n b } from './x'`.
var tsStatement = regexp.MustCompile(`(?m)^[ \t]*(import|export)\s+(?:type\s+)?([^;'"]*?)\s*from\s*['"]([^'"]+)['"]`)

// tsNamedClause is `{ a, type b, c as d }`.
var tsNamedClause = regexp.MustCompile(`^\{([^{}]*)\}$`)

var tsSurfaceExtensions = map[string]bool{".ts": true, ".tsx": true, ".mts": true, ".cts": true}

// surfaceLanguage is how one language's modules, imports and comments read.
type surfaceLanguage struct {
	sources    map[string]bool // extensions whose declarations are compared
	comment    func(lines []string, r lineRange) bool
	moduleKeys func(root, rel string) []string
	affected   func(content []byte, rel string, visible map[string]*exportChange) bool
	reexported func(content []byte, rel string, visible map[string]*exportChange) *exportChange
	reexports  func(rel string) bool // files whose imports are re-exports
}

var surfaceLanguages = map[string]surfaceLanguage{
	"typescript-javascript": {
		sources: tsSurfaceExtensions, comment: tsCommentOnly, moduleKeys: tsModuleKeys,
		affected: tsAffected, reexported: tsReexported,
		reexports: func(string) bool { return true },
	},
	"python": {
		sources: map[string]bool{".py": true}, comment: pyCommentOnly,
		moduleKeys: func(_, rel string) []string { return []string{pyModuleKey(rel)} },
		affected:   pyAffected, reexported: pyReexported,
		reexports: func(rel string) bool { return path.Base(rel) == "__init__.py" },
	},
}

// narrowTSDependents drops the TypeScript and Python importers that import
// nothing whose type changed. changed are the edited files, dependents their
// importers as dependentFiles found them. It takes the overlay write lock:
// the caller must not hold the read lock.
func (e *Engine) narrowTSDependents(ctx context.Context, changed, dependents []string) (kept, skipped []string) {
	visible, ok := e.changedExports(ctx, changed, importedBy(e.WS.Root(), changed, dependents))
	if !ok {
		return dependents, nil
	}
	root := e.WS.Root()
	contents := map[string][]byte{}
	read := func(rel string) []byte {
		if c, ok := contents[rel]; ok {
			return c
		}
		c, _ := os.ReadFile(filepath.Join(root, rel))
		contents[rel] = c
		return c
	}
	// Re-exporters pass on what their sources changed; dependentFiles follows
	// the same hops (`export … from`, a package's __init__.py).
	for key, lang := range surfaceLanguages {
		vis := visible[key]
		if vis == nil {
			continue
		}
		for round := 0; round < dependentRounds; round++ {
			grew := false
			for _, dep := range dependents {
				if p, err := language.FromPath(dep); err != nil || p.SessionKey != key || !lang.reexports(dep) {
					continue
				}
				passed := lang.reexported(read(dep), dep, vis)
				if passed.empty() {
					continue
				}
				for _, mk := range lang.moduleKeys(root, dep) {
					prev := vis[mk]
					if prev == nil {
						prev = &exportChange{names: map[string]bool{}}
						vis[mk] = prev
					}
					if passed.all && !prev.all {
						prev.all, grew = true, true
					}
					for n := range passed.names {
						if !prev.names[n] {
							prev.names[n], grew = true, true
						}
					}
				}
			}
			if !grew {
				break
			}
		}
	}
	for _, dep := range dependents {
		if p, err := language.FromPath(dep); err == nil {
			if lang, ok := surfaceLanguages[p.SessionKey]; ok && visible[p.SessionKey] != nil && !lang.affected(read(dep), dep, visible[p.SessionKey]) {
				skipped = append(skipped, dep)
				continue
			}
		}
		kept = append(kept, dep)
	}
	return kept, skipped
}

// changedExports compares, for every changed TypeScript and Python file, the
// hover signature of each declaration the diff touches, and of each one of
// the same file that mentions a changed one, with the one at HEAD. It
// returns per language the top-level names that changed, keyed like
// dependentFiles' targets. A language without a changed file is absent: its
// importers are not narrowed. ok is false when nothing can be narrowed.
func (e *Engine) changedExports(ctx context.Context, changed []string, imported func(rel string) bool) (map[string]map[string]*exportChange, bool) {
	root := e.WS.Root()
	var files []reviewFile
	out := map[string]map[string]*exportChange{}
	changes := map[string]*exportChange{} // rel -> its change
	for _, rel := range changed {
		p, err := language.FromPath(rel)
		if err != nil {
			continue
		}
		lang, ok := surfaceLanguages[p.SessionKey]
		if !ok {
			continue
		}
		s, err := e.Sessions.ForPath(p.SessionKey, rel)
		if err == nil {
			err = s.Ensure(ctx) // capabilities are known once it runs
		}
		if err != nil {
			return nil, false
		}
		full := filepath.Join(root, rel)
		change := &exportChange{names: map[string]bool{}}
		changes[rel] = change
		if out[p.SessionKey] == nil {
			out[p.SessionKey] = map[string]*exportChange{}
		}
		for _, key := range lang.moduleKeys(root, rel) {
			out[p.SessionKey][key] = change
		}
		_, statErr := os.Stat(full)
		tracked := exec.CommandContext(ctx, "git", "-C", root, "cat-file", "-e", "HEAD:./"+rel).Run() == nil
		if !lang.sources[path.Ext(rel)] || statErr != nil || !tracked || !s.Capabilities().DocumentSymbol || !capable(s.Capabilities(), "hover") {
			change.all = true
			continue
		}
		if !imported(rel) {
			// No dependent or other changed file names this module (a test
			// file): nothing reads its exports, so its signatures are not
			// compared and its committed content is not shown to the server.
			continue
		}
		files = append(files, reviewFile{rel: rel, full: full, p: p, s: s, tracked: true})
	}
	if len(out) == 0 {
		return nil, false
	}
	if len(files) == 0 {
		return out, true
	}
	rels := make([]string, len(files))
	for i, f := range files {
		rels[i] = f.rel
	}
	oldRanges, curRanges, err := diffRanges(ctx, root, rels...)
	if err != nil {
		return nil, false
	}
	for _, f := range files {
		if len(oldRanges[f.rel])+len(curRanges[f.rel]) == 0 {
			// Listed as changed, yet without a changed line: do not take it
			// for a file that kept its types.
			changes[f.rel].all = true
		}
	}
	committed, current := map[string][]byte{}, map[string][]byte{}
	for _, f := range files {
		text, err := exec.CommandContext(ctx, "git", "-C", root, "show", "HEAD:./"+f.rel).Output()
		if err != nil {
			return nil, false
		}
		committed[f.rel] = text
		current[f.rel], _ = os.ReadFile(f.full)
	}
	e.OverlayMu.Lock()
	defer e.OverlayMu.Unlock()
	nowSyms, headSyms := map[string][]reviewSymbol{}, map[string][]reviewSymbol{}
	for _, f := range files {
		syms, err := e.reviewSymbols(ctx, f)
		if err != nil {
			return nil, false
		}
		nowSyms[f.rel] = syms
	}
	// Declarations the diff touched, on either side, by key.
	touched := map[string]map[string]bool{}
	mark := func(f reviewFile, syms []reviewSymbol, ranges []lineRange, text []byte) {
		if touched[f.rel] == nil {
			touched[f.rel] = map[string]bool{}
		}
		lines := strings.Split(string(text), "\n")
		for _, r := range ranges {
			inside := false
			for _, s := range syms {
				if !strings.Contains(s.key, ".") && r.overlaps(s.line, s.endLine) {
					inside = true
				}
			}
			// A doc comment sits above its declaration, outside its range;
			// a rename rewrites the name there too.
			if !inside && !surfaceLanguages[f.p.SessionKey].comment(lines, r) {
				changes[f.rel].all = true // an import, an export list, a top-level statement
			}
		}
		for _, s := range touchedSymbols(syms, ranges) {
			touched[f.rel][s.key] = true
		}
	}
	for _, f := range files {
		mark(f, nowSyms[f.rel], curRanges[f.rel], current[f.rel])
	}
	// A file whose every edit is inside the body of a function that returns
	// no value keeps its exported types: nothing to compare, and its
	// committed content need not be shown to the server.
	files = slices.DeleteFunc(files, func(f reviewFile) bool {
		if changes[f.rel].all || len(touched[f.rel]) == 0 {
			return false
		}
		for key := range touched[f.rel] {
			if !voidBodyEdit(nowSyms[f.rel], key, curRanges[f.rel], oldRanges[f.rel], current[f.rel], committed[f.rel]) {
				return false
			}
		}
		return true
	})
	// Signatures now and at HEAD of the declarations compared so far. A
	// round compares the pending keys; the next one adds the declarations
	// that mention a name whose signature changed, since their inferred type
	// can follow it. A body edit stops after the first round.
	now, head := map[string]map[string]string{}, map[string]map[string]string{}
	pending := map[string]map[string]bool{}
	for _, f := range files {
		now[f.rel], head[f.rel] = map[string]string{}, map[string]string{}
		pending[f.rel] = map[string]bool{}
		for key := range touched[f.rel] {
			pending[f.rel][key] = true
		}
	}
	overlay := func(fn func()) bool {
		defer func() {
			for _, f := range files {
				_, _ = e.Docs.Sync(context.WithoutCancel(ctx), f.s, f.full, f.p.LanguageID)
			}
		}()
		for _, f := range files {
			if err := e.Docs.Overlay(f.s, f.full, f.p.LanguageID, committed[f.rel]); err != nil {
				return false
			}
		}
		fn()
		return true
	}
	byKey := func(syms []reviewSymbol) map[string]reviewSymbol {
		m := map[string]reviewSymbol{}
		for _, s := range syms {
			m[s.key] = s
		}
		return m
	}
	for round := 0; round < 3; round++ {
		todo := false
		for _, f := range files {
			if !changes[f.rel].all && len(pending[f.rel]) > 0 {
				todo = true
			}
		}
		if !todo {
			break
		}
		for _, f := range files {
			syms := byKey(nowSyms[f.rel])
			for key := range pending[f.rel] {
				if s, ok := syms[key]; ok {
					now[f.rel][key] = e.hoverSignature(ctx, f, s)
				}
			}
		}
		var lost bool
		ok := overlay(func() {
			for _, f := range files {
				if round == 0 {
					syms, err := e.symbolsOf(ctx, f, document.FileURI(f.full))
					if err != nil {
						lost = true
						return
					}
					headSyms[f.rel] = syms
					before := len(touched[f.rel])
					mark(f, syms, oldRanges[f.rel], committed[f.rel])
					if len(touched[f.rel]) != before {
						// A declaration only HEAD had (removed or renamed)
						// is compared as missing now.
						for key := range touched[f.rel] {
							pending[f.rel][key] = true
						}
					}
				}
				syms := byKey(headSyms[f.rel])
				for key := range pending[f.rel] {
					if s, ok := syms[key]; ok {
						head[f.rel][key] = e.hoverSignature(ctx, f, s)
					}
				}
			}
		})
		if !ok || lost {
			return nil, false
		}
		for _, f := range files {
			change := changes[f.rel]
			kinds := map[string]int{}
			for _, s := range append(append([]reviewSymbol{}, nowSyms[f.rel]...), headSyms[f.rel]...) {
				kinds[s.key] = s.kind
			}
			changedNow := map[string]bool{}
			for key := range pending[f.rel] {
				if k := kinds[key]; k == symbolModule || k == symbolNamespace {
					change.all = true
				}
				before, hadBefore := head[f.rel][key]
				after, hasNow := now[f.rel][key]
				if _, inNow := byKey(nowSyms[f.rel])[key]; inNow && !hasNow {
					after, hasNow = e.hoverSignature(ctx, f, byKey(nowSyms[f.rel])[key]), true
					now[f.rel][key] = after
				}
				if !hadBefore || !hasNow || before == "" || before != after || tsTruncated(after) {
					top := strings.SplitN(key, ".", 2)[0]
					if !change.names[top] {
						changedNow[top] = true
					}
					change.names[top] = true
				}
			}
			compared := map[string]bool{}
			for key := range now[f.rel] {
				compared[key] = true
			}
			for key := range head[f.rel] {
				compared[key] = true
			}
			pending[f.rel] = surfaceExpansion(changedNow, change.names, nowSyms[f.rel], current[f.rel], compared)
			if len(compared)+len(pending[f.rel]) > surfaceMaxHovers {
				change.all = true
			}
		}
	}
	for _, f := range files {
		if len(pending[f.rel]) > 0 && !changes[f.rel].all {
			changes[f.rel].all = true // the inference chain was longer than three rounds
		}
	}
	return out, true
}

// surfaceExpansion returns the keys of the declarations (with their
// members) not yet compared whose top-level text mentions a name in
// changedNow; declarations already counted as changed are left out.
func surfaceExpansion(changedNow, changedAll map[string]bool, syms []reviewSymbol, text []byte, compared map[string]bool) map[string]bool {
	out := map[string]bool{}
	if len(changedNow) == 0 {
		return out
	}
	lines := strings.Split(string(text), "\n")
	mentions := map[string]bool{}
	for _, s := range syms {
		if strings.Contains(s.key, ".") || changedAll[s.name] || s.line < 1 || s.endLine > len(lines) || s.line > s.endLine {
			continue
		}
		body := []byte(strings.Join(lines[s.line-1:s.endLine], "\n"))
		for n := range changedNow {
			if identifierHits(body, []byte(n)) > 0 {
				mentions[s.name] = true
				break
			}
		}
	}
	for _, s := range syms {
		if mentions[strings.SplitN(s.key, ".", 2)[0]] && !compared[s.key] {
			out[s.key] = true
		}
	}
	return out
}

// hoverSignature is the code part of the server's hover for a declaration,
// without its documentation: an edited doc comment is not a type change.
func (e *Engine) hoverSignature(ctx context.Context, f reviewFile, s reviewSymbol) string {
	var raw json.RawMessage
	callCtx, cancel := e.callContext(ctx)
	err := f.s.Request(callCtx, "textDocument/hover", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: document.FileURI(f.full)}, "position": s.sel}, &raw)
	cancel()
	if err != nil || isNullJSON(raw) {
		return ""
	}
	var h protocol.Hover
	if json.Unmarshal(raw, &h) != nil {
		return ""
	}
	text, _ := hoverText(h.Contents)
	if start := strings.Index(text, "```"); start >= 0 {
		rest := text[start+3:]
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			rest = rest[nl+1:]
		}
		if end := strings.Index(rest, "```"); end >= 0 {
			return strings.TrimSpace(rest[:end])
		}
	}
	return strings.TrimSpace(text)
}

// tsTruncated reports a type the server printed in part ("… 5 more …").
func tsTruncated(sig string) bool {
	return strings.Contains(sig, "more ...") || strings.HasSuffix(sig, "...")
}

// tsModuleKeys lists the keys under which rel is imported: its path without
// extension, and its directory when it is that directory's index file.
func tsModuleKeys(root, rel string) []string {
	rel = filepath.ToSlash(rel)
	base := strings.TrimSuffix(rel, path.Ext(rel))
	keys := []string{base}
	if dir := path.Dir(base); path.Base(base) == "index" && !tsFileExists(root, dir) {
		keys = append(keys, dir)
	}
	return keys
}

// tsResolve maps a relative specifier in rel to a key of visible.
func tsResolve(rel, spec string, visible map[string]*exportChange) (*exportChange, bool) {
	if !strings.HasPrefix(spec, ".") {
		return nil, false
	}
	resolved := path.Clean(path.Join(path.Dir(filepath.ToSlash(rel)), spec))
	if c, ok := visible[resolved]; ok {
		return c, true
	}
	c, ok := visible[strings.TrimSuffix(resolved, path.Ext(resolved))]
	return c, ok
}

// tsClauseNames returns the exported names a statement clause takes, or
// all for a default, namespace or anything else it cannot read.
func tsClauseNames(clause string) (names []string, all bool) {
	clause = strings.TrimSpace(clause)
	m := tsNamedClause.FindStringSubmatch(clause)
	if m == nil {
		return nil, true
	}
	for _, part := range strings.Split(m[1], ",") {
		fields := strings.Fields(part)
		if len(fields) > 0 && fields[0] == "type" {
			fields = fields[1:]
		}
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "default" {
			return nil, true
		}
		names = append(names, fields[0])
	}
	return names, false
}

// tsAffected reports whether the file content (at rel) imports a name whose
// type changed in one of the visible modules. A reference it cannot read as
// a named import counts as affected.
func tsAffected(content []byte, rel string, visible map[string]*exportChange) bool {
	parsed := 0
	for _, m := range tsStatement.FindAllSubmatch(content, -1) {
		change, ok := tsResolve(rel, string(m[3]), visible)
		if !ok {
			continue
		}
		parsed++
		if change.empty() {
			continue
		}
		names, all := tsClauseNames(string(m[2]))
		if all || change.all {
			return true
		}
		for _, n := range names {
			if change.names[n] {
				return true
			}
		}
	}
	// import('./x'), require('./x') and `import './x'` name a module without
	// a clause: if any of them reaches a changed module, check the file.
	refs := 0
	for _, m := range tsImportSpecifier.FindAllSubmatch(content, -1) {
		if _, ok := tsResolve(rel, string(m[1]), visible); ok {
			refs++
		}
	}
	return refs > parsed
}

// tsReexported returns what a file re-exports (`export * from`, `export { a }
// from`) of what the visible modules changed.
func tsReexported(content []byte, rel string, visible map[string]*exportChange) *exportChange {
	out := &exportChange{names: map[string]bool{}}
	for _, m := range tsStatement.FindAllSubmatch(content, -1) {
		if string(m[1]) != "export" {
			continue
		}
		change, ok := tsResolve(rel, string(m[3]), visible)
		if !ok || change.empty() {
			continue
		}
		clause := strings.TrimSpace(string(m[2]))
		if clause == "*" {
			if change.all {
				out.all = true
			}
			for n := range change.names {
				out.names[n] = true
			}
			continue
		}
		mm := tsNamedClause.FindStringSubmatch(clause)
		if mm == nil || change.all {
			out.all = true // `export * as ns`, or a module that changed whole
			continue
		}
		for _, part := range strings.Split(mm[1], ",") {
			fields := strings.Fields(part)
			if len(fields) > 0 && fields[0] == "type" {
				fields = fields[1:]
			}
			if len(fields) == 0 || !change.names[fields[0]] {
				continue
			}
			name := fields[0]
			if len(fields) == 3 && fields[1] == "as" {
				name = fields[2]
			}
			out.names[name] = true
		}
	}
	return out
}

// tsCommentOnly reports whether every line of r (1-based) is part of a
// comment: `//`, or a `/* … */` block line starting with `/*`, `*` or `*/`.
func tsCommentOnly(lines []string, r lineRange) bool {
	if r.start < 1 || r.end > len(lines) {
		return false
	}
	for n := r.start; n <= r.end; n++ {
		t := strings.TrimSpace(lines[n-1])
		if !strings.HasPrefix(t, "//") && !strings.HasPrefix(t, "/*") && !strings.HasPrefix(t, "*") {
			return false
		}
	}
	return true
}

// importedBy reports whether a changed file may be imported: the text of a
// dependent or of another changed file spells its module stem (the base
// name without extension; the directory for index and __init__ files).
// Spelling it elsewhere only costs a comparison.
func importedBy(root string, changed, dependents []string) func(string) bool {
	texts := map[string][]byte{}
	for _, rel := range append(append([]string{}, dependents...), changed...) {
		if _, ok := texts[rel]; !ok {
			texts[rel], _ = os.ReadFile(filepath.Join(root, rel))
		}
	}
	return func(rel string) bool {
		stem := strings.TrimSuffix(path.Base(rel), path.Ext(rel))
		if stem == "index" || stem == "__init__" {
			stem = path.Base(path.Dir(rel))
		}
		if stem == "" || stem == "." {
			return true
		}
		for other, text := range texts {
			if other != rel && bytes.Contains(text, []byte(stem)) {
				return true
			}
		}
		return false
	}
}

// valuedReturn matches a statement that gives a function a result type:
// `return <expr>` or `yield` (TypeScript and Python).
var valuedReturn = regexp.MustCompile(`\breturn\s*[^\s;})]|\byield\b`)

// voidBodyEdit reports whether every edit touching the function-like
// declaration key lies strictly inside its block body, and neither the body
// now nor the lines the change removed return a value. Its signature line
// and closing line are then the same at HEAD, and its type is the declared
// parameters returning void (None), so its importers see no change.
func voidBodyEdit(syms []reviewSymbol, key string, cur, old []lineRange, current, committed []byte) bool {
	var sym *reviewSymbol
	for i := range syms {
		if syms[i].key == key {
			sym = &syms[i]
		}
	}
	const method, constructor, function = 6, 9, 12
	if sym == nil || (sym.kind != method && sym.kind != constructor && sym.kind != function) {
		return false
	}
	lines := strings.Split(string(current), "\n")
	if sym.line < 1 || sym.endLine > len(lines) || sym.endLine <= sym.line+1 {
		return false
	}
	head := strings.TrimSpace(lines[sym.line-1])
	if !strings.HasSuffix(head, "{") && !strings.HasSuffix(head, ":") {
		return false // a multi-line signature or an expression body
	}
	inside := false
	for _, r := range cur {
		if !r.overlaps(sym.line, sym.endLine) {
			continue
		}
		if r.start <= sym.line || r.end >= sym.endLine {
			return false
		}
		inside = true
	}
	if !inside {
		return false
	}
	for n := sym.line; n <= sym.endLine; n++ {
		if valuedReturn.MatchString(lines[n-1]) {
			return false
		}
	}
	before := strings.Split(string(committed), "\n")
	for _, r := range old {
		for n := r.start; n <= r.end && n <= len(before); n++ {
			if n >= 1 && valuedReturn.MatchString(before[n-1]) {
				return false
			}
		}
	}
	return true
}
