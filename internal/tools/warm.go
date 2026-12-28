package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

const (
	// A large TypeScript product still has to be warmed. VS Code at ffd0daac
	// is about 16k JS/TS files and 232 MiB outside node_modules; the old
	// 10k-file / 128 MiB caps refused it before any language-server query.
	projectWarmMaxFiles   = 40000
	projectWarmMaxBytes   = 512 << 20
	projectWarmMaxMatches = 512
)

type warmReportKey struct{}

// warmReport collects warm-up limits hit during one read-only tool call.
type warmReport struct {
	mu    sync.Mutex
	notes []string
}

// errWarmStop ends a warm-up walk early after its limit was recorded.
var errWarmStop = errors.New("project warm-up stopped at its limit")

func isWarmStop(err error) bool { return errors.Is(err, errWarmStop) }

// WithWarmReport lets a read-only call continue past a warm-up limit. The
// returned function marks the result incomplete and names the limit, so the
// agent knows the list may miss files instead of getting no answer.
func WithWarmReport(ctx context.Context) (context.Context, func(map[string]any)) {
	report := &warmReport{}
	return context.WithValue(ctx, warmReportKey{}, report), func(out map[string]any) {
		report.mu.Lock()
		notes := append([]string(nil), report.notes...)
		report.mu.Unlock()
		if len(notes) == 0 || out == nil {
			return
		}
		meta := core.Meta{}
		switch m := out["meta"].(type) {
		case core.Meta:
			meta = m
		case *core.Meta:
			if m != nil {
				meta = *m
			}
		}
		meta.Complete = false
		meta.Warnings = append(meta.Warnings, notes...)
		out["meta"] = meta
	}
}

// warmLimit either fails closed (no report: rename and edits) or records the
// limit and stops the walk so the language server answers from what is open.
func warmLimit(ctx context.Context, limit error) error {
	report, _ := ctx.Value(warmReportKey{}).(*warmReport)
	if report == nil {
		return limit
	}
	report.mu.Lock()
	report.notes = append(report.notes, limit.Error()+"; results may miss files that were not opened")
	report.mu.Unlock()
	return errWarmStop
}

func projectWarmSupported(p language.Profile) bool {
	return p.SessionKey == "typescript-javascript" || p.SessionKey == "python" || p.SessionKey == "go"
}

// primeProjectSemantics forces project-based TypeScript servers to finish
// attaching the newly-opened candidate files before a project-wide relation or
// rename is requested. didOpen alone is asynchronous inside tsserver. A real
// call-hierarchy round trip proved to be the reliable semantic synchronization
// point; its result is discarded because the caller will make its own query.
func (e *Engine) primeProjectSemantics(ctx context.Context, p language.Profile, s *session.Session, d document.Document, pos protocol.Position) error {
	if p.SessionKey != "typescript-javascript" || !s.Capabilities().CallHierarchy {
		return nil
	}
	callCtx, cancel := e.callContext(ctx)
	var raw json.RawMessage
	err := s.Request(callCtx, "textDocument/prepareCallHierarchy", map[string]any{
		"textDocument": protocol.TextDocumentIdentifier{URI: d.URI},
		"position":     pos,
	}, &raw)
	cancel()
	if err != nil {
		return core.WithCause(core.IncompleteSearch, "project semantic warm-up could not prepare call hierarchy", err)
	}
	var items []protocol.CallHierarchyItem
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return nil
	}
	item := items[0]
	callCtx, cancel = e.callContext(ctx)
	var ignored json.RawMessage
	err = s.Request(callCtx, "callHierarchy/incomingCalls", map[string]any{"item": item}, &ignored)
	cancel()
	if err != nil {
		return core.WithCause(core.IncompleteSearch, "project semantic warm-up could not load incoming calls", err)
	}
	return nil
}

// primeKey identifies one primed document in one language-server session.
type primeKey struct {
	session *session.Session
	uri     string
}

// primeProjectOnce runs primeProjectSemantics the first time a document is
// the target of a question whose answer depends on the loaded project. It is
// per document, not per session: with prewarm priming src/compose.ts, a
// Hono find_references on src/utils/url.ts skipped its own prime and tsserver
// answered from a partly loaded project with only the test-file uses, labelled
// complete. Later questions about the same document skip the round trip.
func (e *Engine) primeProjectOnce(ctx context.Context, p language.Profile, s *session.Session, d document.Document, pos protocol.Position) error {
	key := primeKey{session: s, uri: d.URI}
	if _, done := e.primed.Load(key); done {
		return nil
	}
	if err := e.primeProjectSemantics(ctx, p, s, d, pos); err != nil {
		return err
	}
	e.primed.Store(key, struct{}{})
	return nil
}

