package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

const (
	followMaxHops      = 8
	followWrapperLines = 3
	followBodyLines    = 150
	// Same-file functions the implementation calls come with their bodies
	// when short: the Hono "+" bug sat in _decodeURI, called from
	// _getQueryParam, and the agent reread the file to find it.
	followHelperLines = 40
	followHelpersMax  = 4
)

// FollowDefinition follows a call down to the code that does the work. It
// resolves the definition of name, and while that declaration only forwards
// (a getter or method returning another call, a const assigned another
// function, a one-line wrapper) it resolves the forwarded call too. Each hop
// is one line; the last declaration comes with its body.
//
// In the Hono A/B the symptom task (c.req.query decodes "+" wrongly) went
// c.req.query -> HonoRequest.query -> getQueryParam -> _getQueryParam by
// hand: two broad searches and 49k characters of reading. This answers the
// same path in one call from the language server's own definitions.
func (e *Engine) FollowDefinition(ctx context.Context, in map[string]any) (map[string]any, error) {
	path, name, line := stringVal(in, "path"), stringVal(in, "name"), intVal(in, "line")
	if path == "" || name == "" {
		return nil, core.NewError(core.InvalidArgument, "path and name are required")
	}
	query := map[string]any{"path": path, "name": name}
	if line > 0 {
		query["line"] = line
	}
	var hops []map[string]any
	seen := map[string]bool{}
	stop := ""
	var last *followDecl
	reached := false
	for len(hops) < followMaxHops {
		result, err := e.Relationship(ctx, "get_definition", "textDocument/definition", "definition", query)
		if err != nil {
			if len(hops) == 0 {
				return nil, err
			}
			stop = "the next definition could not be resolved: " + firstLine(err.Error())
			break
		}
		locs, _ := result["locations"].([]core.Location)
		if len(locs) == 0 {
			if len(hops) == 0 {
				return nil, core.NewError(core.SymbolNotFound, "no definition for "+name+" in "+path)
			}
			stop = "the language server has no definition for the next call"
			break
		}
		decl, err := e.followDeclaration(ctx, locs)
		if err != nil {
			if len(hops) == 0 {
				return nil, core.NewError(core.SymbolNotFound, name+": "+err.Error())
			}
			stop = err.Error()
			break
		}
		key := fmt.Sprintf("%s:%d", decl.path, decl.line)
		if seen[key] {
			stop = "the chain loops back to " + key
			break
		}
		seen[key] = true
		last = decl
		hop := map[string]any{"path": decl.path, "line": decl.line, "name": decl.name, "declaration": decl.first}
		next := decl.forward()
		if next == nil {
			hop["role"] = "implementation"
			hops = append(hops, hop)
			reached = true
			break
		}
		hop["role"] = "forwards to " + next.name
		hops = append(hops, hop)
		query = map[string]any{"path": decl.path, "line": next.line, "column": next.column}
	}
	if !reached && stop == "" {
		stop = fmt.Sprintf("stopped after %d hops", followMaxHops)
	}
	out := map[string]any{"hops": hops, "meta": core.Meta{Complete: stop == ""}}
	if stop != "" {
		out["stopped"] = stop
	}
	if last != nil {
		body, truncated := last.bodyLines(followBodyLines)
		out["body"] = body
		out["body_start"] = last.startLine
		if truncated {
			out["body_truncated"] = true
		}
		if helpers := e.calledHelpers(ctx, last, body); len(helpers) > 0 {
			out["helpers"] = helpers
		}
	}
	return out, nil
}

