package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// populateLocationPreviews adds the actual source line to exact LSP locations.
// This lets agents request rg-like evidence without another file read while
// preserving the semantic precision of reference/definition results.
func (e *Engine) populateLocationPreviews(locations []core.Location) error {
	return e.populateLinePreviews(locations, false)
}

// referenceCallLines caps the lines a multi-line call adds to its reference.
const referenceCallLines = 12

// populateLinePreviews sets each location's line. With calls, a line that
// leaves a parenthesis open continues, newline-separated, until it closes:
// agents read the arguments of every multi-line call in another turn
// (grep -A8 does it in one; docs/benchmarks/claude-2026-12-18.md).
func (e *Engine) populateLinePreviews(locations []core.Location, calls bool) error {
	files := make(map[string][]string)
	for i := range locations {
		location := &locations[i]
		lines, ok := files[location.Path]
		if !ok {
			full, err := e.WS.Resolve(location.Path)
			if err != nil {
				return err
			}
			data, err := os.ReadFile(full)
			if err != nil {
				return core.WithCause(core.IncompleteSearch, "cannot read source line for LSP location "+location.Path, err)
			}
			lines = strings.Split(string(data), "\n")
			files[location.Path] = lines
		}
		lineIndex := location.Range.Start.Line - 1
		if lineIndex < 0 || lineIndex >= len(lines) {
			return core.NewError(core.IncompleteSearch, "LSP location is outside current source for "+location.Path)
		}
		line := strings.TrimSuffix(lines[lineIndex], "\r")
		const maxBytes = 240
		if len(line) > maxBytes {
			snippet := line[:maxBytes]
			for !utf8.ValidString(snippet) {
				snippet = snippet[:len(snippet)-1]
			}
			line = snippet + "…"
		}
		location.Preview = line
		if calls {
			depth := parenDepth(line, 0)
			for next := lineIndex + 1; depth > 0 && next < len(lines) && next <= lineIndex+referenceCallLines; next++ {
				text := strings.TrimSuffix(lines[next], "\r")
				depth = parenDepth(text, depth)
				location.Preview += "\n" + text
			}
		}
	}
	if calls {
		attachUseContext(locations, files)
	}
	return nil
}

// A reference list with only a few uses outside imports and tests is usually
// read to change them: on Hono's contract task the agent read the lines
// around each of the three router call sites in a turn of its own after
// find_references (grep -B3 -A8 gave the baseline the same in its search).
const (
	referenceContextSites  = 6
	referenceContextBefore = 4
	referenceContextAfter  = 6
	referenceContextBytes  = 160
)

// attachUseContext quotes the lines around each use when there are at most
// referenceContextSites of them outside import lines and test files. Lines
// already shown (the use, its call's continuation, another use's context)
// are not repeated.
func attachUseContext(locations []core.Location, files map[string][]string) {
	var sites []int
	seen := map[string]bool{}
	for i, loc := range locations {
		lines := files[loc.Path]
		if isProjectTestFile(loc.Path) || inImport(lines, loc.Range.Start.Line) {
			continue
		}
		key := fmt.Sprintf("%s:%d", loc.Path, loc.Range.Start.Line)
		if !seen[key] {
			seen[key] = true
			sites = append(sites, i)
		}
	}
	if len(sites) == 0 || len(sites) > referenceContextSites {
		return
	}
	shown := map[string]bool{}
	for _, i := range sites {
		loc := locations[i]
		first := loc.Range.Start.Line
		last := first + strings.Count(loc.Preview, "\n")
		for n := first; n <= last; n++ {
			shown[fmt.Sprintf("%s:%d", loc.Path, n)] = true
		}
	}
	for _, i := range sites {
		loc := &locations[i]
		lines := files[loc.Path]
		first := loc.Range.Start.Line
		last := first + strings.Count(loc.Preview, "\n")
		for n := max(1, first-referenceContextBefore); n <= min(len(lines), last+referenceContextAfter); n++ {
			key := fmt.Sprintf("%s:%d", loc.Path, n)
			if shown[key] {
				continue
			}
			shown[key] = true
			text := strings.TrimRight(lines[n-1], "\r \t")
			if len(text) > referenceContextBytes {
				cut := referenceContextBytes
				for cut > 0 && !utf8.RuneStart(text[cut]) {
					cut--
				}
				text = text[:cut] + "…"
			}
			loc.Context = append(loc.Context, fmt.Sprintf("%d: %s", n, text))
		}
	}
}

// parenDepth adds the parentheses of line to depth, skipping quoted text.
func parenDepth(line string, depth int) int {
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'' || c == '`':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			return max(depth, 0)
		}
	}
	return max(depth, 0)
}