func (e *Engine) targetWarmName(in map[string]any) string {
	if symbolPath := stringVal(in, "symbol_path"); symbolPath != "" {
		if slash := strings.LastIndex(symbolPath, "/"); slash >= 0 {
			symbolPath = symbolPath[slash+1:]
		}
		return identifierOfSegment(unescapeSegment(symbolPath))
	}
	if id := stringVal(in, "symbol_id"); id != "" {
		if record, err := e.Symbols.Get(id); err == nil {
			return record.Name
		}
	}
	return ""
}

// identifierOfSegment returns the source spelling of a symbol path segment.
// Files are scanned for this spelling, and "Partition.GetOrCreate",
// "(*Partition[K, V]).GetOrCreate" or "createUser#2" never appear in source.
func identifierOfSegment(segment string) string {
	if hash := strings.LastIndex(segment, "#"); hash > 0 {
		if _, err := strconv.Atoi(segment[hash+1:]); err == nil {
			segment = segment[:hash]
		}
	}
	if dot := strings.LastIndex(segment, "."); dot >= 0 && dot+1 < len(segment) {
		segment = segment[dot+1:]
	}
	return segment
}

// warmNameForPosition asks the LSP for the exact identifier at a position.
// A path/line/column caller has no symbol name in its arguments, but project
// servers may omit unopened files unless candidate files are synchronized.
// prepareRename is a read-only LSP request and is not used to perform an edit.
func (e *Engine) warmNameForPosition(ctx context.Context, p language.Profile, s *session.Session, d document.Document, pos protocol.Position, in map[string]any) string {
	if name := e.targetWarmName(in); name != "" {
		return name
	}
	if !projectWarmSupported(p) || !s.Capabilities().PrepareRename {
		return ""
	}
	callCtx, cancel := e.callContext(ctx)
	var raw json.RawMessage
	err := s.Request(callCtx, "textDocument/prepareRename", map[string]any{
		"textDocument": protocol.TextDocumentIdentifier{URI: d.URI},
		"position":     pos,
	}, &raw)
	cancel()
	if err != nil {
		return ""
	}
	preparation, err := renamePreparation(d.Text, raw, s.Capabilities().PositionEncoding)
	if err != nil {
		return ""
	}
	return e.renameWarmName(in, d.Text, preparation)
}

// warmProjectSymbolCandidates shows the server the same-profile source files
// containing the target spelling. Project-based servers such as tsserver and Pyright can
// otherwise omit unopened files from references, incoming calls, subtypes, or
// rename immediately after the first didOpen. The scan is bounded and fails
// closed; semantic results still come exclusively from the language server.
func (e *Engine) warmProjectSymbolCandidates(ctx context.Context, p language.Profile, s *session.Session, name string) error {
	return e.warmProjectCandidates(ctx, p, s, name, false)
}

func isProjectTestFile(rel string) bool {
	base := strings.ToLower(filepath.Base(rel))
	if strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, ".py") && (strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_test.py")) {
		return true
	}
	for _, kind := range []string{".test.", ".spec."} {
		if i := strings.LastIndex(base, kind); i > 0 {
			switch base[i+len(kind):] {
			case "ts", "tsx", "mts", "cts", "js", "jsx", "mjs", "cjs":
				return true
			}
		}
	}
	return false
}

func (e *Engine) warmProjectCandidates(ctx context.Context, p language.Profile, s *session.Session, name string, ignoreCase bool) error {
	if s.SeesWholeWorkspace() && !pyrightScoped(s.Root()) {
		return nil
	}
	candidates, err := e.projectCandidates(ctx, p, s.Root(), name, ignoreCase)
	if err != nil {
		return err
	}
	switch p.SessionKey {
	case "go":
		return e.announceGoFiles(ctx, s, name, candidates)
	case "python":
		if inScope := pyrightInclude(s.Root()); inScope != nil {
			candidates = slices.DeleteFunc(slices.Clone(candidates), func(c projectCandidate) bool { return inScope(c.path) })
		}
	}
	return e.openLimited(ctx, s, name, candidates)
}