// calledHelpers returns the short same-file functions the body calls, in the
// order of their first call, each with its whole text.
func (e *Engine) calledHelpers(ctx context.Context, impl *followDecl, body string) []map[string]any {
	p, s, d, err := e.document(ctx, impl.path, "")
	if err != nil {
		return nil
	}
	raw, err := e.requestDocumentSymbolTree(ctx, p, s, d)
	if err != nil {
		return nil
	}
	var tree []protocol.DocumentSymbol
	if json.Unmarshal(raw, &tree) != nil {
		return nil
	}
	encoding := s.Capabilities().PositionEncoding
	type found struct {
		at   int
		decl *followDecl
	}
	type candidate struct {
		node   protocol.DocumentSymbol
		member bool
	}
	var candidates []candidate
	for _, n := range tree {
		candidates = append(candidates, candidate{node: n})
	}
	// A method's siblings, called as this.name( or this.#name(.
	for _, n := range tree {
		for _, child := range n.Children {
			if r, err := rangeFromText(d.Text, child.SelectionRange, encoding); err == nil && r.Start.Line == impl.line && child.Name == impl.name {
				for _, sibling := range n.Children {
					candidates = append(candidates, candidate{node: sibling, member: true})
				}
				break
			}
		}
	}
	var calls []found
	seen := map[string]bool{impl.name: true}
	for _, c := range candidates {
		n := c.node
		if seen[n.Name] {
			continue
		}
		pattern := `(?:^|[^\w$.#])` + regexp.QuoteMeta(n.Name) + `\s*\(`
		if c.member {
			pattern = `\bthis\.` + regexp.QuoteMeta(n.Name) + `\s*\(`
		}
		call := regexp.MustCompile(pattern).FindStringIndex(body)
		if call == nil {
			continue
		}
		r, err := rangeFromText(d.Text, n.SelectionRange, encoding)
		if err != nil {
			continue
		}
		decl, err := e.declarationAt(ctx, core.Location{Path: impl.path, Range: r})
		if err != nil || !decl.hasBody() || strings.Count(strings.TrimRight(decl.text, "\n"), "\n")+1 > followHelperLines {
			continue
		}
		seen[n.Name] = true
		calls = append(calls, found{at: call[0], decl: decl})
	}
	sort.SliceStable(calls, func(i, j int) bool { return calls[i].at < calls[j].at })
	if len(calls) > followHelpersMax {
		calls = calls[:followHelpersMax]
	}
	out := make([]map[string]any, 0, len(calls))
	for _, c := range calls {
		text, _ := c.decl.bodyLines(followHelperLines)
		out = append(out, map[string]any{"name": c.decl.name, "line": c.decl.line, "body_start": c.decl.startLine, "body": text})
	}
	return out
}

// followDecl is one resolved declaration: its whole text and where it starts.
type followDecl struct {
	path      string
	name      string
	line      int // line of the name
	startLine int // first line of the declaration
	first     string
	text      string
}

type followCall struct {
	name         string
	line, column int // one-based; column in runes
}

func (e *Engine) followDeclaration(ctx context.Context, locs []core.Location) (*followDecl, error) {
	var fallback *followDecl
	for _, loc := range locs {
		d, err := e.declarationAt(ctx, loc)
		if err != nil {
			continue
		}
		// Overloads resolve to every signature; the one with a body is the
		// implementation.
		if d.hasBody() {
			return d, nil
		}
		if fallback == nil {
			fallback = d
		}
	}
	if fallback != nil {
		// tsserver can answer only the overload signatures; the implementation
		// is the same-named sibling with a body.
		if impl := e.overloadImplementation(ctx, fallback); impl != nil {
			return impl, nil
		}
	}
	if fallback == nil {
		return nil, fmt.Errorf("the definition is outside the workspace or has no declaration symbol")
	}
	return fallback, nil
}

func (e *Engine) overloadImplementation(ctx context.Context, sig *followDecl) *followDecl {
	p, s, d, err := e.document(ctx, sig.path, "")
	if err != nil {
		return nil
	}
	raw, err := e.requestDocumentSymbolTree(ctx, p, s, d)
	if err != nil {
		return nil
	}
	var tree []protocol.DocumentSymbol
	if json.Unmarshal(raw, &tree) != nil {
		return nil
	}
	encoding := s.Capabilities().PositionEncoding
	var siblings []protocol.DocumentSymbol
	var walk func(nodes []protocol.DocumentSymbol) bool
	walk = func(nodes []protocol.DocumentSymbol) bool {
		for _, n := range nodes {
			r, err := rangeFromText(d.Text, n.SelectionRange, encoding)
			if err == nil && r.Start.Line == sig.line && n.Name == sig.name {
				siblings = nodes
				return true
			}
			if walk(n.Children) {
				return true
			}
		}
		return false
	}
	walk(tree)
	for _, n := range siblings {
		if n.Name != sig.name {
			continue
		}
		r, err := rangeFromText(d.Text, n.SelectionRange, encoding)
		if err != nil || r.Start.Line == sig.line {
			continue
		}
		cand, err := e.declarationAt(ctx, core.Location{Path: sig.path, Range: r})
		if err == nil && cand.hasBody() {
			return cand
		}
	}
	return nil
}

