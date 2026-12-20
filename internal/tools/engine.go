// Package tools implements semantic navigation and explicit LSP-backed edit operations.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/transport"
	"github.com/tamutamu/codeveloce-mcp/internal/normalize"
	"github.com/tamutamu/codeveloce-mcp/internal/symbol"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

// Engine coordinates MCP tool requests with workspace, document, and LSP state.
type Engine struct {
	WS       *workspace.Workspace
	runtime  config.Runtime
	Sessions *session.Manager
	Docs     *document.Store
	// OverlayMu: check_errors write-locks it while the changed files
	// temporarily show their committed content to the language servers;
	// every other tool call holds the read lock.
	OverlayMu       sync.RWMutex
	baseline        baseline
	Symbols         *symbol.Registry
	Timeout         time.Duration
	DiagnosticsWait time.Duration
	MaxResults      int

	primed         sync.Map // primeKey -> struct{}: document primed once
	candidateCache sync.Map // warm-up key -> candidateEntry
}

// New builds an engine with session-local document and symbol stores.
func New(ws *workspace.Workspace, cfg config.Runtime) *Engine {
	return &Engine{
		WS:              ws,
		runtime:         cfg,
		Sessions:        session.NewManager(ws.Root(), cfg.Servers),
		Docs:            document.NewStore(),
		Symbols:         symbol.New(),
		Timeout:         cfg.RequestTimeout,
		DiagnosticsWait: cfg.DiagnosticsWait,
		MaxResults:      cfg.MaxResults,
	}
}

// SearchSymbols queries every configured LSP for the selected language, not
// just the first monorepo root. Failure of one server is an incomplete search
// and must not masquerade as a successful empty or unique result.
func (e *Engine) SearchSymbols(ctx context.Context, in map[string]any) (map[string]any, error) {
	detail, err := symbolListDetail(in)
	if err != nil {
		return nil, err
	}
	withSource := boolValDefault(in, "include_source", false)
	maxLines, sourceLimit := 0, 0
	if withSource {
		maxLines, err = relationSourceMaxLines(in, "source")
		if err != nil {
			return nil, err
		}
		sourceLimit, err = e.relationSourceLimit(in, "source")
		if err != nil {
			return nil, err
		}
	}
	limit, err := e.limit(in)
	if err != nil {
		return nil, err
	}
	// A navigational search should not flood the agent with hundreds of
	// lower-ranked local variables by default. Callers can request more.
	if intVal(in, "limit") == 0 {
		limit = min(limit, 20)
	}
	query := stringVal(in, "query")
	if query == "" {
		return nil, core.NewError(core.InvalidArgument, "query must be a non-empty string")
	}
	langs, err := e.searchLanguages(stringVal(in, "language"))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	all := make([]core.SymbolSummary, 0)
	searched := make([]string, 0, len(langs))
	var failures []error
	var partial []string
	for _, lang := range langs {
		p, err := language.Require(lang)
		if err != nil {
			return nil, err
		}
		found, warnings, err := e.searchProfile(ctx, p, query, in)
		if err != nil {
			// One missing language server must not hide the hits from the
			// others in a mixed workspace; the reply is marked incomplete.
			if len(langs) == 1 {
				return nil, err
			}
			failures = append(failures, err)
			continue
		}
		searched = append(searched, p.SessionKey)
		partial = append(partial, warnings...)
		for _, summary := range found {
			key := fmt.Sprintf("%s:%v:%s", summary.Path, summary.SelectionRange, summary.Name)
			if seen[key] {
				continue
			}
			seen[key] = true
			all = append(all, summary)
		}
	}
	if len(searched) == 0 && len(failures) > 0 {
		return nil, failures[0]
	}
	all, otherMatches := e.declarationsNamed(all, query)
	// Coding agents usually search a named declaration, not every local
	// containing the query. Return exact/top-level names before incidental
	// nested variables instead of letting alphabetical file order hide the
	// relevant declaration behind a result limit.
	sort.Slice(all, func(i, j int) bool {
		left, right := searchSymbolPriority(all[i], query), searchSymbolPriority(all[j], query)
		if left != right {
			return left < right
		}
		if all[i].Path != all[j].Path {
			return all[i].Path < all[j].Path
		}
		if all[i].Range.Start.Line != all[j].Range.Start.Line {
			return all[i].Range.Start.Line < all[j].Range.Start.Line
		}
		return all[i].Name < all[j].Name
	})
	totalMatches := len(all)
	truncated := len(all) > limit
	if truncated {
		all = all[:limit]
	}
	output := projectSymbols(all, detail)
	if withSource {
		exact, other := partitionExactName(all, query)
		// One exact declaration can be edited from its body. Zero exact hits
		// are fuzzy names (WordCount vs wordCount); many exact hits are
		// same-named declarations (every Sanitize). Source for either set is
		// what the agent re-reads from the file the test already named.
		if len(exact) == 1 {
			exactRows, _ := e.summariesWithSource(ctx, exact, projectSymbols(exact, "compact"), maxLines, sourceLimit).([]map[string]any)
			otherRows, _ := projectSymbols(other, "compact").([]map[string]any)
			output = append(exactRows, otherRows...)
		}
	}
	meta := core.Meta{Complete: len(failures) == 0 && len(partial) == 0, Truncated: truncated, Servers: searched}
	for _, failure := range failures {
		meta.Warnings = append(meta.Warnings, firstLine(failure.Error()))
	}
	meta.Warnings = append(meta.Warnings, partial...)
	result := map[string]any{"symbols": output, "total_matches": totalMatches, "meta": meta}
	if otherMatches > 0 {
		result["other_matches"] = otherMatches
	}
	return result, nil
}

