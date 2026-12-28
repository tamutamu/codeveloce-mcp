package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// reviewRemovedBatch is how many removed declarations are asked about each
// time the servers are shown the committed files.
const reviewRemovedBatch = 10

// reviewBudget is how long one call asks about changed declarations before it
// hands the rest to a following call. Agents give a tool call about a minute.
var reviewBudget = 40 * time.Second

// reviewPage is which declarations this call inspects.
type reviewPage struct {
	offset, done int // skipped, and seen including the skipped ones
	deadline     time.Time
	inspected    int
	rest         bool // some are left for the next call
}

// take reports whether to inspect the next declaration. The first one of a
// call is always inspected, so that every call makes progress.
func (p *reviewPage) take() bool {
	if p.rest {
		return false
	}
	if p.done < p.offset {
		p.done++
		return false
	}
	if p.inspected > 0 && time.Now().After(p.deadline) {
		p.rest = true
		return false
	}
	p.done++
	p.inspected++
	return true
}

type reviewFinding struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Column int    `json:"column"`
	Reason string `json:"reason"`
}

type reviewReport struct {
	root                string
	head, cur           map[string][]string // path -> lines; nil when the file is absent
	warnings            []string
	errors, uses, tests []reviewFinding
	unconfigured        []reviewFinding // errors of files no tsconfig includes
	seen                map[reviewFinding]bool
	checked             map[string]bool
	existing            int
	dependencies        []string // changed dependencies, as check_errors lists them
}

func (r *reviewReport) warn(message string) {
	if !slices.Contains(r.warnings, message) {
		r.warnings = append(r.warnings, message)
	}
}

func (r *reviewReport) result(files reviewFiles, limit int) map[string]any {
	findings := slices.Concat(r.errors, r.uses, r.tests, r.unconfigured)
	if findings == nil {
		findings = []reviewFinding{}
	}
	truncated := len(findings) > limit
	if truncated {
		r.warn(fmt.Sprintf("%d more findings; increase limit", len(findings)-limit))
	}
	return map[string]any{"changes": files, "findings": findings[:min(limit, len(findings))], "total": len(findings), "preexisting_errors": r.existing, "dependency_changes": r.dependencies, "meta": core.Meta{Complete: len(r.warnings) == 0, Truncated: truncated, Warnings: r.warnings}}
}

// reviewFile is a changed source file whose language server is configured.
type reviewFile struct {
	rel, full string
	p         language.Profile
	s         *session.Session
	tracked   bool // present at HEAD
}