func (e *Engine) declarationAt(ctx context.Context, loc core.Location) (*followDecl, error) {
	p, s, d, err := e.document(ctx, loc.Path, "")
	if err != nil {
		return nil, err
	}
	raw, err := e.requestDocumentSymbolTree(ctx, p, s, d)
	if err != nil {
		return nil, err
	}
	var tree []protocol.DocumentSymbol
	if json.Unmarshal(raw, &tree) != nil || len(tree) == 0 || tree[0].Name == "" {
		return nil, fmt.Errorf("no document symbols in %s", loc.Path)
	}
	encoding := s.Capabilities().PositionEncoding
	pos, err := document.ToLSP(d.Text, loc.Range.Start, encoding)
	if err != nil {
		return nil, err
	}
	node := symbolAt(tree, pos)
	if node == nil {
		return nil, fmt.Errorf("no declaration at %s:%d", loc.Path, loc.Range.Start.Line)
	}
	r, err := rangeFromText(d.Text, node.Range, encoding)
	if err != nil {
		return nil, err
	}
	start, err := byteOffsetAtCorePosition(d.Text, r.Start)
	if err != nil {
		return nil, err
	}
	end, err := byteOffsetAtCorePosition(d.Text, r.End)
	if err != nil || end < start {
		return nil, fmt.Errorf("bad declaration range in %s", loc.Path)
	}
	// Start at the beginning of the line so columns stay file columns.
	for start > 0 && d.Text[start-1] != '\n' {
		start--
	}
	text := string(d.Text[start:end])
	first, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return &followDecl{path: loc.Path, name: node.Name, line: loc.Range.Start.Line, startLine: r.Start.Line,
		first: strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(first), "{")), text: text}, nil
}

func (d *followDecl) hasBody() bool {
	_, body, _ := d.shape()
	return body >= 0
}

// shape classifies the declaration: alias (`const x = y as T`), a body
// (block or arrow expression), or neither. It returns the aliased name's
// offset, the body offset and whether the body is an expression.
func (d *followDecl) shape() (alias, body int, expr bool) {
	text := d.text
	if typeDeclaration.MatchString(text) {
		return -1, -1, false // members, not a function body
	}
	if init := topLevelInitializer(text); init >= 0 {
		rest := strings.TrimLeft(text[init:], " \t\n")
		lead := init + len(text[init:]) - len(rest)
		if m := aliasInit.FindStringSubmatchIndex(rest); m != nil {
			return lead + m[2], -1, false
		}
		if arrow := topLevelArrow(text[init:]); arrow >= 0 {
			after := init + arrow + 2
			trimmed := strings.TrimLeft(text[after:], " \t\n")
			at := after + len(text[after:]) - len(trimmed)
			if strings.HasPrefix(trimmed, "{") {
				return -1, at, false
			}
			return -1, at, true
		}
		if strings.HasPrefix(rest, "function") {
			if open := bodyOpen([]byte(rest)); open >= 0 {
				return -1, lead + open, false
			}
		}
		return -1, -1, false
	}
	if open := bodyOpen([]byte(text)); open >= 0 {
		return -1, open, false
	}
	return -1, -1, false
}

var typeDeclaration = regexp.MustCompile(`^\s*(?:export\s+)?(?:declare\s+)?(?:default\s+)?(?:abstract\s+)?(?:interface|class|enum|type|namespace|module)\b`)

var aliasInit = regexp.MustCompile(`^([A-Za-z_$#][\w$]*(?:\.[A-Za-z_$#][\w$]*)*)\s*(?:as\b|satisfies\b|;|\n|$)`)

// forward returns the call this declaration only forwards to, or nil when
// the declaration does real work (or is not a function).
func (d *followDecl) forward() *followCall {
	alias, body, expr := d.shape()
	if alias >= 0 {
		m := aliasInit.FindStringSubmatch(d.text[alias:])
		name := m[1]
		if dot := strings.LastIndex(name, "."); dot >= 0 {
			alias += dot + 1
			name = name[dot+1:]
		}
		return d.callAt(alias, name)
	}
	if body < 0 {
		return nil
	}
	if expr {
		m := calleeAtStart.FindStringSubmatchIndex(d.text[body:])
		if m == nil || !callEndsStatement(d.text[body:], m[1]-1) {
			return nil
		}
		return d.callAt(body+m[2], d.text[body+m[2]:body+m[3]])
	}
	inner := d.text[body+1:]
	if closeAt := strings.LastIndexByte(inner, '}'); closeAt >= 0 {
		inner = inner[:closeAt]
	}
	var meaningful []int // offsets (in d.text) of meaningful lines
	offset := body + 1
	for _, line := range strings.SplitAfter(inner, "\n") {
		t := strings.TrimSpace(line)
		if t != "" && !strings.HasPrefix(t, "//") && !strings.HasPrefix(t, "*") && !strings.HasPrefix(t, "/*") && strings.Trim(t, "{}();") != "" {
			meaningful = append(meaningful, offset)
		}
		offset += len(line)
	}
	if len(meaningful) == 0 || len(meaningful) > followWrapperLines {
		return nil
	}
	// Forward through the returned call, or the single statement's call.
	for _, at := range meaningful {
		line := d.text[at:]
		line, _, _ = strings.Cut(line, "\n")
		trimmed := strings.TrimLeft(line, " \t")
		lead := at + len(line) - len(trimmed)
		if rest, ok := strings.CutPrefix(trimmed, "return "); ok {
			lead += len("return ")
			trimmed = strings.TrimLeft(rest, " \t")
			lead += len(rest) - len(strings.TrimLeft(rest, " \t"))
		} else if len(meaningful) > 1 {
			continue
		}
		if m := calleeAtStart.FindStringSubmatchIndex(trimmed); m != nil && callEndsStatement(d.text[lead:], m[1]-1) {
			return d.callAt(lead+m[2], trimmed[m[2]:m[3]])
		}
	}
	return nil
}

