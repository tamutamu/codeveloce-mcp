package tools

import (
	"bytes"
	"context"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
)

// edit_uses applies one mechanical edit at every place the language server
// names: each use of a declaration, or each implementer of an interface.
// Agents did this with scripts that matched text: on Hono, adding a method
// to 18 routers failed twice on anchors that did not match and cost four
// extra turns. Here the sites come from the server, unmatched sites are
// reported, the whole edit is validated before the first write, and the
// errors after it are returned in the same answer.

const editUsesMaxPreview = 10

type usesSite struct {
	path       string
	line       int    // 1-based, for reporting
	start, end int    // byte range the edit may touch
	anchor     int    // byte offset the match must reach: the reference token
	name       string // implementer name, for {name}
	insertAt   int    // byte offset of an insert; -1 when none
	indent     string // indentation of inserted lines
	around     [2]string
}

type usesEdit struct {
	start, end int
	text       string
	line       int
}

type usesFile struct {
	path, full string
	text       []byte
	edits      []usesEdit
}

// EditUses implements the edit_uses tool.
func (e *Engine) EditUses(ctx context.Context, in map[string]any) (map[string]any, error) {
	// insert adds a member to every implementer; find/replace edits uses.
	find, replace, insert := stringVal(in, "find"), stringVal(in, "replace"), stringVal(in, "insert")
	if (find == "") == (insert == "") {
		return nil, core.NewError(core.InvalidArgument, "give either find (with replace) to edit every use, or insert to add a member to every implementer")
	}
	at := "uses"
	if insert != "" {
		at = "implementations"
	}
	var re *regexp.Regexp
	if find != "" {
		var err error
		if re, err = regexp.Compile(find); err != nil {
			return nil, core.NewError(core.InvalidArgument, "find is not a valid RE2 regular expression: "+err.Error())
		}
	}
	apply := boolValDefault(in, "apply", false)

	e.OverlayMu.RLock()
	files, unmatched, overlaps, sites, err := e.planEditUses(ctx, in, at, re, replace, insert)
	if err != nil {
		e.OverlayMu.RUnlock()
		return nil, err
	}
	out := map[string]any{"sites": sites, "unmatched": unmatched, "overlaps": overlaps}
	plan, previews, count, err := e.usesPlan(files)
	if err != nil {
		e.OverlayMu.RUnlock()
		return nil, err
	}
	out["edit_count"], out["file_count"], out["preview"] = count, len(plan), previews
	if !apply || count == 0 {
		e.OverlayMu.RUnlock()
		out["applied"] = false
		out["meta"] = core.Meta{Complete: true}
		return out, nil
	}
	warnings, err := e.applyWorkspaceEditPlan(ctx, plan)
	e.OverlayMu.RUnlock()
	if err != nil {
		return nil, err
	}
	out["applied"] = true
	// The check an agent runs next, answered now: errors in the edited files
	// and their importers, those HEAD already had only counted.
	check, err := e.CheckErrors(ctx, map[string]any{})
	if err != nil {
		paths := make([]any, 0, len(plan))
		for _, f := range plan {
			paths = append(paths, f.path)
		}
		check, err = e.CheckErrors(ctx, map[string]any{"paths": paths})
	}
	if err != nil {
		warnings = append(warnings, "errors after the edit unknown: "+err.Error())
	} else {
		errs := []core.Diagnostic{}
		for _, d := range check["diagnostics"].([]core.Diagnostic) {
			if d.Severity == "error" {
				errs = append(errs, d)
			}
		}
		out["errors"] = errs
		out["preexisting_errors"] = check["preexisting_errors"]
		warnings = append(warnings, check["meta"].(core.Meta).Warnings...)
	}
	out["meta"] = core.Meta{Complete: len(warnings) == 0, Warnings: warnings}
	return out, nil
}

