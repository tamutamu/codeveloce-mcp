package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"sync"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// check_errors also checks the files importing the changed ones, and those
// often carry errors of their own: Hono's benchmarks without installed
// dependencies, FastAPI's examples (107 errors, 21 000 characters after a
// one-line edit). The agent then spent turns ruling them out. Which errors
// the change caused is decided by asking the server again with the changed
// files showing their committed content: an error reported both times was
// there before.

const (
	baselineMaxChanged  = 40
	baselineMaxSuspects = 200
)

type checkJob struct {
	rel, full, languageID, key string
	s                          *session.Session
}

func diagnosticKey(d core.Diagnostic) string {
	return fmt.Sprintf("%s\x00%d\x00%d\x00%s", d.Path, d.Range.Start.Line, d.Range.Start.Column, d.Message)
}

// pulls reports whether the job's diagnostics can be requested for the
// current text, rather than awaited as a push.
func (j checkJob) pulls() bool {
	return j.key == "typescript-javascript" || j.s.Capabilities().Diagnostics
}

// jobDiagnostics requests the diagnostics of one file for the text the server
// currently holds.
func (e *Engine) jobDiagnostics(ctx context.Context, j checkJob) ([]core.Diagnostic, error) {
	callCtx, cancel := e.checkContext(ctx)
	defer cancel()
	encoding := j.s.Capabilities().PositionEncoding
	if j.key == "typescript-javascript" {
		items, _, err := tsserverDiagnostics(callCtx, j.s, j.full)
		if err != nil {
			return nil, err
		}
		return e.diagnostics(j.rel, items, encoding), nil
	}
	var report struct {
		Kind  string                `json:"kind"`
		Items []protocol.Diagnostic `json:"items"`
	}
	err := j.s.Request(callCtx, "textDocument/diagnostic", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: document.FileURI(j.full)}, "previousResultId": nil}, &report)
	if err != nil {
		return nil, err
	}
	if report.Kind == "unchanged" {
		return nil, fmt.Errorf("the language server returned no diagnostics")
	}
	return e.diagnostics(j.rel, report.Items, encoding), nil
}

// baseline is what the servers reported for the committed tree: for an
// importing file the keys of its errors, for a changed file their number.
// It depends only on HEAD and on files the change did not touch, so it is
// kept per HEAD commit: the second check after an edit asks only once.
type baseline struct {
	mu     sync.Mutex
	head   string
	errors map[string]map[string]bool // importing file -> error keys
	counts map[string]int             // changed file -> errors at HEAD
}

func (b *baseline) reset(head string) {
	if b.head != head || b.errors == nil {
		b.head, b.errors, b.counts = head, map[string]map[string]bool{}, map[string]int{}
	}
}

// errorsBefore returns the keys of the errors the suspects (importing files
// with errors) had before the change, and for the changed files that have
// errors now how many they had before. ok is false when that cannot be
// determined; then every error is listed, as before.
func (e *Engine) errorsBefore(ctx context.Context, changed, suspects, changedWithErrors []checkJob) (before map[string]bool, counts map[string]int, ok bool) {
	if len(changed) == 0 || len(changed) > baselineMaxChanged || len(suspects) > baselineMaxSuspects {
		return nil, nil, false
	}
	for _, j := range append(append([]checkJob{}, changed...), suspects...) {
		if !j.pulls() {
			return nil, nil, false
		}
	}
	headOut, err := exec.CommandContext(ctx, "git", "-C", e.WS.Root(), "rev-parse", e.base()).Output()
	if err != nil {
		return nil, nil, false
	}
	b := &e.baseline
	b.mu.Lock()
	defer b.mu.Unlock()
	b.reset(string(headOut))
	var ask []checkJob
	for _, j := range suspects {
		if _, known := b.errors[j.rel]; !known {
			ask = append(ask, j)
		}
	}
	var askCounts []checkJob
	for _, j := range changedWithErrors {
		if _, known := b.counts[j.rel]; !known {
			askCounts = append(askCounts, j)
		}
	}
	if len(ask)+len(askCounts) > 0 && !e.askBaseline(ctx, changed, ask, askCounts) {
		return nil, nil, false
	}
	before, counts = map[string]bool{}, map[string]int{}
	for _, j := range suspects {
		for key := range b.errors[j.rel] {
			before[key] = true
		}
	}
	for _, j := range changedWithErrors {
		if n := b.counts[j.rel]; n > 0 {
			counts[j.rel] = n
		}
	}
	return before, counts, true
}