// ReviewChanges compares the working tree to HEAD in every configured
// language. Changed declarations come from the server's document symbols and
// the diff's line ranges; their uses, implementations and tests come from the
// server, never from the name alone. Declarations the change removed are
// asked about while the server briefly sees the committed content of the
// changed files, as check_errors does. It neither runs tests nor edits the
// checkout. Missing evidence stays explicit.
func (e *Engine) ReviewChanges(ctx context.Context, in map[string]any) (map[string]any, error) {
	limit, err := core.ClampLimit(intVal(in, "limit"), 200, 50)
	if err != nil {
		return nil, err
	}
	files, paths, err := reviewStatus(ctx, e.WS.Root(), func(rel string) bool { return e.reviewable(rel) || dependencyKind(rel) != "" })
	if err != nil {
		return nil, err
	}
	manifests := len(paths)
	paths = slices.DeleteFunc(paths, func(rel string) bool { return !e.reviewable(rel) })
	manifests -= len(paths)
	r := &reviewReport{root: e.WS.Root(), head: map[string][]string{}, cur: map[string][]string{}, seen: map[reviewFinding]bool{}, checked: map[string]bool{}}
	if len(paths)+manifests == 0 {
		return r.result(files, limit), nil
	}
	oldRanges, curRanges, headOK := r.diff(ctx)

	changed := map[string]bool{}
	for _, p := range paths {
		changed[p] = true
	}
	r.diagnostics(ctx, e, changed)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	var reviewFiles []reviewFile
	for _, rel := range paths {
		p, _ := language.FromPath(rel)
		s, err := e.Sessions.ForPath(p.SessionKey, rel)
		if err == nil {
			err = s.Ensure(ctx)
		}
		full, rerr := e.WS.Resolve(rel)
		if _, statErr := os.Lstat(filepath.Join(e.WS.Root(), rel)); os.IsNotExist(statErr) && filepath.IsLocal(rel) {
			// A deleted file does not resolve; HEAD still has it.
			full, rerr = filepath.Join(e.WS.Root(), rel), nil
		}
		if err == nil {
			err = rerr
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			r.warn(rel + ": " + err.Error())
			continue
		}
		reviewFiles = append(reviewFiles, reviewFile{rel: rel, full: full, p: p, s: s, tracked: headOK && r.headLines(ctx, rel) != nil})
	}

	// Declarations as they are now, and the ones the change touched.
	var current []reviewSymbol
	// currentKeys has an entry for every file whose current declarations are
	// known: none for a deleted file, absent when they could not be read, in
	// which case nothing in that file may be called removed.
	currentKeys := map[string]map[string]bool{}
	for _, f := range reviewFiles {
		if isProjectTestFile(f.rel) {
			continue
		}
		src, err := os.ReadFile(f.full)
		if os.IsNotExist(err) {
			currentKeys[f.rel] = map[string]bool{}
			continue
		}
		if err == nil && f.p.SessionKey == "go" && goExcluded(f.full, src) {
			r.warn(f.rel + ": build-constrained file skipped")
			continue
		}
		e.OverlayMu.RLock()
		syms, err := e.reviewSymbols(ctx, f)
		e.OverlayMu.RUnlock()
		if err != nil {
			r.warn(f.rel + ": " + err.Error())
			continue
		}
		currentKeys[f.rel] = map[string]bool{}
		for _, s := range syms {
			currentKeys[f.rel][s.key] = true
		}
		if !f.tracked {
			current = append(current, syms...)
		} else {
			current = append(current, touchedSymbols(syms, curRanges[f.rel])...)
		}
	}

	// Declarations the change removed or renamed.
	page := &reviewPage{offset: max(intVal(in, "offset"), 0)}
	page.deadline = time.Now().Add(reviewBudget)
	e.reviewRemoved(ctx, r, page, reviewFiles, currentKeys, oldRanges)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	e.OverlayMu.RLock()
	defer e.OverlayMu.RUnlock()
	for _, d := range current {
		if !page.take() {
			continue
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		e.reviewUnchecked(ctx, r, d)
		r.relatedNow(ctx, e, d)
	}
	if page.rest {
		r.warn(fmt.Sprintf("changed declarations are left to inspect: call review_changes with offset=%d", page.done))
	}
	return r.result(files, limit), nil
}

// reviewUnchecked warns about the lines gopls did not load that spell d.
func (e *Engine) reviewUnchecked(ctx context.Context, r *reviewReport, d reviewSymbol) {
	p, _ := language.FromPath(d.path)
	if s, err := e.Sessions.ForPath(p.SessionKey, d.path); p.SessionKey == "go" && err == nil {
		name := identifierOfSegment(d.name)
		target := e.goTargetAt(filepath.Join(e.WS.Root(), filepath.FromSlash(d.path)), d.sel.Line, name)
		if warning := e.uncheckedGoUses(ctx, p, s.Root(), name, target); warning != "" {
			r.warn(warning)
		}
	}
}

// reviewable reports whether rel is a source file of a configured language.
func (e *Engine) reviewable(rel string) bool {
	p, err := language.FromPath(rel)
	return err == nil && e.Sessions.Configured(p.SessionKey)
}

// diff reads the line ranges the change touched on each side. ok is false
// when there is no HEAD to compare with.
func (r *reviewReport) diff(ctx context.Context) (old, cur map[string][]lineRange, ok bool) {
	out, err := gitOutput(ctx, r.root, "-c", "core.quotePath=false", "diff", "-U0", "--no-color", "--no-ext-diff", "--relative", "--no-renames", "HEAD", "--")
	if err != nil {
		r.warn("HEAD unavailable; every declaration of the changed files is treated as new")
		return nil, nil, false
	}
	old, cur = parseDiffHunks(out)
	return old, cur, true
}

// diagnostics takes check_errors' answer for the changed files and their
// importers: errors in importers that HEAD also had are only counted.
func (r *reviewReport) diagnostics(ctx context.Context, e *Engine, changed map[string]bool) {
	out, err := e.CheckErrors(ctx, map[string]any{})
	if err != nil {
		r.warn("diagnostics unavailable: " + err.Error())
		return
	}
	for _, w := range out["meta"].(core.Meta).Warnings {
		r.warn(w)
	}
	for _, p := range out["files"].([]string) {
		r.checked[p] = true
	}
	// Importers that import nothing whose type changed cannot have an error
	// from the change; check_errors left them out for that reason.
	for _, p := range out["unaffected_files"].([]string) {
		r.checked[p] = true
	}
	for _, p := range out["build_tagged"].([]string) {
		r.warn(p + ": build tags not checked")
	}
	before, _ := out["errors_before"].(map[string]int)
	r.existing = out["preexisting_errors"].(int)
	r.dependencies, _ = out["dependency_changes"].([]string)
	byDependency := out["dependency_files"].([]string)
	for _, d := range out["diagnostics"].([]core.Diagnostic) {
		if d.Severity != "error" {
			continue
		}
		kind := "new_error"
		if changed[d.Path] && before[d.Path] > 0 {
			kind = "current_error"
		} else if !changed[d.Path] && slices.Contains(byDependency, d.Path) {
			kind = "dependency_error"
		}
		r.errors = append(r.errors, reviewFinding{kind, d.Path, d.Range.Start.Line, d.Range.Start.Column, d.Message})
	}
	outside, _ := out["outside_project"].([]core.Diagnostic)
	for _, d := range outside {
		if d.Severity == "error" {
			r.unconfigured = append(r.unconfigured, reviewFinding{"unconfigured_error", d.Path, d.Range.Start.Line, d.Range.Start.Column, d.Message})
		}
	}
}

// reviewSymbols lists the declarations of the file as the server sees it now.
func (e *Engine) reviewSymbols(ctx context.Context, f reviewFile) ([]reviewSymbol, error) {
	d, err := e.Docs.Sync(ctx, f.s, f.full, f.p.LanguageID)
	if err != nil {
		return nil, err
	}
	return e.symbolsOf(ctx, f, d.URI)
}

func (e *Engine) symbolsOf(ctx context.Context, f reviewFile, uri string) ([]reviewSymbol, error) {
	if !f.s.Capabilities().DocumentSymbol {
		return nil, e.unsupported(f.p, "textDocument/documentSymbol")
	}
	var raw json.RawMessage
	callCtx, cancel := e.callContext(ctx)
	err := f.s.Request(callCtx, "textDocument/documentSymbol", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: uri}}, &raw)
	cancel()
	if err != nil {
		return nil, err
	}
	var tree []protocol.DocumentSymbol
	if err := json.Unmarshal(raw, &tree); err != nil {
		return nil, err
	}
	if len(tree) > 0 && tree[0].Range == (protocol.Range{}) && tree[0].SelectionRange == (protocol.Range{}) {
		return nil, fmt.Errorf("the language server returned flat symbols")
	}
	syms := flattenReviewSymbols(f.rel, tree)
	for i := range syms {
		syms[i].enc = f.s.Capabilities().PositionEncoding
	}
	return syms, nil
}

