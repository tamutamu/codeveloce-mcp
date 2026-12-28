package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
	"github.com/tamutamu/codeveloce-mcp/internal/normalize"
	"github.com/tamutamu/codeveloce-mcp/internal/symbol"
)

func (e *Engine) callHierarchy(ctx context.Context, name string, p language.Profile, s *session.Session, raw json.RawMessage, more []protocol.CallHierarchyIncomingCall, in map[string]any) (map[string]any, error) {
	var items []protocol.CallHierarchyItem
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, core.NewError(core.SymbolNotFound, "no function or method at this position")
	}
	var response json.RawMessage
	c, cancel := e.callContext(ctx)
	err := s.Request(c, "callHierarchy/incomingCalls", map[string]any{"item": items[0]}, &response)
	cancel()
	if err != nil {
		return nil, err
	}
	limit, err := e.limit(in)
	if err != nil {
		return nil, err
	}
	var out []any
	var xs []protocol.CallHierarchyIncomingCall
	if err = json.Unmarshal(response, &xs); err != nil {
		return nil, err
	}
	trees := map[string][]protocol.DocumentSymbol{}
	for _, x := range mergeIncomingCalls(append(xs, more...)) {
		item := e.callItem(p, s, x.From, x.FromRanges)
		e.nameEnclosingCaller(ctx, p, s, x, item, trees)
		out = append(out, item)
	}
	tr := len(out) > limit
	if tr {
		out = out[:limit]
	}
	if stringVal(in, "relation_view") == "lines" {
		e.populateHierarchyPreviews(out)
	}
	return map[string]any{"calls": out, "meta": core.Meta{Complete: !tr, Truncated: tr}}, nil
}
func (e *Engine) callItem(p language.Profile, s *session.Session, x protocol.CallHierarchyItem, from []protocol.Range) map[string]any {
	return e.callItemIn(nil, p, s, x, from)
}
func (e *Engine) callItemIn(c *fileCache, p language.Profile, s *session.Session, x protocol.CallHierarchyItem, from []protocol.Range) map[string]any {
	path, err := normalize.URIPath(e.WS, x.URI)
	if err != nil {
		return map[string]any{"name": x.Name}
	}
	r, err := e.rangeIn(c, path, x.Range, s.Capabilities().PositionEncoding)
	if err != nil {
		return map[string]any{"name": x.Name}
	}
	sr, err := e.rangeIn(c, path, x.SelectionRange, s.Capabilities().PositionEncoding)
	if err != nil {
		sr = r
	}
	id := e.Symbols.Register(symbol.Record{SessionKey: p.SessionKey, Name: x.Name, Kind: normalize.Kind(x.Kind), Path: path, URI: x.URI, Range: r, SelectionRange: sr, FileHash: e.hashIn(c, path), Data: x.Data})
	callSites := make([]core.Range, 0, len(from))
	for _, site := range from {
		converted, err := e.rangeIn(c, path, site, s.Capabilities().PositionEncoding)
		if err != nil {
			continue
		}
		// Pyright reports every call site twice; the readable result then
		// said "+1 more call in this caller" for a single call.
		if !slices.Contains(callSites, converted) {
			callSites = append(callSites, converted)
		}
	}
	name, kind := x.Name, normalize.Kind(x.Kind)
	if p.SessionKey == "typescript-javascript" {
		if text, err := c.read(e.WS, path); err == nil {
			if qualified, method := tsQualifiedName(text, sr.Start.Line, x.Name); qualified != "" {
				name = qualified
				if method {
					kind = "method"
				}
			}
		}
	}
	if p.SessionKey == "python" {
		if text, err := c.read(e.WS, path); err == nil {
			if qualified := pyQualifiedName(text, sr.Start.Line, x.Name); qualified != "" {
				name, kind = qualified, "method"
			}
		}
	}
	if p.SessionKey == "go" {
		if text, err := c.read(e.WS, path); err == nil {
			if qualified, method := goQualifiedName(text, sr.Start.Line, x.Name); qualified != "" {
				name = qualified
				if method {
					kind = "method"
				}
			}
		}
	}
	return map[string]any{"symbol_id": id, "name": name, "kind": kind, "path": path, "range": r, "selection_range": sr, "from_ranges": callSites}
}

// nameGoDeclarations labels each location that is a type or func declaration
// with its package-qualified name, and marks interface types, so the agent does
// not guess the package from the directory.
func (e *Engine) nameGoDeclarations(locs []core.Location) {
	c := newFileCache()
	for i := range locs {
		text, err := c.read(e.WS, locs[i].Path)
		if err != nil {
			continue
		}
		if name, kind := goDeclaration(text, locs[i].Range.Start.Line); name != "" {
			locs[i].SymbolName, locs[i].Kind = name, kind
		}
	}
}