// reexportLine matches lines that only import or re-export a name.
var reexportLine = regexp.MustCompile(`^\s*(import\b|export\s*(type\s*)?\{|export\s*\*|from\s)`)

// declarationsNamed keeps the declarations spelled exactly like the query
// when there are any: tsserver's workspace/symbol also returns
// case-insensitive and substring names (UpgradeWebSocket for
// upgradeWebSocket) and the names bound by `export { x } from` and imports,
// which on Hono buried 6 declarations among 38 hits. Other hits are counted,
// not listed. With no exact declaration, every hit is kept (fuzzy search).
func (e *Engine) declarationsNamed(all []core.SymbolSummary, query string) ([]core.SymbolSummary, int) {
	files := map[string][][]byte{}
	var exact []core.SymbolSummary
	for _, item := range all {
		if item.Name != query {
			continue
		}
		lines, ok := files[item.Path]
		if !ok {
			if text, err := readWorkspaceFile(e.WS, item.Path); err == nil {
				lines = bytes.Split(text, []byte("\n"))
			}
			files[item.Path] = lines
		}
		if line := item.SelectionRange.Start.Line; line >= 1 && line <= len(lines) && reexportLine.Match(lines[line-1]) {
			continue
		}
		exact = append(exact, item)
	}
	if len(exact) == 0 {
		return all, 0
	}
	return exact, len(all) - len(exact)
}