// calleeAtStart matches an expression that starts with a call, skipping
// `this.`, `new ` and member chains: the last name before "(" is the callee.
var calleeAtStart = regexp.MustCompile(`^(?:await\s+|new\s+)?(?:[A-Za-z_$#][\w$]*\??\.)*([A-Za-z_$#][\w$]*)\s*(?:<[^()<>]*>)?\s*\(`)

// callEndsStatement reports whether the call whose "(" is at open is the
// whole statement: `return f(x)` forwards, `return t.f(x) + "!"` does work.
func callEndsStatement(text string, open int) bool {
	depth := 0
	var quote byte
	for i := open; i < len(text); i++ {
		c := text[i]
		if quote != 0 {
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				rest, _, _ := strings.Cut(text[i+1:], "\n")
				rest = strings.TrimSpace(rest)
				return rest == "" || rest == ";" || strings.HasPrefix(rest, "//")
			}
		}
	}
	return false
}

func (d *followDecl) callAt(offset int, name string) *followCall {
	before := d.text[:offset]
	line := d.startLine + strings.Count(before, "\n")
	lineStart := strings.LastIndexByte(before, '\n') + 1
	return &followCall{name: name, line: line, column: utf8.RuneCountInString(before[lineStart:]) + 1}
}

func (d *followDecl) bodyLines(limit int) (string, bool) {
	lines := strings.Split(strings.TrimRight(d.text, "\n"), "\n")
	if len(lines) <= limit {
		return strings.Join(lines, "\n"), false
	}
	return strings.Join(lines[:limit], "\n"), true
}

// topLevelInitializer finds "=" starting a variable or property initializer:
// outside brackets, not part of "=>", "==", "!=", "<=", ">=".
func topLevelInitializer(text string) int {
	depth := 0
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '(', '[', '{', '<':
			if c == '{' && depth == 0 {
				return -1 // a body before any initializer: not a variable
			}
			depth++
		case ')', ']', '}':
			depth--
		case '>':
			if i > 0 && text[i-1] == '=' {
				continue
			}
			depth--
		case '=':
			if depth != 0 {
				continue
			}
			if i+1 < len(text) && (text[i+1] == '>' || text[i+1] == '=') {
				i++
				continue
			}
			if i > 0 && strings.ContainsRune("!<>=", rune(text[i-1])) {
				continue
			}
			return i + 1
		case '\'', '"', '`':
			for i++; i < len(text) && text[i] != c; i++ {
				if text[i] == '\\' {
					i++
				}
			}
		}
	}
	return -1
}

// topLevelArrow finds the "=>" of an arrow function at bracket depth 0,
// after its parameter list.
func topLevelArrow(text string) int {
	depth := 0
	for i := 0; i+1 < len(text); i++ {
		switch c := text[i]; c {
		case '(', '[', '{':
			if c == '{' && depth == 0 {
				return -1
			}
			depth++
		case ')', ']', '}':
			depth--
		case '=':
			if text[i+1] == '>' && depth == 0 {
				return i
			}
		case '\n':
			if depth == 0 && i > 0 && !strings.ContainsRune(",(=:", rune(lastNonSpace(text[:i]))) {
				return -1
			}
		}
	}
	return -1
}

func lastNonSpace(s string) byte {
	s = strings.TrimRight(s, " \t")
	if s == "" {
		return 0
	}
	return s[len(s)-1]
}

// bodyOpen finds the "{" opening a class or function body: the first one
// outside parentheses and type arguments (`Schema = {}` in a generic default,
// `{ a }` in a parameter).
func bodyOpen(text []byte) int {
	parens, angles := 0, 0
	for i := 0; i < len(text); i++ {
		switch c := text[i]; c {
		case '(':
			parens++
		case ')':
			parens--
		case '<':
			angles++
		case '>':
			if i > 0 && text[i-1] == '=' {
				continue // =>
			}
			if angles > 0 {
				angles--
			}
		case '{':
			if parens == 0 && angles == 0 {
				return i
			}
		case '\'', '"', '`':
			for i++; i < len(text) && text[i] != c; i++ {
				if text[i] == '\\' {
					i++
				}
			}
		}
	}
	return -1
}
