package tools

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/fileuri"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// tsserver answers textDocument/implementation and the incoming call
// hierarchy from one project: that of the declaration. Its own protocol takes
// the project to answer from, so the projects of the files outside that use
// the symbol are asked too.

// otherProjects is what has to be asked besides the declaration's project.
type otherProjects struct {
	names  []string
	places []string // the uses there, to name when a question fails
	failed bool     // the project of some user is not known
}

func (e *Engine) otherProjectsUsing(ctx context.Context, s *session.Session, d document.Document, pos protocol.Position, outside map[string]bool) otherProjects {
	var other otherProjects
	if !slices.ContainsFunc(mapValues(outside), func(v bool) bool { return v }) {
		return other
	}
	locs, err := e.locationsAt(ctx, nil, s, d.URI, pos, "textDocument/references", map[string]any{"context": map[string]bool{"includeDeclaration": false}})
	if err != nil {
		other.places, other.failed = []string{"the reference search failed"}, true
		return other
	}
	text := map[string][]string{}
	asked := map[string]bool{}
	for _, loc := range locs {
		if !outside[loc.Path] {
			continue
		}
		if text[loc.Path] == nil {
			data, _ := readWorkspaceFile(e.WS, loc.Path)
			text[loc.Path] = splitLines(data)
		}
		if inImport(text[loc.Path], loc.Range.Start.Line) {
			continue
		}
		if place := fmt.Sprintf("%s:%d", loc.Path, loc.Range.Start.Line); !slices.Contains(other.places, place) {
			other.places = append(other.places, place)
		}
		if asked[loc.Path] {
			continue
		}
		asked[loc.Path] = true
		info, ok := e.tsserverProjectInfo(ctx, s, filepath.Join(e.WS.Root(), filepath.FromSlash(loc.Path)), false)
		if !ok {
			other.failed = true
		} else if !slices.Contains(other.names, info.ConfigFileName) {
			other.names = append(other.names, info.ConfigFileName)
		}
	}
	return other
}