// searchProfile queries every configured server of one language profile.
func (e *Engine) searchProfile(ctx context.Context, p language.Profile, query string, in map[string]any) ([]core.SymbolSummary, []string, error) {
	servers, err := e.Sessions.ForAll(p.SessionKey)
	if err != nil {
		return nil, nil, err
	}
	all := make([]core.SymbolSummary, 0)
	type searchFailure struct{ root, message string }
	var failed []searchFailure
	var answeredRoots []string
	var firstFailure error
	answered := 0
	if p.SessionKey == "typescript-javascript" {
		servers = outermostServers(servers)
	}
	for _, server := range servers {
		var candidates []projectCandidate
		// Pyright and tsserver answer only for files they have open or a
		// loaded project, so candidate files are opened before the query.
		// A monorepo subproject with no file mentioning the query cannot
		// declare it: skipping it avoids starting its server, and a cold
		// tsserver there answers "No Project" instead of an empty list.
		if projectWarmSupported(p) {
			found, err := e.projectCandidates(ctx, p, server.Root(), query, true, false)
			if err != nil {
				return nil, nil, core.WithCause(core.IncompleteSearch, "could not prepare workspace symbol index", err)
			}
			candidates = found
			if len(candidates) == 0 {
				continue
			}
			if err := server.Ensure(ctx); err != nil {
				return nil, nil, err
			}
			if err := e.openCandidates(ctx, server, candidates); err != nil {
				return nil, nil, core.WithCause(core.IncompleteSearch, "could not prepare workspace symbol index", err)
			}
		}
		raw, err := e.workspaceSymbols(ctx, p, server, query, candidates)
		if err != nil {
			// One monorepo subproject failing must not hide the others.
			failure := core.WithCause(core.IncompleteSearch, "workspace symbol query failed in "+e.serverLabel(p, server), err)
			if firstFailure == nil {
				firstFailure = failure
			}
			failed = append(failed, searchFailure{root: server.Root(), message: firstLine(failure.Message)})
			continue
		}
		answered++
		answeredRoots = append(answeredRoots, server.Root())
		for _, candidate := range raw {
			if !kindAllowed(normalize.Kind(candidate.Kind), in) {
				continue
			}
			// LSP workspace results can include standard-library and dependency
			// symbols outside our workspace. They are intentionally out of scope.
			if _, err := normalize.URIPath(e.WS, candidate.Location.URI); err != nil {
				continue
			}
			summary, err := e.symbolFromWorkspace(p, candidate, server)
			if err != nil {
				return nil, nil, core.WithCause(core.IncompleteSearch, "could not decode workspace symbol", err)
			}
			all = append(all, summary)
		}
	}
	if answered == 0 && firstFailure != nil {
		return nil, nil, firstFailure
	}
	// A subproject inside a root that answered is covered: the outer server
	// opened the same candidate files. Only uncovered failures are gaps.
	var warnings []string
	for _, failure := range failed {
		covered := false
		for _, root := range answeredRoots {
			if rel, err := filepath.Rel(root, failure.root); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				covered = true
				break
			}
		}
		if !covered {
			warnings = append(warnings, failure.message)
		}
	}
	return all, warnings, nil
}

// outermostServers drops servers whose root is inside another server's root.
// tsserver assigns each opened file to its nearest tsconfig, so the outer
// server already answers for a nested subproject; starting one tsserver per
// adapter or benchmark folder only cost seconds on Hono.
func outermostServers(servers []*session.Session) []*session.Session {
	out := make([]*session.Session, 0, len(servers))
	for i, server := range servers {
		nested := false
		for j, other := range servers {
			if i == j || other.Root() == server.Root() {
				continue
			}
			if rel, err := filepath.Rel(other.Root(), server.Root()); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				nested = true
				break
			}
		}
		if !nested {
			out = append(out, server)
		}
	}
	return out
}

// serverLabel names a language server by its workspace-relative root.
func (e *Engine) serverLabel(p language.Profile, s *session.Session) string {
	if rel, err := e.WS.Relative(s.Root()); err == nil && rel != "." {
		return p.SessionKey + " (" + rel + ")"
	}
	return p.SessionKey
}

func firstLine(text string) string {
	if cut := strings.IndexByte(text, '\n'); cut >= 0 {
		return text[:cut]
	}
	return text
}

// searchLanguages picks the languages a search without an explicit language
// covers: every configured project language (Go, Python, TypeScript), which
// includes monorepo subprojects. Root marker files remain the fallback when
// nothing is configured.
func (e *Engine) searchLanguages(explicit string) ([]string, error) {
	if explicit != "" {
		return []string{explicit}, nil
	}
	langs := make([]string, 0, 3)
	for _, candidate := range []struct{ name, key string }{{"go", "go"}, {"python", "python"}, {"typescript", "typescript-javascript"}} {
		if e.Sessions.Configured(candidate.key) {
			langs = append(langs, candidate.name)
		}
	}
	if len(langs) > 0 {
		return langs, nil
	}
	return e.workspaceMarkerLanguages()
}

// partitionExactName separates declarations whose name is the query from
// prefix and substring hits. Comparison is case-sensitive: TestSanitize is
// not the declaration named Sanitize.
func partitionExactName(items []core.SymbolSummary, query string) (exact, other []core.SymbolSummary) {
	for _, item := range items {
		if item.Name == query {
			exact = append(exact, item)
		} else {
			other = append(other, item)
		}
	}
	return exact, other
}