// planEditUses finds the sites and computes the edits for each file.
func (e *Engine) planEditUses(ctx context.Context, in map[string]any, at string, re *regexp.Regexp, replace, insert string) (map[string]*usesFile, []map[string]any, int, int, error) {
	name, method, capability := "find_references", "textDocument/references", "references"
	if at == "implementations" {
		name, method, capability = "find_implementations", "textDocument/implementation", "implementation"
	}
	args := map[string]any{"path": in["path"], "symbol_path": in["symbol_path"], "relation_view": "locations"}
	for _, k := range []string{"line", "column", "name", "language"} {
		if v, ok := in[k]; ok {
			args[k] = v
		}
	}
	rel, err := e.Relationship(ctx, name, method, capability, args)
	if err != nil {
		return nil, nil, 0, 0, err
	}
	if !rel["meta"].(core.Meta).Complete {
		return nil, nil, 0, 0, core.NewError(core.IncompleteSearch, name+" is incomplete; an edit at only some sites would be wrong")
	}
	locs := rel["locations"].([]core.Location)
	if len(locs) == 0 {
		return nil, nil, 0, 0, core.NewError(core.SymbolNotFound, "the language server found no "+at+" to edit")
	}
	files := map[string]*usesFile{}
	var unmatched []map[string]any
	overlaps := 0
	for _, loc := range locs {
		f := files[loc.Path]
		if f == nil {
			full, err := e.WS.Resolve(loc.Path)
			if err != nil {
				return nil, nil, 0, 0, err
			}
			text, err := os.ReadFile(full)
			if err != nil {
				return nil, nil, 0, 0, err
			}
			f = &usesFile{path: loc.Path, full: full, text: text}
			files[loc.Path] = f
		}
		var site usesSite
		var ok bool
		if at == "uses" {
			site, ok = useSite(f.text, loc)
		} else {
			site, ok = e.implementerSite(ctx, f, loc)
		}
		if !ok {
			unmatched = append(unmatched, map[string]any{"path": loc.Path, "line": loc.Range.Start.Line, "reason": "site not found in the file"})
			continue
		}
		edits := siteEdits(f.text, site, re, replace, insert)
		if len(edits) == 0 {
			unmatched = append(unmatched, map[string]any{"path": loc.Path, "line": site.line, "text": strings.TrimSpace(lineAt(f.text, site.line))})
			continue
		}
		for _, ed := range edits {
			if slices.ContainsFunc(f.edits, func(o usesEdit) bool {
				return ed.start < o.end && o.start < ed.end || ed.start == o.start && ed.end == o.end
			}) {
				overlaps++
				continue
			}
			f.edits = append(f.edits, ed)
		}
	}
	return files, unmatched, overlaps, len(locs), nil
}

// useSite is the line of a reference up to the end of its call: the
// argument list of `price(a,\n b)` may span lines.
func useSite(text []byte, loc core.Location) (usesSite, bool) {
	anchor, err := byteOffsetAtCorePosition(text, loc.Range.Start)
	if err != nil {
		return usesSite{}, false
	}
	start := bytes.LastIndexByte(text[:anchor], '\n') + 1
	tokenEnd := anchor
	for tokenEnd < len(text) {
		r, size := utf8.DecodeRune(text[tokenEnd:])
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '$') {
			break
		}
		tokenEnd += size
	}
	end := callEnd(text, tokenEnd)
	if end < 0 {
		end = len(text)
		if i := bytes.IndexByte(text[tokenEnd:], '\n'); i >= 0 {
			end = tokenEnd + i
		}
		if end > tokenEnd && text[end-1] == '\r' {
			end--
		}
	}
	return usesSite{path: loc.Path, line: loc.Range.Start.Line, start: start, end: end, anchor: anchor, insertAt: -1}, true
}