func mapValues(m map[string]bool) []bool {
	out := make([]bool, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// missed is the warning for uses whose project could not be asked.
func (o otherProjects) missed() string {
	at := o.places
	if len(at) > 5 {
		at = append(slices.Clone(at[:5]), "…")
	}
	return fmt.Sprintf("%d use(s) in files outside the TypeScript project may be missing from this list (%s); find_references shows them", len(o.places), strings.Join(at, ", "))
}

// tsserverAt runs a position request of tsserver as seen by project.
func (e *Engine) tsserverAt(ctx context.Context, s *session.Session, command string, d document.Document, pos protocol.Position, project string, body any) bool {
	callCtx, cancel := e.callContext(ctx)
	defer cancel()
	resp := struct {
		Success bool `json:"success"`
		Body    any  `json:"body"`
	}{Body: body}
	err := s.Request(callCtx, "workspace/executeCommand", map[string]any{
		"command":   "typescript.tsserverRequest",
		"arguments": []any{command, map[string]any{"file": d.Path, "projectFileName": project, "line": pos.Line + 1, "offset": pos.Character + 1}},
	}, &resp)
	return err == nil && resp.Success
}

type tsserverSpan struct {
	Start tsserverPos `json:"start"`
	End   tsserverPos `json:"end"`
}

func (t tsserverSpan) lsp() protocol.Range {
	at := func(p tsserverPos) protocol.Position {
		return protocol.Position{Line: max(p.Line-1, 0), Character: max(p.Offset-1, 0)}
	}
	return protocol.Range{Start: at(t.Start), End: at(t.End)}
}

// otherImplementations returns the implementations only other projects see,
// and a warning when one of them could not be asked.
func (e *Engine) otherImplementations(ctx context.Context, s *session.Session, d document.Document, pos protocol.Position, outside map[string]bool) ([]core.Location, string) {
	other := e.otherProjectsUsing(ctx, s, d, pos, outside)
	var out []core.Location
	failed := other.failed
	for _, project := range other.names {
		var found []struct {
			File string `json:"file"`
			tsserverSpan
		}
		if !e.tsserverAt(ctx, s, "implementation", d, pos, project, &found) {
			failed = true
			continue
		}
		for _, f := range found {
			loc, err := e.location(protocol.Location{URI: document.FileURI(filepath.FromSlash(f.File)), Range: f.lsp()}, s.Capabilities().PositionEncoding)
			if err == nil {
				out = append(out, loc)
			}
		}
	}
	if failed {
		return out, other.missed()
	}
	return out, ""
}

// appendNewLocations adds the locations of more that start where none of locs does.
func appendNewLocations(locs, more []core.Location) []core.Location {
	at := func(l core.Location) string {
		return fmt.Sprintf("%s:%d:%d", l.Path, l.Range.Start.Line, l.Range.Start.Column)
	}
	seen := map[string]bool{}
	for _, l := range locs {
		seen[at(l)] = true
	}
	for _, l := range more {
		if !seen[at(l)] {
			seen[at(l)] = true
			locs = append(locs, l)
		}
	}
	return locs
}

// otherCallers returns the callers only other projects see, and a warning when
// one of them could not be asked.
func (e *Engine) otherCallers(ctx context.Context, s *session.Session, d document.Document, pos protocol.Position, outside map[string]bool) ([]protocol.CallHierarchyIncomingCall, string) {
	other := e.otherProjectsUsing(ctx, s, d, pos, outside)
	var out []protocol.CallHierarchyIncomingCall
	failed := other.failed
	for _, project := range other.names {
		var found []struct {
			From struct {
				Name      string       `json:"name"`
				Kind      string       `json:"kind"`
				File      string       `json:"file"`
				Span      tsserverSpan `json:"span"`
				Selection tsserverSpan `json:"selectionSpan"`
			} `json:"from"`
			Sites []tsserverSpan `json:"fromSpans"`
		}
		if !e.tsserverAt(ctx, s, "provideCallHierarchyIncomingCalls", d, pos, project, &found) {
			failed = true
			continue
		}
		for _, f := range found {
			name, kind := f.From.Name, tsSymbolKind(f.From.Kind)
			if f.From.Kind == "script" || f.From.Kind == "module" {
				name = filepath.Base(f.From.File)
			}
			call := protocol.CallHierarchyIncomingCall{From: protocol.CallHierarchyItem{Name: name, Kind: kind, URI: document.FileURI(filepath.FromSlash(f.From.File)), Range: f.From.Span.lsp(), SelectionRange: f.From.Selection.lsp()}}
			for _, site := range f.Sites {
				call.FromRanges = append(call.FromRanges, site.lsp())
			}
			out = append(out, call)
		}
	}
	if failed {
		return out, other.missed()
	}
	return out, ""
}

// tsSymbolKind is the LSP SymbolKind of a tsserver ScriptElementKind.
func tsSymbolKind(kind string) int {
	switch kind {
	case "script", "module":
		return 2
	case "class", "local class":
		return 5
	case "method":
		return 6
	case "getter", "setter":
		return 7
	case "constructor":
		return 9
	case "const", "let", "var", "local var":
		return 13
	}
	return 12
}

// mergeIncomingCalls joins the entries of one caller; two projects that both
// contain it each report it.
func mergeIncomingCalls(calls []protocol.CallHierarchyIncomingCall) []protocol.CallHierarchyIncomingCall {
	index := map[string]int{}
	var out []protocol.CallHierarchyIncomingCall
	for _, c := range calls {
		key := fmt.Sprintf("%s:%d:%d", fileuri.Key(c.From.URI), c.From.SelectionRange.Start.Line, c.From.SelectionRange.Start.Character)
		i, ok := index[key]
		if !ok {
			index[key] = len(out)
			out = append(out, c)
			continue
		}
		for _, r := range c.FromRanges {
			if !slices.Contains(out[i].FromRanges, r) {
				out[i].FromRanges = append(out[i].FromRanges, r)
			}
		}
	}
	return out
}