// workspaceMarkerLanguages lists project languages from root marker files.
func (e *Engine) workspaceMarkerLanguages() ([]string, error) {
	root := e.WS.Root()
	found := make([]string, 0, 3)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
		found = append(found, "go")
	}
	for _, name := range []string{"pyproject.toml", "requirements.txt", "Pipfile", "setup.py"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			found = append(found, "python")
			break
		}
	}
	for _, name := range []string{"package.json", "tsconfig.json", "jsconfig.json"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			found = append(found, "typescript")
			break
		}
	}
	if len(found) == 0 {
		return nil, core.NewError(core.UnsupportedLanguage, "no Go, Python or TypeScript project was found in the workspace")
	}
	return found, nil
}

// searchSymbolPriority puts exact declarations before substring matches,
// and file/module-level declarations before function-local variables.
// The language server still owns identification: this only ranks its results.
func searchSymbolPriority(item core.SymbolSummary, query string) int {
	name, needle := strings.ToLower(item.Name), strings.ToLower(query)
	match := 3
	switch {
	case name == needle:
		match = 0
	case strings.HasPrefix(name, needle):
		match = 1
	case strings.Contains(name, needle):
		match = 2
	}
	scope := 0
	if item.ContainerName != "" {
		scope = 1
	}
	// Exact names first, then prefix matches and finally substring/fuzzy;
	// module-level declarations outrank nested names of the same class.
	if match <= 1 {
		return match*3 + scope*2
	}
	return match*3 + scope
}

// DocumentSymbols returns hierarchical symbols when supported by the server.
func (e *Engine) DocumentSymbols(ctx context.Context, in map[string]any) (map[string]any, error) {
	detail := stringVal(in, "detail")
	if detail != "" && detail != "outline" && detail != "compact" && detail != "full" {
		return nil, core.NewError(core.InvalidArgument, "detail must be compact, outline or full")
	}
	withSource := boolValDefault(in, "include_source", false)
	maxLines, sourceLimit := 0, 0
	limit := 0
	if withSource {
		var err error
		maxLines, err = relationSourceMaxLines(in, "source")
		if err != nil {
			return nil, err
		}
		sourceLimit, err = e.relationSourceLimit(in, "source")
		if err != nil {
			return nil, err
		}
		if intVal(in, "limit") != 0 {
			limit, err = e.limit(in)
			if err != nil {
				return nil, err
			}
		}
	}
	path := stringVal(in, "path")
	p, s, d, err := e.document(ctx, path, stringVal(in, "language"))
	if err != nil {
		return nil, err
	}
	raw, err := e.requestDocumentSymbolTree(ctx, p, s, d)
	if err != nil {
		return nil, err
	}

	var tree []protocol.DocumentSymbol
	if json.Unmarshal(raw, &tree) == nil && tree != nil {
		symbols := e.documentTree(p, s, d, tree)
		if withSource {
			var projected []any
			if detail == "full" {
				projected = symbols
			} else {
				projected = outlineDocumentSymbols(symbols)
			}
			total := len(projected)
			truncated := limit > 0 && total > limit
			if truncated {
				projected = projected[:limit]
			}
			for i, rawItem := range projected {
				if i >= sourceLimit {
					rawItem.(map[string]any)["source_omitted"] = "source_limit"
					continue
				}
				target := rawItem.(map[string]any)
				full := symbols[i].(map[string]any)
				declaration, ok := full["range"].(core.Range)
				if !ok {
					target["source_unavailable"] = "LSP declaration range unavailable"
					continue
				}
				source, cut, err := extractSymbolSource(d.Text, declaration, maxLines, maxSymbolSourceBytes, false)
				if err != nil {
					target["source_unavailable"] = "LSP declaration range invalid for current file"
					continue
				}
				target["source"] = source
				target["source_range"] = declaration
				if cut {
					target["source_truncated"] = true
				}
			}
			return map[string]any{"path": path, "symbols": projected, "total_symbols": total,
				"meta": core.Meta{Complete: true, Truncated: truncated}}, nil
		}
		if detail == "full" {
			return map[string]any{"symbols": symbols}, nil
		}
		return map[string]any{"path": path, "symbols": outlineDocumentSymbols(symbols)}, nil
	}

	var flat []protocol.SymbolInformation
	if err := json.Unmarshal(raw, &flat); err != nil {
		return nil, err
	}
	out := make([]core.SymbolSummary, 0, len(flat))
	for _, v := range flat {
		if x, err := e.symbolFromInfo(p, s, d, v); err == nil {
			out = append(out, x)
		}
	}
	if withSource {
		total := len(out)
		truncated := limit > 0 && total > limit
		if truncated {
			out = out[:limit]
		}
		projection := projectSymbols(out, detail)
		return map[string]any{"path": path, "symbols": e.summariesWithSource(ctx, out, projection, maxLines, sourceLimit),
			"total_symbols": total, "meta": core.Meta{Complete: true, Truncated: truncated}}, nil
	}
	if detail == "full" {
		return map[string]any{"symbols": out}, nil
	}
	return map[string]any{"path": path, "symbols": outlineFlatSymbols(out)}, nil
}