// reviewRemoved finds the declarations HEAD had that the change removed or
// renamed, and their uses as HEAD resolved them. The servers see the
// committed content of the changed files meanwhile; no other tool reads
// through that, and they get the real content back before it returns.
func (e *Engine) reviewRemoved(ctx context.Context, r *reviewReport, page *reviewPage, files []reviewFile, currentKeys map[string]map[string]bool, oldRanges map[string][]lineRange) {
	var tracked []reviewFile
	for _, f := range files {
		if _, known := currentKeys[f.rel]; known && f.tracked && len(oldRanges[f.rel]) > 0 && !isProjectTestFile(f.rel) {
			tracked = append(tracked, f)
		}
	}
	if len(tracked) == 0 {
		return
	}
	// The committed declarations are read from a copy outside the workspace:
	// showing a server the committed content in place makes it analyse the
	// importers again (8 s for one FastAPI file with Pyright), and that cost
	// lands on the next call too. Only removed declarations need it.
	aside, err := os.MkdirTemp("", "codeveloce-head-*")
	if err != nil {
		r.warn("HEAD declarations unavailable: " + err.Error())
		return
	}
	defer os.RemoveAll(aside)
	var removed []reviewSymbol
	owner := map[string]reviewFile{}
	for i, f := range tracked {
		syms, err := e.headSymbols(ctx, f, filepath.Join(aside, fmt.Sprintf("%d", i), filepath.Base(f.rel)), r.headLines(ctx, f.rel))
		if err != nil {
			r.warn(f.rel + " at HEAD: " + err.Error())
			continue
		}
		for _, s := range touchedSymbols(syms, oldRanges[f.rel]) {
			if !currentKeys[f.rel][s.key] {
				removed = append(removed, s)
				owner[s.key+"\x00"+s.path] = f
			}
		}
	}
	// Every changed file is shown as committed, so all locations carry HEAD
	// line numbers, which add maps to the current file.
	var shown []reviewFile
	for _, f := range files {
		if f.tracked && !tsDeleted(f.full, f.p.SessionKey) {
			shown = append(shown, f)
		}
	}
	for len(removed) > 0 && !page.rest && ctx.Err() == nil {
		var batch []reviewSymbol
		for len(removed) > 0 && len(batch) < reviewRemovedBatch {
			d := removed[0]
			if page.take() {
				e.reviewUnchecked(ctx, r, d)
				batch = append(batch, d)
			} else if page.rest {
				break
			}
			removed = removed[1:]
		}
		if len(batch) == 0 {
			continue
		}
		// A TypeScript server sees only the files it has open. Open the files
		// that spell the removed names first: opening one while the committed
		// content is shown would sync documents and could replace it.
		e.OverlayMu.RLock()
		for _, d := range batch {
			if err := e.warmRemoved(ctx, owner[d.key+"\x00"+d.path], d); err != nil {
				r.warn("HEAD " + d.name + ": " + err.Error())
			}
		}
		e.OverlayMu.RUnlock()
		e.withHead(ctx, r, shown, func() { e.removedUses(ctx, r, batch, owner) })
	}
}