// referenceDeclarationLines caps the declaration quoted with a short
// reference list.
const referenceDeclarationLines = 60

// referenceDeclaration quotes the declaration whose name is at pos when it
// is at most referenceDeclarationLines long: with a few uses to change, the
// agent read the declaration it was changing too (Hono's contract task cut
// it off with grep -A32 and read the rest in another turn).
func (e *Engine) referenceDeclaration(ctx context.Context, p language.Profile, s *session.Session, d document.Document, pos protocol.Position) map[string]any {
	raw, err := e.requestDocumentSymbolTree(ctx, p, s, d)
	if err != nil {
		return nil
	}
	var tree []protocol.DocumentSymbol
	if json.Unmarshal(raw, &tree) != nil {
		return nil
	}
	var found *protocol.DocumentSymbol
	var walk func(nodes []protocol.DocumentSymbol)
	walk = func(nodes []protocol.DocumentSymbol) {
		for i := range nodes {
			n := &nodes[i]
			sel := n.SelectionRange
			if sel.Start.Line == pos.Line && sel.Start.Character <= pos.Character && pos.Character <= sel.End.Character {
				found = n
			}
			if n.Range.Start.Line <= pos.Line && pos.Line <= n.Range.End.Line {
				walk(n.Children)
			}
		}
	}
	walk(tree)
	if found == nil {
		return nil
	}
	start, end := found.Range.Start.Line, found.Range.End.Line
	lines := strings.Split(string(d.Text), "\n")
	if end-start+1 > referenceDeclarationLines || end >= len(lines) {
		return nil
	}
	quoted := make([]string, 0, end-start+1)
	for n := start; n <= end; n++ {
		quoted = append(quoted, fmt.Sprintf("%d: %s", n+1, strings.TrimRight(lines[n], "\r \t")))
	}
	return map[string]any{"path": relativeMust(e, d.Path), "start": start + 1, "end": end + 1, "lines": quoted}
}

// referenceTextMentions reports the source lines that spell the queried name
// without being one of its references (same-named symbols, comments,
// strings) and the docs that name it. After a complete reference list agents
// still grepped for these, one turn each (claude-fastapi-final, fastapi-kwarg:
// 2 of 3 sessions). known holds the reference lines and the declaration.
func (e *Engine) referenceTextMentions(ctx context.Context, p language.Profile, s *session.Session, d document.Document, pos protocol.Position, in map[string]any, locs []core.Location) map[string]any {
	name := e.targetWarmName(in)
	if name == "" {
		name = stringVal(in, "name")
	}
	if name == "" {
		name = identifierAt(d.Text, pos)
	}
	if name == "" {
		return nil
	}
	known := map[string]int{}
	for _, loc := range locs {
		known[renameLineKey(loc.Path, loc.Range.Start.Line)]++
	}
	if rel, err := filepath.Rel(e.WS.Root(), d.Path); err == nil {
		known[renameLineKey(filepath.ToSlash(rel), pos.Line+1)]++
	}
	var target *goTarget
	if p.SessionKey == "go" {
		target = e.goTargetAt(d.Path, pos.Line, name)
	}
	out, ok := e.renameLeftovers(ctx, p, s.Root(), name, nil, known, target)
	if !ok {
		return nil
	}
	out["name"] = name
	// What the server did not load is not known to be something else.
	if n, _ := out["unchecked_count"].(int); n > 0 {
		var checked, unchecked []map[string]any
		for _, line := range out["lines"].([]map[string]any) {
			if line["build_tag"] == true || line["other_module"] == true {
				unchecked = append(unchecked, line)
			} else {
				checked = append(checked, line)
			}
		}
		out["unchecked"] = map[string]any{"count": n, "lines": unchecked}
		out["count"], out["lines"] = out["count"].(int)-n, checked
		delete(out, "unchecked_count")
	}
	return out
}

// identifierAt returns the ASCII identifier around pos (UTF-16 columns equal
// byte columns on an ASCII line).
func identifierAt(text []byte, pos protocol.Position) string {
	lines := strings.Split(string(text), "\n")
	if pos.Line < 0 || pos.Line >= len(lines) {
		return ""
	}
	line := lines[pos.Line]
	for _, r := range line {
		if r >= utf8.RuneSelf {
			return ""
		}
	}
	start, end := pos.Character, pos.Character
	if start > len(line) {
		return ""
	}
	for start > 0 && identifierByte(line[start-1]) {
		start--
	}
	for end < len(line) && identifierByte(line[end]) {
		end++
	}
	return line[start:end]
}