// requestDocumentSymbolTree fetches the raw textDocument/documentSymbol
// response for an already-resolved document, in whichever of the two
// shapes (hierarchical or flat) the server returns.
func (e *Engine) requestDocumentSymbolTree(ctx context.Context, p language.Profile, s *session.Session, d document.Document) (json.RawMessage, error) {
	if !s.Capabilities().DocumentSymbol {
		return nil, e.unsupported(p, "textDocument/documentSymbol")
	}
	var raw json.RawMessage
	callCtx, cancel := e.callContext(ctx)
	err := s.Request(callCtx, "textDocument/documentSymbol", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: d.URI}}, &raw)
	cancel()
	return raw, err
}

// Relationship resolves a target and invokes one location-based LSP method.
func (e *Engine) Relationship(ctx context.Context, name, method, cap string, in map[string]any) (map[string]any, error) {
	view := stringVal(in, "relation_view")
	if view != "" && view != "locations" && view != "lines" && view != "source" {
		return nil, core.NewError(core.InvalidArgument, "relation_view must be locations, lines or source")
	}
	referenceView := stringVal(in, "reference_view")
	if referenceView != "" {
		if name != "find_references" || referenceView != "files" {
			return nil, core.NewError(core.InvalidArgument, "reference_view=files is only valid for find_references")
		}
		if view == "lines" || view == "source" {
			return nil, core.NewError(core.InvalidArgument, "reference_view=files cannot be combined with relation_view")
		}
	}
	maxLines, err := relationSourceMaxLines(in, view)
	if err != nil {
		return nil, err
	}
	p, s, d, pos, err := e.target(ctx, in)
	if err != nil {
		return nil, err
	}
	if !capable(s.Capabilities(), cap) {
		return nil, e.unsupported(p, method)
	}
	if name == "find_references" || name == "find_implementations" {
		// tsserver loads the tsconfig project during the call-hierarchy prime
		// and then answers from files that were never opened. Walking the tree
		// was measured on TypeORM: without the prime, implementations came back
		// empty; with the prime and without the walk, references of
		// RelationMetadata.getEntityValue were all 31 and QueryRunner
		// implementations were all 19. Other language servers still need the walk.
		//
		// find_references on TypeScript opens test files only. The build project
		// already sees production files and excludes *.test.ts; opening those
		// tests is what makes their edit sites appear, without reading every
		// production file that mentions the name.
		if p.SessionKey == "typescript-javascript" && name == "find_references" {
			if err := e.warmProjectTestCandidates(ctx, p, s, e.warmNameForPosition(ctx, p, s, d, pos, in)); err != nil {
				return nil, err
			}
			if err := e.primeProjectOnce(ctx, p, s, d, pos); err != nil {
				return nil, err
			}
		} else if p.SessionKey != "typescript-javascript" {
			if err := e.warmProjectSymbolCandidates(ctx, p, s, e.warmNameForPosition(ctx, p, s, d, pos, in)); err != nil {
				return nil, err
			}
			if err := e.primeProjectSemantics(ctx, p, s, d, pos); err != nil {
				return nil, err
			}
		} else if err := e.primeProjectOnce(ctx, p, s, d, pos); err != nil {
			// The call-hierarchy load is several seconds and only the first
			// request needs it. A later reference or implementation query on
			// the same server already sees the project.
			return nil, err
		}
	}
	if name == "get_definition" && p.SessionKey == "typescript-javascript" {
		// The first request to a new tsserver can run before the tsconfig project
		// has loaded; it then answers an empty list that looks complete.
		if err := e.primeProjectOnce(ctx, p, s, d, pos); err != nil {
			return nil, err
		}
	}
	var extra map[string]any
	if name == "find_references" {
		extra = map[string]any{"context": map[string]bool{"includeDeclaration": boolValDefault(in, "include_declaration", false)}}
	}
	locs, err := e.locationsAt(ctx, nil, s, d.URI, pos, method, extra)
	if err != nil {
		return nil, err
	}
	if name == "find_implementations" && p.SessionKey == "typescript-javascript" {
		// Drop type-position hits before the result limit, or a noisy file
		// can push a real implementer off the end of the list.
		locs = e.keepTypeScriptClassImplementations(locs)
	}
	limit, err := e.limit(in)
	if err != nil {
		return nil, err
	}
	if referenceView == "files" {
		// Cap unique files, not individual hits, or one busy file hides the rest.
		files, truncated := uniqueReferenceFilePaths(locs, limit)
		return map[string]any{
			"files":           files,
			"reference_count": len(locs),
			"meta":            core.Meta{Complete: !truncated, Truncated: truncated},
		}, nil
	}
	tr := len(locs) > limit
	if tr {
		locs = locs[:limit]
	}
	if p.SessionKey == "go" && (name == "find_implementations" || name == "get_definition") {
		e.nameGoDeclarations(locs)
		if name == "find_implementations" {
			sortImplementations(locs)
		}
	}
	switch view {
	case "lines":
		if err := e.populateLinePreviews(locs, name == "find_references"); err != nil {
			return nil, err
		}
		if name == "find_implementations" {
			e.attachImplementationMembers(ctx, locs)
		}
	case "source":
		sourceLimit, err := e.relationSourceLimit(in, view)
		if err != nil {
			return nil, err
		}
		e.populateLocationSources(ctx, locs, maxLines, sourceLimit)
	}
	out := map[string]any{"locations": locs, "meta": core.Meta{Complete: !tr, Truncated: tr}}
	// A re-run that only compares locations (check_errors' freshness check)
	// skips the declaration quote and the project-wide text search.
	answerOnly := in[AnswerOnly] == true
	if name == "find_references" && view == "lines" && !answerOnly && slices.ContainsFunc(locs, func(l core.Location) bool { return l.Context != nil }) {
		if decl := e.referenceDeclaration(ctx, p, s, d, pos); decl != nil {
			out["declaration"] = decl
		}
	}
	if name == "find_references" && view == "lines" && !tr && !answerOnly {
		if mentions := e.referenceTextMentions(ctx, p, s, d, pos, in, locs); mentions != nil {
			out["text_mentions"] = mentions
		}
	}
	return out, nil
}