// warmRemoved opens the files that may use a removed declaration. TypeScript
// needs only those its project does not already have.
func (e *Engine) warmRemoved(ctx context.Context, f reviewFile, d reviewSymbol) error {
	if f.p.SessionKey == "typescript-javascript" {
		if doc, err := e.Docs.Sync(ctx, f.s, f.full, f.p.LanguageID); err == nil {
			_, err = e.warmOutsideProject(ctx, f.p, f.s, doc, identifierOfSegment(d.name))
			return err
		}
	}
	return e.warmProjectSymbolCandidates(ctx, f.p, f.s, d.name)
}

// headSymbols lists the declarations of the committed content of f, opened
// under path (outside the workspace) so that no project analysis changes.
func (e *Engine) headSymbols(ctx context.Context, f reviewFile, path string, lines []string) ([]reviewSymbol, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	text := strings.Join(lines, "\n")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		return nil, err
	}
	uri := document.FileURI(path)
	if err := f.s.Notify("textDocument/didOpen", map[string]any{"textDocument": protocol.TextDocumentItem{URI: uri, LanguageID: f.p.LanguageID, Version: 1, Text: text}}); err != nil {
		return nil, err
	}
	defer f.s.Notify("textDocument/didClose", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: uri}})
	syms, err := e.symbolsOf(ctx, f, uri)
	for i := range syms {
		syms[i].path = f.rel
	}
	return syms, err
}