// callEnd returns the offset after the `)` closing the call that starts at
// i (type arguments `<T>` allowed before it), or -1 when no call starts there.
func callEnd(text []byte, i int) int {
	for i < len(text) && (text[i] == ' ' || text[i] == '\t') {
		i++
	}
	if i < len(text) && text[i] == '<' {
		depth := 0
		for ; i < len(text); i++ {
			if text[i] == '<' {
				depth++
			} else if text[i] == '>' {
				if depth--; depth == 0 {
					i++
					break
				}
			} else if text[i] == '\n' || text[i] == ';' {
				return -1
			}
		}
	}
	if i >= len(text) || text[i] != '(' {
		return -1
	}
	depth := 0
	var quote byte
	for ; i < len(text); i++ {
		c := text[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(' || c == '[' || c == '{':
			depth++
		case c == ')' || c == ']' || c == '}':
			if depth--; depth == 0 {
				return i + 1
			}
		}
	}
	return -1
}

// implementerSite is the declaration of the implementing type that loc names.
func (e *Engine) implementerSite(ctx context.Context, f *usesFile, loc core.Location) (usesSite, bool) {
	p, s, d, err := e.document(ctx, f.path, "")
	if err != nil {
		return usesSite{}, false
	}
	syms, err := e.symbolsOf(ctx, reviewFile{rel: f.path, full: f.full, p: p, s: s}, d.URI)
	if err != nil {
		return usesSite{}, false
	}
	var best *reviewSymbol
	for i, sym := range syms {
		if sym.sel.Line+1 == loc.Range.Start.Line && (best == nil || sym.endLine-sym.line > best.endLine-best.line) {
			best = &syms[i]
		}
	}
	if best == nil {
		return usesSite{}, false
	}
	lines := strings.SplitAfter(string(f.text), "\n")
	if best.endLine > len(lines) {
		return usesSite{}, false
	}
	offset := func(line int) int { // byte offset of the start of a 1-based line
		n := 0
		for _, l := range lines[:line-1] {
			n += len(l)
		}
		return n
	}
	site := usesSite{path: f.path, line: best.line, start: offset(best.line), end: offset(best.endLine) + len(lines[best.endLine-1]), name: best.name, insertAt: -1}
	site.anchor = site.start
	classIndent := leadingSpace(lines[best.line-1])
	memberIndent := ""
	bodyEnd := best.endLine - 1 // the closing brace line is not a member
	if p.SessionKey == "python" {
		bodyEnd = best.endLine
		if best.endLine == best.line {
			return usesSite{}, false // `class E(Base): pass`
		}
	}
	for _, l := range lines[best.line:max(best.line, bodyEnd)] {
		if strings.TrimSpace(l) != "" {
			memberIndent = leadingSpace(l)
			break
		}
	}
	nl := func(at int) string { // a newline unless at already starts a line
		if at > 0 && f.text[at-1] != '\n' {
			return "\n"
		}
		return ""
	}
	switch p.SessionKey {
	case "go":
		site.insertAt = site.end
		if !strings.HasPrefix(strings.TrimSpace(lines[best.line-1]), "type ") {
			// A spec inside `type ( ... )`: insert after the group.
			at := -1
			for i := best.endLine; i < len(lines); i++ {
				if strings.TrimSpace(lines[i]) == ")" {
					at = offset(i+1) + len(lines[i])
					break
				}
			}
			if at < 0 {
				return usesSite{}, false
			}
			site.insertAt = at
		}
		site.around = [2]string{nl(site.insertAt) + "\n", "\n"}
	case "python":
		if memberIndent == "" {
			memberIndent = classIndent + "    "
		}
		site.insertAt, site.indent = site.end, memberIndent
		site.around = [2]string{nl(site.end), "\n"}
	default:
		last := lines[best.endLine-1]
		brace := strings.LastIndexByte(last, '}')
		if brace < 0 {
			return site, true
		}
		if memberIndent == "" {
			memberIndent = classIndent + "  "
		}
		site.indent = memberIndent
		if best.endLine == best.line {
			// `class X implements Y {}`: open the body.
			site.insertAt = offset(best.endLine) + brace
			site.around = [2]string{"\n", "\n" + classIndent}
		} else {
			site.insertAt = offset(best.endLine)
			site.around = [2]string{"", "\n"}
		}
	}
	return site, true
}

func leadingSpace(s string) string {
	return s[:len(s)-len(strings.TrimLeft(s, " \t"))]
}

// siteEdits computes the edits of one site: each match of re that reaches
// the anchor, replaced; and the insert, re-indented.
func siteEdits(text []byte, site usesSite, re *regexp.Regexp, replace, insert string) []usesEdit {
	var edits []usesEdit
	if re != nil {
		scope := text[site.start:site.end]
		for _, m := range re.FindAllSubmatchIndex(scope, -1) {
			if site.start+m[1] <= site.anchor && m[1] > m[0] {
				continue
			}
			out := re.Expand(nil, []byte(strings.ReplaceAll(replace, "{name}", site.name)), scope, m)
			edits = append(edits, usesEdit{start: site.start + m[0], end: site.start + m[1], text: string(out), line: site.line})
		}
	}
	if insert != "" && site.insertAt >= 0 {
		body := site.around[0] + reindent(strings.ReplaceAll(insert, "{name}", site.name), site.indent) + site.around[1]
		if bytes.Contains(text, []byte("\r\n")) {
			body = strings.ReplaceAll(body, "\n", "\r\n")
		}
		edits = append(edits, usesEdit{start: site.insertAt, end: site.insertAt, text: body, line: site.line})
	}
	return edits
}

// reindent strips the common indentation of s and prefixes every non-empty
// line with indent.
func reindent(s, indent string) string {
	lines := strings.Split(strings.Trim(s, "\n"), "\n")
	common := -1
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			continue
		}
		if n := len(leadingSpace(l)); common < 0 || n < common {
			common = n
		}
	}
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			lines[i] = ""
			continue
		}
		lines[i] = indent + l[max(common, 0):]
	}
	return strings.Join(lines, "\n")
}