// AnswerOnly is an internal input key: the caller compares the locations and
// needs none of the text around them.
const AnswerOnly = "_answer_only"

func uniqueReferenceFilePaths(locs []core.Location, limit int) ([]string, bool) {
	seen := map[string]struct{}{}
	files := make([]string, 0)
	for _, loc := range locs {
		if _, ok := seen[loc.Path]; ok {
			continue
		}
		seen[loc.Path] = struct{}{}
		files = append(files, loc.Path)
	}
	sort.Strings(files)
	truncated := len(files) > limit
	if truncated {
		files = files[:limit]
	}
	return files, truncated
}

// locationsAt runs one location-based LSP method against an already-resolved
// target without re-resolving or re-syncing the document.
func (e *Engine) locationsAt(ctx context.Context, c *fileCache, s *session.Session, uri string, pos protocol.Position, method string, extra map[string]any) ([]core.Location, error) {
	params := map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: uri}, "position": pos}
	for k, v := range extra {
		params[k] = v
	}
	var raw json.RawMessage
	callCtx, cancel := e.callContext(ctx)
	err := s.Request(callCtx, method, params, &raw)
	cancel()
	if err != nil {
		return nil, err
	}
	return e.locationsIn(c, raw, s.Capabilities().PositionEncoding)
}