// withHead shows the servers the committed content of files while fn runs,
// and gives them the real content back afterwards. No other tool reads
// through it: they hold the read lock.
func (e *Engine) withHead(ctx context.Context, r *reviewReport, files []reviewFile, fn func()) {
	e.OverlayMu.Lock()
	defer e.OverlayMu.Unlock()
	defer func() {
		for _, f := range files {
			if _, err := os.Stat(f.full); os.IsNotExist(err) {
				_ = e.Docs.Close(f.s, f.full)
			} else {
				_, _ = e.Docs.Sync(context.WithoutCancel(ctx), f.s, f.full, f.p.LanguageID)
			}
		}
	}()
	for _, f := range files {
		if err := e.Docs.Overlay(f.s, f.full, f.p.LanguageID, []byte(strings.Join(r.headLines(ctx, f.rel), "\n"))); err != nil {
			r.warn(f.rel + ": " + err.Error())
			return
		}
	}
	fn()
}

func (e *Engine) removedUses(ctx context.Context, r *reviewReport, removed []reviewSymbol, owner map[string]reviewFile) {
	for _, d := range removed {
		f := owner[d.key+"\x00"+d.path]
		uri := document.FileURI(f.full)
		queries := []string{"textDocument/references"}
		if isInterfaceKind(d.kind) {
			queries = append(queries, "textDocument/implementation")
		}
		for _, method := range queries {
			var extra map[string]any
			if method == "textDocument/references" {
				extra = map[string]any{"context": map[string]bool{"includeDeclaration": false}}
			}
			locs, err := e.locationsAt(ctx, nil, f.s, uri, d.sel, method, extra)
			if err != nil {
				r.warn("HEAD " + d.name + ": " + err.Error())
				continue
			}
			if method == "textDocument/implementation" && f.p.SessionKey == "typescript-javascript" {
				doc := document.Document{URI: uri, Path: f.full}
				outside, err := e.warmOutsideProject(ctx, f.p, f.s, doc, identifierOfSegment(d.name))
				if err != nil {
					r.warn("HEAD " + d.name + ": " + err.Error())
				}
				more, missed := e.otherImplementations(ctx, f.s, doc, d.sel, outside)
				if missed != "" {
					r.warn("HEAD " + d.name + ": " + missed)
				}
				locs = appendNewLocations(locs, more)
			}
			kind := "use"
			if method == "textDocument/implementation" {
				kind = "implementation"
			}
			for _, loc := range locs {
				r.add(ctx, kind, loc, "HEAD "+d.name+fmt.Sprintf(" (%s:%d)", d.path, d.line), true)
			}
		}
	}
}

// relatedNow reports the uses, implementations and tests of a declaration as
// it is now. Uses the change already edited are left out: they are the
// change itself, not something it missed.
func (r *reviewReport) relatedNow(ctx context.Context, e *Engine, d reviewSymbol) {
	text := []byte(strings.Join(r.curLines(d.path), "\n"))
	pos, err := document.FromLSP(text, d.sel, d.enc)
	if err != nil {
		r.warn(d.path + ": " + err.Error())
		return
	}
	queries := []string{"find_references"}
	if isInterfaceKind(d.kind) {
		queries = append(queries, "find_implementations")
	}
	for _, name := range queries {
		capability, kind := "references", "use"
		if name == "find_implementations" {
			capability, kind = "implementation", "implementation"
		}
		// Only the positions are read: no quoted lines, no project-wide text
		// search per declaration.
		args := map[string]any{"path": d.path, "line": pos.Line, "column": pos.Column, AnswerOnly: true}
		out, err := e.Relationship(ctx, name, "textDocument/"+capability, capability, args)
		if err != nil {
			r.warn(d.name + " " + name + ": " + err.Error())
			continue
		}
		if !out["meta"].(core.Meta).Complete {
			r.warn(d.name + " " + name + " incomplete")
		}
		for _, loc := range out["locations"].([]core.Location) {
			if loc.Path == d.path && loc.Range.Start.Line == pos.Line && loc.Range.Start.Column == pos.Column {
				continue
			}
			r.add(ctx, kind, loc, fmt.Sprintf("%s (%s:%d)", d.name, d.path, d.line), false)
		}
	}
}