// sortImplementations lists concrete types before interfaces, each by
// qualified name. In file order the agent filtered and re-sorted 33 entries
// itself and mislabeled a package while copying.
func sortImplementations(locs []core.Location) {
	rank := func(l core.Location) int {
		switch {
		case l.SymbolName == "":
			return 2
		case l.Kind == "interface":
			return 1
		}
		return 0
	}
	sort.SliceStable(locs, func(i, j int) bool {
		if ri, rj := rank(locs[i]), rank(locs[j]); ri != rj {
			return ri < rj
		}
		return locs[i].SymbolName < locs[j].SymbolName
	})
}

// goDeclaration names the type or func declared on a one-based line.
func goDeclaration(text []byte, line int) (string, string) {
	lines := bytes.Split(text, []byte("\n"))
	if line < 1 || line > len(lines) {
		return "", ""
	}
	decl := strings.TrimSpace(string(lines[line-1]))
	switch {
	case strings.HasPrefix(decl, "type "):
		rest := strings.TrimSpace(strings.TrimPrefix(decl, "type "))
		end := strings.IndexFunc(rest, func(r rune) bool {
			return !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= 0x80)
		})
		if end <= 0 {
			return "", ""
		}
		name, after := rest[:end], strings.TrimSpace(rest[end:])
		if strings.HasPrefix(after, "[") {
			if close := strings.Index(after, "]"); close >= 0 {
				after = strings.TrimSpace(after[close+1:])
			}
		}
		pkg := goPackageName(text)
		if pkg == "" {
			return "", ""
		}
		qualified := pkg + "." + name
		if strings.HasPrefix(after, "interface") {
			return qualified, "interface"
		}
		return qualified, "type"
	case strings.HasPrefix(decl, "func "):
		rest := strings.TrimSpace(strings.TrimPrefix(decl, "func "))
		if strings.HasPrefix(rest, "(") {
			close := strings.Index(rest, ")")
			if close < 0 {
				return "", ""
			}
			rest = strings.TrimSpace(rest[close+1:])
		}
		end := strings.IndexAny(rest, "([ ")
		if end <= 0 {
			return "", ""
		}
		qualified, method := goQualifiedName(text, line, rest[:end])
		if qualified == "" {
			return "", ""
		}
		if method {
			return qualified, "method"
		}
		return qualified, "function"
	}
	return "", ""
}

func goPackageName(text []byte) string {
	for _, raw := range bytes.Split(text, []byte("\n")) {
		trimmed := strings.TrimSpace(string(raw))
		if strings.HasPrefix(trimmed, "package ") {
			return strings.TrimSpace(strings.TrimPrefix(trimmed, "package "))
		}
	}
	return ""
}