// askBaseline shows the servers the committed content of the changed files,
// records the errors of suspects and the error counts of counted, and gives
// the servers the files' real content back. The caller holds baseline.mu.
func (e *Engine) askBaseline(ctx context.Context, changed, suspects, counted []checkJob) bool {
	committed := make([][]byte, len(changed))
	for i, j := range changed {
		// A file git does not have at HEAD did not exist: empty content
		// stands in for it, so an importer's "module not found" before the
		// change differs from what it reports now.
		out, err := exec.CommandContext(ctx, "git", "-C", e.WS.Root(), "show", e.base()+":./"+j.rel).Output()
		if err == nil {
			committed[i] = out
		}
	}
	e.OverlayMu.Lock()
	defer e.OverlayMu.Unlock()
	// Whatever happens below, the servers get the files' real content back.
	defer func() {
		for _, j := range changed {
			if _, err := os.Stat(j.full); os.IsNotExist(err) {
				_ = e.Docs.Close(j.s, j.full)
				continue
			}
			_, _ = e.Docs.Sync(context.WithoutCancel(ctx), j.s, j.full, j.languageID)
		}
	}()
	for i, j := range changed {
		if err := e.Docs.Overlay(j.s, j.full, j.languageID, committed[i]); err != nil {
			return false
		}
	}
	type answer struct {
		rel    string
		errors map[string]bool
	}
	jobs := append(append([]checkJob{}, suspects...), counted...)
	answers := make([]*answer, len(jobs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, checkErrorsParallel)
	for i, j := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ds, err := e.jobDiagnostics(ctx, j)
			if err != nil {
				return
			}
			a := &answer{rel: j.rel, errors: map[string]bool{}}
			for _, d := range ds {
				if d.Severity == "error" {
					a.errors[diagnosticKey(d)] = true
				}
			}
			answers[i] = a
		}()
	}
	wg.Wait()
	if ctx.Err() != nil {
		return false
	}
	for i, a := range answers {
		if a == nil {
			return false
		}
		if i < len(suspects) {
			e.baseline.errors[a.rel] = a.errors
		} else {
			e.baseline.counts[a.rel] = len(a.errors)
		}
	}
	return true
}

// DiagnosticsWithContent returns what the servers report for paths while they
// are shown contents (repo-relative path -> text) in place of those files on
// disk, then gives the servers the disk content back. An applied rename asks
// it for the files that have errors after the write, with the content the
// rename replaced, so errors the files already had are not reported as the
// rename's. Checking every edited file before writing cost Pyright about 4 s
// per rename on FastAPI, even when nothing was wrong afterwards. ok is false
// when that cannot be determined.
func (e *Engine) DiagnosticsWithContent(ctx context.Context, contents map[string][]byte, paths []string) ([]core.Diagnostic, bool) {
	if len(contents) == 0 || len(contents) > baselineMaxChanged {
		return nil, false
	}
	jobs := map[string]checkJob{}
	for rel := range contents {
		p, err := language.FromPath(rel)
		if err != nil {
			return nil, false
		}
		s, err := e.Sessions.ForPath(p.SessionKey, rel)
		if err != nil {
			return nil, false
		}
		full, err := e.WS.Resolve(rel)
		if err != nil {
			return nil, false
		}
		j := checkJob{rel: rel, full: full, languageID: p.LanguageID, key: p.SessionKey, s: s}
		if !j.pulls() {
			return nil, false
		}
		jobs[rel] = j
	}
	var asked []checkJob
	for _, rel := range paths {
		j, ok := jobs[rel]
		if !ok {
			return nil, false
		}
		asked = append(asked, j)
	}
	e.OverlayMu.Lock()
	defer e.OverlayMu.Unlock()
	// Whatever happens below, the servers get the files' real content back.
	defer func() {
		for _, j := range jobs {
			_, _ = e.Docs.Sync(context.WithoutCancel(ctx), j.s, j.full, j.languageID)
		}
	}()
	for rel, j := range jobs {
		if err := e.Docs.Overlay(j.s, j.full, j.languageID, contents[rel]); err != nil {
			return nil, false
		}
	}
	var (
		mu  sync.Mutex
		wg  sync.WaitGroup
		out []core.Diagnostic
		ok  = true
	)
	sem := make(chan struct{}, checkErrorsParallel)
	for _, j := range asked {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ds, err := e.jobDiagnostics(ctx, j)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				ok = false
				return
			}
			out = append(out, ds...)
		}()
	}
	wg.Wait()
	if !ok || ctx.Err() != nil {
		return nil, false
	}
	return out, true
}