// add records one related location. fromHead locations carry HEAD line
// numbers and are mapped to the current file; current locations outside
// tests are kept only when HEAD has the same line, i.e. the change did not
// already edit them.
func (r *reviewReport) add(ctx context.Context, kind string, loc core.Location, reason string, fromHead bool) {
	test := isProjectTestFile(loc.Path)
	pos := loc.Range.Start
	if lines := r.curLines(loc.Path); fromHead {
		lines = r.headLines(ctx, loc.Path)
		if inImport(lines, pos.Line) {
			return
		}
		line := r.matchLine(r.headLines(ctx, loc.Path), r.curLines(loc.Path), loc.Path, pos.Line)
		if line == 0 {
			return
		}
		pos.Line = line
	} else if inImport(lines, pos.Line) {
		return
	} else if !test && r.matchLine(r.curLines(loc.Path), r.headLines(ctx, loc.Path), loc.Path, pos.Line) == 0 {
		return
	}
	if !r.checked[loc.Path] && !test {
		r.warn(loc.Path + ": outside diagnostic coverage")
	}
	if test {
		kind = "test"
	}
	finding := reviewFinding{kind, loc.Path, pos.Line, pos.Column, reason}
	if r.seen[finding] {
		return
	}
	r.seen[finding] = true
	if test {
		r.tests = append(r.tests, finding)
	} else {
		r.uses = append(r.uses, finding)
	}
}

func splitLines(b []byte) []string {
	return strings.Split(strings.ReplaceAll(string(b), "\r\n", "\n"), "\n")
}

// headLines is the committed content of path, or nil when HEAD has none.
func (r *reviewReport) headLines(ctx context.Context, path string) []string {
	if lines, ok := r.head[path]; ok {
		return lines
	}
	var lines []string
	if out, err := gitOutput(ctx, r.root, "show", "HEAD:./"+filepath.ToSlash(path)); err == nil {
		lines = splitLines(out)
	}
	r.head[path] = lines
	return lines
}

// curLines is the content of path on disk, or nil when it is absent.
func (r *reviewReport) curLines(path string) []string {
	if lines, ok := r.cur[path]; ok {
		return lines
	}
	var lines []string
	full := filepath.Join(r.root, path)
	if info, err := os.Lstat(full); err == nil && info.Mode().IsRegular() && info.Size() <= 4<<20 {
		if b, err := os.ReadFile(full); err == nil {
			lines = splitLines(b)
		}
	}
	r.cur[path] = lines
	return lines
}

// matchLine finds line of a in b: the same line number when its text is
// unchanged, else the one line of b with that text. 0 when there is none or
// the text is ambiguous.
func (r *reviewReport) matchLine(a, b []string, path string, line int) int {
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

// inImport reports whether line (1-based) is part of an import statement in
// TypeScript, JavaScript or Python. Naming a declaration in an import is a
// reference, but it never needs an edit when only the body or signature
// changes, and a rename shows up as an error there anyway.
func inImport(lines []string, line int) bool {
	isImport := func(text string) bool {
		for _, prefix := range []string{"import ", "import{", "from ", "export {", "export{", "export *"} {
			if strings.HasPrefix(text, prefix) {
				return true
			}
		}
		return false
	}
	if line < 1 || line > len(lines) {
		return false
	}
	if isImport(strings.TrimSpace(lines[line-1])) {
		return true
	}
	// A name on its own line belongs to a multi-line import list when every
	// line above it up to the import keeps the list open.
	for i := line - 2; i >= 0 && i >= line-30; i-- {
		text := strings.TrimSpace(lines[i])
		if !strings.HasSuffix(text, ",") && !strings.HasSuffix(text, "{") && !strings.HasSuffix(text, "(") {
			return false
		}
		if isImport(text) {
			return true
		}
	}
	return false
}

// tsDeleted reports a TypeScript file the change deleted. tsserver does not
// resolve imports to a file shown only as an open document, and after that
// document is closed it kept reporting "Cannot find module" for the path
// once the file was restored. Such files are never shown to it.
func tsDeleted(full, sessionKey string) bool {
	if sessionKey != "typescript-javascript" {
		return false
	}
	_, err := os.Stat(full)
	return os.IsNotExist(err)
}