// goQualifiedName names a Go function as pkg.Func or a method as pkg.Type.Method.
// gopls reports only the bare name and the kind "function" for both, and the
// directory does not give the package: hugolib/paths is package paths. line is
// the one-based line of the name.
// tsQualifiedName names a TypeScript method as Class.method. tsserver reports
// only the bare function name, so an agent opens the file to find the class
// and, for a nested function, to decide which name to report.
var tsClassDecl = regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+([A-Za-z_$][A-Za-z0-9_$]*)`)

func tsQualifiedName(text []byte, line int, name string) (string, bool) {
	lines := bytes.Split(text, []byte("\n"))
	if name == "" || line < 1 || line > len(lines) {
		return "", false
	}
	for i := line - 2; i >= 0; i-- {
		match := tsClassDecl.FindSubmatch(lines[i])
		if match == nil {
			continue
		}
		class := string(match[1])
		if strings.HasPrefix(name, class+".") {
			return name, true
		}
		return class + "." + name, true
	}
	return "", false
}

// pyQualifiedName returns Class.method for a def directly inside a class
// body (line is one-based). Pyright names a method by its bare name, and four
// security classes of FastAPI each have a __call__: the list read as the same
// caller four times.
func pyQualifiedName(text []byte, line int, name string) string {
	lines := bytes.Split(text, []byte("\n"))
	if line < 1 || line > len(lines) {
		return ""
	}
	indent := func(row []byte) int { return len(row) - len(bytes.TrimLeft(row, " \t")) }
	own := indent(lines[line-1])
	if own == 0 {
		return ""
	}
	for i := line - 2; i >= 0; i-- {
		row := lines[i]
		trimmed := bytes.TrimSpace(row)
		if len(trimmed) == 0 || trimmed[0] == '#' || trimmed[0] == '@' || trimmed[0] == ')' || indent(row) >= own {
			continue
		}
		if m := pyClassLine.FindSubmatch(trimmed); m != nil {
			return string(m[1]) + "." + name
		}
		return ""
	}
	return ""
}

var pyClassLine = regexp.MustCompile(`^class\s+(\w+)`)

func goQualifiedName(text []byte, line int, name string) (string, bool) {
	lines := bytes.Split(text, []byte("\n"))
	if line < 1 || line > len(lines) {
		return "", false
	}
	pkg, decl := goPackageName(text), strings.TrimSpace(string(lines[line-1]))
	if pkg == "" || !strings.HasPrefix(decl, "func ") {
		return "", false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(decl, "func "))
	if !strings.HasPrefix(rest, "(") {
		return pkg + "." + name, false
	}
	end := strings.Index(rest, ")")
	if end < 0 {
		return "", false
	}
	receiver := rest[1:end]
	if open := strings.Index(receiver, "["); open >= 0 {
		receiver = receiver[:open]
	}
	fields := strings.Fields(receiver)
	if len(fields) == 0 {
		return "", false
	}
	return pkg + "." + strings.TrimPrefix(fields[len(fields)-1], "*") + "." + name, true
}

// enclosingCallable returns the outermost function or method (qualified by
// its class) that contains pos, when that is not the reported caller itself.
// Call hierarchy names the innermost function, often an anonymous or local
// helper, while an agent listing callers needs the method it belongs to.
func enclosingCallable(tree []protocol.DocumentSymbol, pos protocol.Position, caller string) (string, bool) {
	container := ""
	for level := tree; ; {
		var next *protocol.DocumentSymbol
		for i := range level {
			if rangeContains(level[i].Range, pos) {
				next = &level[i]
				break
			}
		}
		if next == nil {
			return "", false
		}
		switch next.Kind {
		case 5, 11, 2, 3: // class, interface, module, namespace
			container = next.Name
			level = next.Children
			continue
		case 6, 9, 12: // method, constructor, function
			if next.Name == caller {
				return "", false
			}
			if container != "" {
				return container + "." + next.Name, true
			}
			return next.Name, true
		default:
			return "", false
		}
	}
}

func rangeContains(r protocol.Range, p protocol.Position) bool {
	if p.Line < r.Start.Line || p.Line > r.End.Line {
		return false
	}
	if p.Line == r.Start.Line && p.Character < r.Start.Character {
		return false
	}
	if p.Line == r.End.Line && p.Character > r.End.Character {
		return false
	}
	return true
}

// nameEnclosingCaller replaces a nested TypeScript/Python caller with the
// method that contains it and keeps the nested name in "via". Only indented
// functions are checked: top-level functions and methods are already named
// correctly, so most results cost no extra request.
func (e *Engine) nameEnclosingCaller(ctx context.Context, p language.Profile, s *session.Session, x protocol.CallHierarchyIncomingCall, item map[string]any, trees map[string][]protocol.DocumentSymbol) {
	if (p.SessionKey != "typescript-javascript" && p.SessionKey != "python") || len(x.FromRanges) == 0 {
		return
	}
	if kind := normalize.Kind(x.From.Kind); kind == "method" || kind == "constructor" || kind == "class" {
		return
	}
	path, ok := item["path"].(string)
	if !ok {
		return
	}
	text, err := readWorkspaceFile(e.WS, path)
	if err != nil {
		return
	}
	lines := bytes.Split(text, []byte("\n"))
	line := x.From.SelectionRange.Start.Line
	if line >= len(lines) || len(lines[line]) == 0 || (lines[line][0] != ' ' && lines[line][0] != '\t') {
		return
	}
	tree, cached := trees[path]
	if !cached {
		trees[path] = nil
		full, err := e.WS.Resolve(path)
		if err != nil {
			return
		}
		fileProfile, err := language.FromPath(path)
		if err != nil {
			return
		}
		d, err := e.Docs.Sync(ctx, s, full, fileProfile.LanguageID)
		if err != nil {
			return
		}
		raw, err := e.requestDocumentSymbolTree(ctx, p, s, d)
		if err != nil || json.Unmarshal(raw, &tree) != nil {
			return
		}
		trees[path] = tree
	}
	if name, ok := enclosingCallable(tree, x.FromRanges[0].Start, x.From.Name); ok {
		item["via"] = x.From.Name
		item["name"] = name
		item["kind"] = "method"
		if !strings.Contains(name, ".") {
			item["kind"] = "function"
		}
	}
}