// Hierarchy prepares a call or type hierarchy before reading one level.
func (e *Engine) Hierarchy(ctx context.Context, name string, in map[string]any) (map[string]any, error) {
	view := stringVal(in, "relation_view")
	if view != "" && view != "locations" && view != "lines" && view != "source" {
		return nil, core.NewError(core.InvalidArgument, "relation_view must be locations, lines or source")
	}
	if _, err := relationSourceMaxLines(in, view); err != nil {
		return nil, err
	}
	if _, err := e.relationSourceLimit(in, view); err != nil {
		return nil, err
	}
	p, s, d, pos, err := e.target(ctx, in)
	if err != nil {
		return nil, err
	}
	if name != "get_incoming_calls" {
		return nil, core.NewError(core.InvalidArgument, "unknown hierarchy tool "+name)
	}
	// Same measurement as references: a TypeScript incoming-call query for
	// RelationMetadata.getEntityValue returned all 19 callers with the project
	// loaded and no file walk. Other servers still need candidate files open.
	// Test call sites are not in that hierarchy; find_references loads them.
	if p.SessionKey != "typescript-javascript" {
		if err := e.warmProjectSymbolCandidates(ctx, p, s, e.warmNameForPosition(ctx, p, s, d, pos, in)); err != nil {
			return nil, err
		}
	}
	if !s.Capabilities().CallHierarchy {
		return nil, e.unsupported(p, "textDocument/prepareCallHierarchy")
	}
	var raw json.RawMessage
	callCtx, cancel := e.callContext(ctx)
	err = s.Request(callCtx, "textDocument/prepareCallHierarchy", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: d.URI}, "position": pos}, &raw)
	cancel()
	if err != nil {
		return nil, err
	}
	return e.callHierarchy(ctx, name, p, s, raw, in)
}

// Diagnostics uses pull diagnostics when available and push diagnostics otherwise.
func (e *Engine) Diagnostics(ctx context.Context, in map[string]any) (map[string]any, error) {
	path := stringVal(in, "path")
	view := stringVal(in, "relation_view")
	if view != "" && view != "locations" && view != "lines" && view != "source" {
		return nil, core.NewError(core.InvalidArgument, "relation_view must be locations, lines or source")
	}
	if path == "" && view != "" && view != "locations" {
		return nil, core.NewError(core.InvalidArgument, "path is required for diagnostic source context")
	}
	maxLines, err := relationSourceMaxLines(in, view)
	if err != nil {
		return nil, err
	}
	sourceLimit, err := e.relationSourceLimit(in, view)
	if err != nil {
		return nil, err
	}
	limit, err := e.limit(in)
	if err != nil {
		return nil, err
	}
	var ds []core.Diagnostic
	complete := true
	if path != "" {
		_, s, d, err := e.document(ctx, path, stringVal(in, "language"))
		if err != nil {
			return nil, err
		}
		var raw struct {
			Items []protocol.Diagnostic `json:"items"`
		}
		callCtx, cancel := e.callContext(ctx)
		pullErr := s.Request(callCtx, "textDocument/diagnostic", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: d.URI}, "previousResultId": nil}, &raw)
		cancel()
		diagnosticPath := relativeMust(e, d.Path)
		if pullErr == nil {
			ds = e.diagnostics(diagnosticPath, raw.Items, s.Capabilities().PositionEncoding)
		} else {
			var protocolErr *transport.ProtocolError
			unsupported := errors.As(pullErr, &protocolErr) && protocolErr.Code == -32601
			// Some servers (including gopls versions in the real-LSP suite)
			// implement pull diagnostics without advertising diagnosticProvider.
			// Probe first; when an unadvertised server rejects the method, fall
			// back to its publishDiagnostics cache. Advertised pull failures remain
			// real errors and must not be hidden.
			if s.Capabilities().Diagnostics && !unsupported {
				return nil, pullErr
			}
			if e.DiagnosticsWait > 0 {
				timer := time.NewTimer(e.DiagnosticsWait)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil, ctx.Err()
				case <-timer.C:
				}
			}
			ds = e.diagnostics(diagnosticPath, s.Diagnostics(d.URI), s.Capabilities().PositionEncoding)
		}
	} else {
		complete = false
	}
	ds = filterDiagnostics(ds, in)
	tr := len(ds) > limit
	if tr {
		ds = ds[:limit]
	}
	if view == "lines" || view == "source" {
		if err := e.populateDiagnosticSources(ctx, ds, view, maxLines, sourceLimit); err != nil {
			return nil, err
		}
	}
	return map[string]any{"diagnostics": ds, "meta": core.Meta{Complete: complete, Truncated: tr}}, nil
}
