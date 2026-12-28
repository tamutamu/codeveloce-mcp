package tools

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"

	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/fileuri"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// tsSearchAnchorLimit bounds the extra navto queries one search may send.
const tsSearchAnchorLimit = 3

// workspaceSymbols runs workspace/symbol. typescript-language-server sends
// tsserver's navto with the most recently used open file, so only that
// file's project is searched: after a search had opened a test or benchmark
// file from another project, `MiddlewareHandler` in Hono's src/types.ts came
// back as no result at all, and resolve_imports reported it as not exported
// (Claude Code A/B, 2026-12-04). Before the query, each candidate file that
// declares the name is made the most recently used one (a hover bumps it),
// one query per such file, and the answers are merged.
func (e *Engine) workspaceSymbols(ctx context.Context, p language.Profile, s *session.Session, query string, candidates []projectCandidate) ([]protocol.WorkspaceSymbol, error) {
	anchors := []projectCandidate{{}}
	if p.SessionKey == "typescript-javascript" {
		if declaring := tsDeclaringCandidates(candidates, query, tsSearchAnchorLimit); len(declaring) > 0 {
			anchors = declaring
		}
	}
	var out []protocol.WorkspaceSymbol
	seen := map[string]bool{}
	var firstErr error
	answered := false
	for _, anchor := range anchors {
		if anchor.path != "" {
			if d, err := e.Docs.Sync(ctx, s, anchor.path, anchor.languageID); err == nil {
				callCtx, cancel := e.callContext(ctx)
				var ignored any
				_ = s.Request(callCtx, "textDocument/hover", map[string]any{
					"textDocument": protocol.TextDocumentIdentifier{URI: d.URI},
					"position":     protocol.Position{},
				}, &ignored)
				cancel()
			}
		}
		raw, err := e.navto(ctx, s, query)
		// The first search of a project that has just been opened sometimes
		// answers without it (3 in 100 runs of the solution-style fixture),
		// and the next one finds it: ask once more when the file that
		// declares the name is missing. documentSymbol waits for that file.
		if err == nil && anchor.path != "" && !slices.ContainsFunc(raw, func(sym protocol.WorkspaceSymbol) bool {
			return fileuri.Key(sym.Location.URI) == fileuri.Key(document.FileURI(anchor.path))
		}) {
			callCtx, cancel := e.callContext(ctx)
			var ignored any
			_ = s.Request(callCtx, "textDocument/documentSymbol", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: document.FileURI(anchor.path)}}, &ignored)
			cancel()
			var again []protocol.WorkspaceSymbol
			if again, err = e.navto(ctx, s, query); err == nil {
				raw = append(raw, again...)
			}
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		answered = true
		for _, sym := range raw {
			key := sym.Name + "\x00" + sym.Location.URI + "\x00" + rangeKey(sym.Location.Range)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, sym)
		}
	}
	if !answered {
		return nil, firstErr
	}
	return out, nil
}

func (e *Engine) navto(ctx context.Context, s *session.Session, query string) ([]protocol.WorkspaceSymbol, error) {
	callCtx, cancel := e.callContext(ctx)
	defer cancel()
	var raw []protocol.WorkspaceSymbol
	err := s.Request(callCtx, "workspace/symbol", map[string]string{"query": query}, &raw)
	return raw, err
}

func rangeKey(r protocol.Range) string {
	return fmt.Sprintf("%d:%d-%d:%d", r.Start.Line, r.Start.Character, r.End.Line, r.End.Character)
}

// tsDeclaringCandidates returns candidate files whose text declares query,
// source files before tests.
func tsDeclaringCandidates(candidates []projectCandidate, query string, limit int) []projectCandidate {
	if query == "" || len(candidates) == 0 {
		return nil
	}
	// A member declared in a class body: `  query(`, `  async query<`, `  query?:`.
	pattern, err := regexp.Compile(`(?m)^\s*(?:(?:public|private|protected|static|readonly|async|abstract|override|declare|get|set)\s+)*` + regexp.QuoteMeta(query) + `\s*[(<:?]`)
	if err != nil {
		return nil
	}
	strict := regexp.MustCompile(`\b(?:function\*?|class|interface|type|enum|const|let|var|namespace)\s+` + regexp.QuoteMeta(query) + `\b`)
	var primary, tests, loose []projectCandidate
	for _, c := range candidates {
		text, err := os.ReadFile(c.path)
		if err != nil || !bytes.Contains(text, []byte(query)) {
			continue
		}
		switch {
		case strict.Match(text) && isTestPath(c.rel):
			tests = append(tests, c)
		case strict.Match(text):
			primary = append(primary, c)
		case pattern.Match(text):
			loose = append(loose, c)
		}
	}
	out := append(append(primary, tests...), loose...)
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}