// openLimited opens at most projectWarmMaxMatches of the candidates. Callers
// pass only the files the server would not look at by itself, so a name that
// the project spells often is not by itself a reason to stop.
func (e *Engine) openLimited(ctx context.Context, s *session.Session, name string, candidates []projectCandidate) error {
	if len(candidates) > projectWarmMaxMatches {
		limit := core.NewError(core.IncompleteSearch, fmt.Sprintf("project warm-up found more than %d files outside the project mentioning %q", projectWarmMaxMatches, name))
		if err := warmLimit(ctx, limit); !isWarmStop(err) {
			return err
		}
		candidates = candidates[:projectWarmMaxMatches]
	}
	return e.openCandidates(ctx, s, candidates)
}

// announceGoFiles tells gopls to read the files that mention the target from
// disk again, and makes it load their packages. gopls loads the module when it
// starts; what it can miss is a change made since, which no file watcher
// reports, and the notice alone does not make it load a new package. Files
// behind a build constraint are opened: that is what makes gopls build a view
// for them. Opening every candidate instead was slow, stopped at 512 and still
// missed new packages.
func (e *Engine) announceGoFiles(ctx context.Context, s *session.Session, name string, candidates []projectCandidate) error {
	var open []projectCandidate
	var changes []map[string]any
	for _, c := range candidates {
		if e.Docs.IsOpen(c.path) || goFileConstrained(c.path) {
			open = append(open, c)
		} else {
			changes = append(changes, map[string]any{"uri": document.FileURI(c.path), "type": 2})
		}
	}
	if len(changes) > 0 {
		if err := s.Notify("workspace/didChangeWatchedFiles", map[string]any{"changes": changes}); err != nil {
			return core.WithCause(core.IncompleteSearch, "project warm-up could not report changed files to gopls", err)
		}
	}
	if err := e.openLimited(ctx, s, name, open); err != nil {
		return err
	}
	if len(changes) > 0 {
		// gopls queues watched-file events until a document notification.
		// Opening a file that is already open and unchanged sends none.
		anchor := candidates[0]
		if len(open) > 0 {
			anchor = open[0]
		}
		if _, err := e.Docs.Touch(ctx, s, anchor.path, anchor.languageID); err != nil {
			return core.WithCause(core.IncompleteSearch, "project warm-up could not report changed files to gopls", err)
		}
	}
	return e.loadGoPackages(ctx, s, candidates)
}

// goPackageKey is a directory whose package one gopls has been asked about.
type goPackageKey struct {
	session *session.Session
	dir     string
}

// loadGoPackages asks gopls about one file of every candidate directory it has
// not been asked about, or that changed since: answering takes the package's
// metadata, which loads it. The answer itself is not used.
func (e *Engine) loadGoPackages(ctx context.Context, s *session.Session, candidates []projectCandidate) error {
	var ask []projectCandidate
	seen := map[string]bool{}
	for _, c := range candidates {
		dir := filepath.Dir(c.path)
		if seen[dir] {
			continue
		}
		if at, ok := e.goPackages.Load(goPackageKey{s, dir}); ok && !modifiedSince(at.(time.Time), dir, c.path) {
			continue
		}
		seen[dir] = true
		ask = append(ask, c)
	}
	sem := make(chan struct{}, goLoadParallel)
	var wg sync.WaitGroup
	for _, c := range ask {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			asked := time.Now()
			var hover any
			callCtx, cancel := e.callContext(ctx)
			defer cancel()
			err := s.Request(callCtx, "textDocument/hover", map[string]any{
				"textDocument": protocol.TextDocumentIdentifier{URI: document.FileURI(c.path)},
				"position":     packageNamePosition(c.path),
			}, &hover)
			// A file of another module has no package here; those lines are
			// reported as unchecked.
			if err == nil {
				e.goPackages.Store(goPackageKey{s, filepath.Dir(c.path)}, asked)
			}
		}()
	}
	wg.Wait()
	return ctx.Err()
}

const goLoadParallel = 8

// modifiedSince reports whether any of paths was written after t.
func modifiedSince(t time.Time, paths ...string) bool {
	for _, p := range paths {
		if info, err := os.Stat(p); err != nil || info.ModTime().After(t) {
			return true
		}
	}
	return false
}

// packageNamePosition is the position of the name in the package clause.
func packageNamePosition(path string) protocol.Position {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, parser.PackageClauseOnly)
	if err != nil || f.Name == nil {
		return protocol.Position{}
	}
	pos := fset.Position(f.Name.Pos())
	return protocol.Position{Line: pos.Line - 1, Character: pos.Column - 1}
}

// projectCandidate is a same-profile source file that mentions the target.
type projectCandidate struct{ path, rel, languageID string }