func lineAt(text []byte, line int) string {
	lines := strings.Split(string(text), "\n")
	if line < 1 || line > len(lines) {
		return ""
	}
	return lines[line-1]
}

// usesPlan turns the edits into the validated plan rename uses, and a short
// before/after preview of the first lines changed.
func (e *Engine) usesPlan(files map[string]*usesFile) ([]plannedEditFile, []map[string]any, int, error) {
	var plan []plannedEditFile
	var previews []map[string]any
	count := 0
	for _, path := range slices.Sorted(func(yield func(string) bool) {
		for p := range files {
			if !yield(p) {
				return
			}
		}
	}) {
		f := files[path]
		if len(f.edits) == 0 {
			continue
		}
		if _, err := language.FromPath(path); err != nil {
			return nil, nil, 0, core.NewError(core.InvalidPath, "not a source file: "+path)
		}
		info, err := os.Lstat(f.full)
		if err != nil || !info.Mode().IsRegular() {
			return nil, nil, 0, core.NewError(core.InvalidPath, "edit target is not a regular file: "+path)
		}
		slices.SortFunc(f.edits, func(a, b usesEdit) int { return a.start - b.start })
		var updated bytes.Buffer
		last := 0
		var edits []editPreview
		for _, ed := range f.edits {
			updated.Write(f.text[last:ed.start])
			updated.WriteString(ed.text)
			last = ed.end
			edits = append(edits, editPreview{Range: core.Range{Start: offsetPosition(f.text, ed.start), End: offsetPosition(f.text, ed.end)}, NewText: ed.text})
		}
		updated.Write(f.text[last:])
		count += len(f.edits)
		plan = append(plan, plannedEditFile{path: path, full: f.full, mode: info.Mode(), original: f.text, updated: updated.Bytes(), edits: edits})
		after := strings.Split(updated.String(), "\n")
		shift := 0
		for _, ed := range f.edits {
			if len(previews) >= editUsesMaxPreview {
				break
			}
			line := offsetPosition(f.text, ed.start).Line
			newLine := line + shift
			added := strings.Count(ed.text, "\n") - strings.Count(string(f.text[ed.start:ed.end]), "\n")
			shift += added
			previews = append(previews, map[string]any{"path": path, "line": line, "before": strings.TrimSpace(lineAt(f.text, line)), "after": strings.TrimSpace(strings.Join(after[newLine-1:min(len(after), newLine+max(added, 0))], " ⏎ "))})
		}
	}
	return plan, previews, count, nil
}

// offsetPosition converts a byte offset to a 1-based line and code-point column.
func offsetPosition(text []byte, off int) core.Position {
	line := 1 + bytes.Count(text[:off], []byte("\n"))
	start := bytes.LastIndexByte(text[:off], '\n') + 1
	return core.Position{Line: line, Column: 1 + utf8.RuneCount(text[start:off])}
}