func (e *Engine) openCandidates(ctx context.Context, s *session.Session, candidates []projectCandidate) error {
	for _, candidate := range candidates {
		syncCtx, cancel := e.callContext(ctx)
		_, err := e.Docs.Sync(syncCtx, s, candidate.path, candidate.languageID)
		cancel()
		if err != nil {
			return core.WithCause(core.IncompleteSearch, "project warm-up could not open "+candidate.rel+" in the language server", err)
		}
	}
	return nil
}

// projectCandidates lists source files under a language-server root that
// contain name. It reads files only; no language server is started, so a
// search can skip a monorepo subproject that cannot contain the declaration.
func (e *Engine) projectCandidates(ctx context.Context, p language.Profile, serverRoot, name string, ignoreCase bool) ([]projectCandidate, error) {
	if name == "" || !projectWarmSupported(p) {
		return nil, nil
	}
	root, err := filepath.EvalSymlinks(filepath.Clean(serverRoot))
	if err != nil {
		return nil, core.WithCause(core.InvalidPath, "project warm-up language-server root is invalid", err)
	}
	if _, err := e.WS.Relative(root); err != nil {
		return nil, core.WithCause(core.InvalidPath, "project warm-up language-server root escapes the workspace", err)
	}
	key := fmt.Sprintf("%s\x00%s\x00%s\x00%v", p.SessionKey, root, name, ignoreCase)
	if cached, ok := e.candidateCache.Load(key); ok {
		entry := cached.(candidateEntry)
		if e.treeUnchanged(ctx, p, root, entry) {
			return entry.candidates, nil
		}
	}
	needle := []byte(name)
	if ignoreCase {
		needle = bytes.ToLower(needle)
	}
	var candidates []projectCandidate
	filesScanned, bytesScanned := 0, int64(0)
	startedAt := time.Now()
	limited := false
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return core.WithCause(core.IncompleteSearch, "project warm-up could not inspect source files", walkErr)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && e.skipSourceDir(path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(e.WS.Root(), path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		candidateProfile, err := language.FromPath(rel)
		if err != nil || candidateProfile.SessionKey != p.SessionKey {
			return nil
		}
		filesScanned++
		if filesScanned > projectWarmMaxFiles {
			return warmLimit(ctx, core.NewError(core.IncompleteSearch, fmt.Sprintf("project warm-up exceeded %d source files", projectWarmMaxFiles)))
		}
		info, err := entry.Info()
		if err != nil {
			return core.WithCause(core.IncompleteSearch, "project warm-up could not stat "+rel, err)
		}
		bytesScanned += info.Size()
		if bytesScanned > projectWarmMaxBytes {
			return warmLimit(ctx, core.NewError(core.IncompleteSearch, fmt.Sprintf("project warm-up exceeded %d MiB of source", projectWarmMaxBytes>>20)))
		}
		content, err := os.ReadFile(path)
		candidateReads.Add(1)
		if err != nil {
			return core.WithCause(core.IncompleteSearch, "project warm-up could not read "+rel, err)
		}
		if ignoreCase {
			content = bytes.ToLower(content)
		}
		if !bytes.Contains(content, needle) {
			return nil
		}
		candidates = append(candidates, projectCandidate{path: path, rel: rel, languageID: candidateProfile.LanguageID})
		return nil
	})
	if isWarmStop(err) {
		limited = true
	} else if err != nil {
		return nil, err
	}
	// A walk cut short by a limit has no complete file count to compare.
	if !limited {
		e.candidateCache.Store(key, candidateEntry{candidates: candidates, at: startedAt, files: filesScanned})
	}
	return candidates, nil
}

// candidateEntry is a cached candidate list and the tree it was read from.
type candidateEntry struct {
	candidates []projectCandidate
	at         time.Time
	files      int
}

// candidateReads counts source files read by projectCandidates (test hook).
var candidateReads atomic.Int64

// treeUnchanged stats (does not read) the same files a candidate walk would
// read. Any new, deleted or modified file invalidates the cached list.
func (e *Engine) treeUnchanged(ctx context.Context, p language.Profile, root string, cached candidateEntry) bool {
	files := 0
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && e.skipSourceDir(path) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		candidateProfile, err := language.FromPath(entry.Name())
		if err != nil || candidateProfile.SessionKey != p.SessionKey {
			return nil
		}
		files++
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(cached.at) {
			return errWarmStop
		}
		return nil
	})
	return err == nil && files == cached.files
}
