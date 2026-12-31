package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
	"github.com/tamutamu/codeveloce-mcp/internal/normalize"
)

const (
	// A pull server checks hundreds of files in seconds; a push server needs
	// each file re-sent and waited for, so it keeps the smaller bound.
	checkErrorsMaxFiles     = 1000
	checkErrorsMaxPushFiles = 50
	checkErrorsMaxOpenFiles = 300
	// checkErrorsBudget: a server answers the queued diagnostics requests
	// one after another (Pyright on FastAPI: 70 files, the 7000-line
	// routing.py among them), so the per-request timeout of 15 s expired
	// for requests that were only waiting their turn.
	checkErrorsBudget   = 2 * time.Minute
	checkErrorsParallel = 8
	// A push server (tsserver, Pyright) may publish syntax errors first and
	// semantic errors a moment later for the same version.
	diagnosticsSettle  = 400 * time.Millisecond
	diagnosticsTimeout = 20 * time.Second
	diagnosticsQuiet   = 1500 * time.Millisecond
	// diagnosticsUnchanged: no publish at all after a change means the server
	// found nothing new (typescript-language-server skips unchanged results).
	diagnosticsUnchanged = 5 * time.Second
	outlineMaxSymbols    = 400
	membersMax           = 60
)

// CheckErrors reports the language server's errors and warnings for the given
// files, or for the files git reports as changed. Every file is re-sent with
// a new version first, so a result is never a push from before the last edit.
func (e *Engine) CheckErrors(ctx context.Context, in map[string]any) (map[string]any, error) {
	// Another session's check may be showing the servers the committed
	// content of its changed files; this check reads only the real content.
	// The read lock is released before errorsBefore takes the write lock.
	e.OverlayMu.RLock()
	locked := true
	defer func() {
		if locked {
			e.OverlayMu.RUnlock()
		}
	}()
	paths := stringList(in["paths"])
	fromGit := len(paths) == 0
	if fromGit {
		changed, err := e.changedFiles(ctx)
		if err != nil {
			return nil, err
		}
		paths = changed
	}
	var checkable, skipped, missing []string
	var manifests []string
	for _, path := range paths {
		path = e.WS.Normalize(path)
		if !fromGit {
			// A path that names no file ("a.ts,b.ts" passed as one value)
			// was counted as skipped and the result read "No errors".
			if full, err := e.WS.Resolve(path); err != nil {
				missing = append(missing, path)
				continue
			} else if _, err := os.Stat(full); err != nil {
				missing = append(missing, path)
				continue
			}
		}
		if p, err := language.FromPath(path); err == nil && e.Sessions.Configured(p.SessionKey) {
			checkable = append(checkable, path)
		} else if dependencyKind(filepath.ToSlash(path)) != "" {
			manifests = append(manifests, filepath.ToSlash(path))
		} else {
			skipped = append(skipped, path)
		}
	}
	// A dependency file has no errors of its own to show: the files importing
	// what it changes do.
	var impact dependencyImpact
	if len(manifests) > 0 {
		impact = e.dependencyImpact(ctx, manifests)
		for _, rel := range manifests {
			if !slices.Contains(impact.manifests, rel) {
				skipped = append(skipped, rel)
			}
		}
	}
	// With no paths, also check the files that import the changed ones:
	// that is where an interface or signature change breaks the build.
	var dependents []string
	var unaffectedDependents []string
	uninstalled := map[string]int{} // npm package dir -> importing files not checked
	changedCount := len(checkable)
	if fromGit && len(checkable) > 0 {
		dependents = e.dependentFiles(checkable)
		root := e.WS.Root()
		changedPackages := map[string]bool{}
		pkgCache := map[string]string{}
		for _, rel := range checkable {
			if p, err := language.FromPath(rel); err == nil && p.SessionKey == "typescript-javascript" {
				changedPackages[tsPackageDir(root, path.Dir(filepath.ToSlash(rel)))] = true
			}
		}
		kept := dependents[:0]
		for _, dep := range dependents {
			p, err := language.FromPath(dep)
			if err != nil || !e.Sessions.Configured(p.SessionKey) {
				continue
			}
			if p.SessionKey == "typescript-javascript" {
				if pkg := tsUninstalledPackage(root, dep, changedPackages, pkgCache); pkg != "" {
					uninstalled[pkg]++
					continue
				}
			}
			kept = append(kept, dep)
		}
		dependents = kept
		// TypeScript importers that import nothing whose type changed are
		// not checked (check_surface.go). That compares with HEAD under the
		// write lock, so the read lock is let go meanwhile.
		if len(dependents) > 0 {
			e.OverlayMu.RUnlock()
			locked = false
			dependents, unaffectedDependents = e.narrowTSDependents(ctx, checkable, dependents)
			e.OverlayMu.RLock()
			locked = true
		}
		checkable = append(checkable, dependents...)
	}
	// Checked like edited files, whatever else imports them: every error in
	// one is listed. The committed tree cannot be shown the old dependency.
	byDependency := map[string]bool{}
	for _, rel := range impact.files {
		if i := slices.Index(dependents, rel); i >= 0 {
			dependents = slices.Delete(dependents, i, i+1)
		} else if slices.Contains(checkable, rel) {
			continue
		} else {
			checkable = append(checkable, rel)
		}
		byDependency[rel] = true
	}
	truncated := len(checkable) > checkErrorsMaxFiles
	if truncated {
		checkable = checkable[:checkErrorsMaxFiles]
	}
	type pending struct {
		rel  string
		s    *session.Session
		d    document.Document
		sent time.Time
	}
	type job = checkJob
	var waiting []pending
	var found []core.Diagnostic
	warnings := impact.warnings
	var pull, push, deleted []job
	filesDeleted := map[string]bool{} // by session key
	var buildTagged []string
	taggedDependents := 0
	isDependentFile := make(map[string]bool, len(dependents))
	for _, dep := range dependents {
		isDependentFile[dep] = true
	}
	jobs := map[string]checkJob{}
	unavailable := map[string]string{} // session key -> why its server did not start
	unchecked := map[string]int{}
	uncheckedFiles := map[string]bool{}
	for _, rel := range checkable {
		p, err := language.FromPath(rel)
		if err != nil {
			continue
		}
		// One language whose server cannot start (not installed) must not
		// fail the check of the others: its files are named as unchecked.
		if unavailable[p.SessionKey] != "" {
			unchecked[p.SessionKey]++
			uncheckedFiles[rel] = true
			continue
		}
		s, err := e.Sessions.ForPath(p.SessionKey, rel)
		if err == nil {
			err = s.Ensure(ctx)
		}
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			unavailable[p.SessionKey] = err.Error()
			unchecked[p.SessionKey]++
			uncheckedFiles[rel] = true
			continue
		}
		full, err := e.WS.Resolve(rel)
		if err != nil && fromGit && filepath.IsLocal(rel) {
			if _, statErr := os.Lstat(filepath.Join(e.WS.Root(), rel)); os.IsNotExist(statErr) {
				// Deleted by the change: nothing to check in it, but the
				// baseline must see it as it was, or its importers' errors
				// all look new (not for TypeScript: see tsDeleted).
				filesDeleted[p.SessionKey] = true
				if !tsDeleted(filepath.Join(e.WS.Root(), rel), p.SessionKey) {
					deleted = append(deleted, job{rel: rel, full: filepath.Join(e.WS.Root(), rel), languageID: p.LanguageID, key: p.SessionKey, s: s})
				}
				continue
			}
		}
		if err != nil {
			warnings = append(warnings, rel+": "+err.Error())
			continue
		}
		if p.SessionKey == "go" {
			// gopls does not load a file behind a build tag it was not
			// configured with; its diagnostics for one are false errors
			// ("No packages found for open file", undefined names).
			if content, err := os.ReadFile(full); err == nil && goExcluded(full, content) {
				if isDependentFile[rel] {
					taggedDependents++
				} else {
					buildTagged = append(buildTagged, rel)
				}
				continue
			}
		}
		j := job{rel: rel, full: full, languageID: p.LanguageID, key: p.SessionKey, s: s}
		jobs[rel] = j
		if s.Capabilities().Diagnostics {
			pull = append(pull, j)
		} else {
			push = append(push, j)
		}
	}
	// Pull servers (gopls) answer for the current text. A file this store has
	// open is answered from the store's copy, so that copy is synced first; any
	// other file is read from disk by the server and needs no didOpen at all.
	// Opening hundreds of files one by one made gopls build a new snapshot per
	// file (60 s for 467 Hugo files; unopened, the same check takes seconds).
	type synced struct {
		job
		uri string
	}
	var ready []synced
	opened := 0
	for _, j := range pull {
		if j.s.Capabilities().DiagnosticsOpenOnly {
			// Pyright answers only for open documents. Opening is cheap
			// for it (no snapshot per file), but each one stays in memory.
			if opened++; opened > checkErrorsMaxOpenFiles {
				truncated = true
				uncheckedFiles[j.rel] = true
				continue
			}
			d, err := e.Docs.Sync(ctx, j.s, j.full, j.languageID)
			if err != nil {
				warnings = append(warnings, j.rel+": "+err.Error())
				continue
			}
			ready = append(ready, synced{j, d.URI})
			continue
		}
		if !e.Docs.IsOpen(j.full) {
			ready = append(ready, synced{j, document.FileURI(j.full)})
			continue
		}
		d, err := e.Docs.Sync(ctx, j.s, j.full, j.languageID)
		if err != nil {
			push = append(push, j)
			continue
		}
		ready = append(ready, synced{j, d.URI})
	}
	// No file watcher tells the server about edits the agent made with its own
	// tools, so the files read from disk are announced as changed, in one
	// notification per server: one new snapshot instead of one per file.
	changes := map[*session.Session][]map[string]any{}
	anchors := map[*session.Session]synced{}
	for _, j := range ready {
		if j.key == "go" {
			if _, ok := anchors[j.s]; !ok || e.Docs.IsOpen(j.full) {
				anchors[j.s] = j
			}
		}
		if !e.Docs.IsOpen(j.full) {
			changes[j.s] = append(changes[j.s], map[string]any{"uri": j.uri, "type": 2})
		}
	}
	// gopls reads a changed go.mod when told, like any file.
	for _, rel := range impact.goMods {
		for _, j := range anchors {
			if full, err := e.WS.Resolve(rel); err == nil && !slices.ContainsFunc(changes[j.s], func(c map[string]any) bool { return c["uri"] == document.FileURI(full) }) {
				changes[j.s] = append(changes[j.s], map[string]any{"uri": document.FileURI(full), "type": 2})
			}
		}
	}
	for s, list := range changes {
		if err := s.Notify("workspace/didChangeWatchedFiles", map[string]any{"changes": list}); err != nil {
			return nil, err
		}
		// gopls 0.25 queues watched-file events. A document notification
		// drains the queue before the next pull. Reuse one open file where
		// possible so a large change still needs only one such notification.
		if j, ok := anchors[s]; ok {
			if _, err := e.Docs.Touch(ctx, s, j.full, j.languageID); err != nil {
				return nil, err
			}
		}
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, checkErrorsParallel)
	for _, j := range ready {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			var report struct {
				Kind  string                `json:"kind"`
				Items []protocol.Diagnostic `json:"items"`
			}
			callCtx, cancel := e.checkContext(ctx)
			err := j.s.Request(callCtx, "textDocument/diagnostic", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: j.uri}, "previousResultId": nil}, &report)
			cancel()
			mu.Lock()
			defer mu.Unlock()
			if err == nil && report.Kind == "unchanged" {
				// No previousResultId was sent, so "unchanged" carries no
				// items to fall back on: the file's state is unknown.
				err = fmt.Errorf("the language server returned no diagnostics")
			}
			if err != nil && j.s.Capabilities().DiagnosticsOpenOnly {
				// This server does not push while it offers pull.
				warnings = append(warnings, j.rel+": "+err.Error())
				return
			}
			if err != nil {
				push = append(push, j.job)
				return
			}
			found = append(found, e.diagnostics(j.rel, report.Items, j.s.Capabilities().PositionEncoding)...)
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// TypeScript: ask tsserver directly instead of waiting for pushes. The
	// files are synced first so tsserver answers for the text on disk.
	var tsJobs, rest []job
	for _, j := range push {
		if j.key == "typescript-javascript" {
			tsJobs = append(tsJobs, j)
		} else {
			rest = append(rest, j)
		}
	}
	push = rest
	var tsReady []job
	syntaxErrors := map[string]bool{} // diagnosticKey of the syntactic ones
	for _, j := range tsJobs {
		if _, err := e.Docs.Sync(ctx, j.s, j.full, j.languageID); err != nil {
			warnings = append(warnings, j.rel+": "+err.Error())
			continue
		}
		tsReady = append(tsReady, j)
	}
	// A file deleted while this store had it open came back: tsserver keeps
	// its importers' "Cannot find module" until its watcher fires, which a
	// check right after `git restore` raced (TestRealReviewChanges failed
	// 1 run in 5). Reloading the project drops the cached lookups.
	reloaded := map[*session.Session]bool{}
	for _, j := range tsReady {
		stale := false
		if impact.npmState != "" {
			last, ok := e.npmReloaded.Swap(j.s, impact.npmState)
			stale = !ok || last != impact.npmState
		}
		if reappeared := e.Docs.TakeReappeared(j.s); !reloaded[j.s] && (reappeared || stale) {
			reloaded[j.s] = true
			tsserverReload(ctx, j.s)
		}
	}
	for _, j := range tsReady {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			callCtx, cancel := e.checkContext(ctx)
			items, syntax, err := tsserverDiagnostics(callCtx, j.s, j.full)
			cancel()
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				push = append(push, j)
				return
			}
			converted := e.diagnostics(j.rel, items, j.s.Capabilities().PositionEncoding)
			for _, d := range converted[:min(syntax, len(converted))] {
				syntaxErrors[diagnosticKey(d)] = true
			}
			found = append(found, converted...)
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(push) > checkErrorsMaxPushFiles {
		for _, j := range push[checkErrorsMaxPushFiles:] {
			uncheckedFiles[j.rel] = true
		}
		push = push[:checkErrorsMaxPushFiles]
		truncated = true
	}
	for _, j := range push {
		sent := time.Now()
		d, err := e.Docs.Touch(ctx, j.s, j.full, j.languageID)
		if err != nil {
			return nil, err
		}
		waiting = append(waiting, pending{rel: j.rel, s: j.s, d: d, sent: sent})
	}
	deadline := time.Now().Add(max(diagnosticsTimeout, e.DiagnosticsWait))
	for len(waiting) > 0 {
		var still []pending
		for _, w := range waiting {
			if pub, ready := diagnosticsReady(w.s, w.d, w.sent); ready {
				found = append(found, e.diagnostics(w.rel, pub.Diagnostics, w.s.Capabilities().PositionEncoding)...)
				continue
			}
			still = append(still, w)
		}
		waiting = still
		if len(waiting) == 0 {
			break
		}
		if time.Now().After(deadline) {
			for _, w := range waiting {
				pub, ok := w.s.PublishedDiagnostics(w.d.URI)
				warnings = append(warnings, fmt.Sprintf("%s: the language server sent no diagnostics within %s (expected version %d, last published version %d, published=%v)",
					w.rel, diagnosticsTimeout, w.d.Version, pub.Version, ok))
			}
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	// Importing files are checked for what the change broke, i.e. errors;
	// their warnings predate the change and only cost tokens.
	isDependent := make(map[string]bool, len(dependents))
	for _, dep := range dependents {
		isDependent[dep] = true
	}
	// Errors in importing files that the server also reports for the
	// committed content of the changed files were there before the change.
	preexisting := 0
	var before map[string]bool
	var errorsBefore map[string]int
	if fromGit {
		var changedJobs, suspects, changedWithErrors []checkJob
		seen := map[string]bool{}
		for _, d := range found {
			j, ok := jobs[d.Path]
			if !ok || d.Severity != "error" || seen[d.Path] {
				continue
			}
			seen[d.Path] = true
			if byDependency[d.Path] {
				continue
			}
			if filesDeleted[j.key] && j.key != "go" && isDependent[d.Path] {
				// Only gopls resolves an import to a file that is no longer
				// on disk: with the others, an import that a move or a
				// deletion broke would pass for an error from before.
				continue
			}
			if isDependent[d.Path] {
				suspects = append(suspects, j)
			} else {
				changedWithErrors = append(changedWithErrors, j)
			}
		}
		for rel, j := range jobs {
			if !isDependent[rel] && !byDependency[rel] {
				changedJobs = append(changedJobs, j)
			}
		}
		changedJobs = append(changedJobs, deleted...)
		if len(suspects)+len(changedWithErrors) > 0 {
			e.OverlayMu.RUnlock()
			locked = false
			before, errorsBefore, _ = e.errorsBefore(ctx, changedJobs, suspects, changedWithErrors)
		}
	}
	var kept []core.Diagnostic
	omitted := 0
	for _, d := range found {
		switch {
		case d.Severity == "error" && isDependent[d.Path] && before[diagnosticKey(d)]:
			preexisting++
		case d.Severity == "error":
			kept = append(kept, d)
		case d.Severity == "warning" && (isDependent[d.Path] || byDependency[d.Path]):
			omitted++
		case d.Severity == "warning":
			kept = append(kept, d)
		}
	}
	// A file no tsconfig.json includes was checked with default settings: its
	// type errors may not exist in the project's own build, so they are listed
	// apart and are not counted as errors the change caused.
	var outside []core.Diagnostic
	outsideFile := map[string]bool{}
	for _, j := range tsReady {
		if slices.ContainsFunc(kept, func(d core.Diagnostic) bool { return d.Path == j.rel && !syntaxErrors[diagnosticKey(d)] }) && e.outsideTSProject(ctx, j.s, j.full) {
			outsideFile[j.rel] = true
			delete(errorsBefore, j.rel)
		}
	}
	kept = slices.DeleteFunc(kept, func(d core.Diagnostic) bool {
		apart := outsideFile[d.Path] && !syntaxErrors[diagnosticKey(d)]
		if apart {
			outside = append(outside, d)
		}
		return apart
	})
	for _, d := range impact.removed {
		if !slices.ContainsFunc(kept, func(k core.Diagnostic) bool { return k.Path == d.Path && k.Range.Start.Line == d.Range.Start.Line }) {
			kept = append(kept, d)
		}
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if kept[i].Path != kept[j].Path {
			return kept[i].Path < kept[j].Path
		}
		return kept[i].Range.Start.Line < kept[j].Range.Start.Line
	})
	if truncated {
		warnings = append(warnings, "not every file was checked: the list was longer than the limit")
	}
	if len(uncheckedFiles) > 0 {
		checkable = slices.DeleteFunc(checkable, func(rel string) bool { return uncheckedFiles[rel] })
	}
	checkedDependents := 0
	for _, rel := range checkable {
		if isDependent[rel] {
			checkedDependents++
		}
	}
	for _, key := range slices.Sorted(maps.Keys(unavailable)) {
		warnings = append(warnings, fmt.Sprintf("%d %s file(s) not checked: %s", unchecked[key], key, unavailable[key]))
	}
	if len(missing) > 0 {
		warnings = append(warnings, "no such file: "+strings.Join(missing, ", ")+" (pass each path as its own list item)")
	}
	return map[string]any{
		"files":                   checkable,
		"skipped":                 skipped,
		"build_tagged":            buildTagged,
		"build_tagged_dependents": taggedDependents,
		"from_git":                fromGit,
		"dependents":              checkedDependents,
		"diagnostics":             kept,
		"outside_project":         outside,
		"meta":                    core.Meta{Complete: len(warnings) == 0, Truncated: truncated, Warnings: warnings},
		"files_checked":           len(checkable),
		"changed":                 changedCount,
		"warnings_omitted":        omitted,
		"uninstalled_dependents":  uninstalled,
		"unaffected_dependents":   len(unaffectedDependents),
		"unaffected_files":        unaffectedDependents,
		"preexisting_errors":      preexisting,
		"errors_before":           errorsBefore,
		"dependency_changes":      impact.changes,
		"dependency_files":        slices.Sorted(maps.Keys(byDependency)),
	}, nil
}

// checkContext bounds one diagnostics request of a check_errors batch.
func (e *Engine) checkContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, max(e.Timeout, checkErrorsBudget))
}

// diagnosticsReady reports whether the last push for d describes its current
// text. Versioned push: it must carry the version just sent. Unversioned push
// (tsserver): a push after the re-send that has settled, or, once the server
// stayed quiet, the last push after the last content change, because
// tsserver does not re-publish an unchanged result.
func diagnosticsReady(s *session.Session, d document.Document, sent time.Time) (session.Published, bool) {
	pub, ok := s.PublishedDiagnostics(d.URI)
	if !ok {
		return pub, false
	}
	fresh := pub.Version == int(d.Version) || (pub.Version < 0 && pub.At.After(sent))
	if fresh {
		return pub, time.Since(pub.At) >= diagnosticsSettle
	}
	if pub.Version >= 0 {
		return pub, false
	}
	if time.Since(sent) >= diagnosticsQuiet && pub.At.After(d.ContentAt) {
		return pub, true
	}
	// An unversioned server republishes only documents whose diagnostics
	// changed. Once it has published for other documents after this change
	// and gone quiet, or stayed silent for diagnosticsUnchanged, the last
	// published diagnostics still hold.
	last := s.LastPublish()
	if last.After(sent) && time.Since(last) >= diagnosticsQuiet {
		return pub, true
	}
	return pub, time.Since(sent) >= diagnosticsUnchanged && !last.After(sent)
}

// freshDiagnostics re-sends one document and waits for its diagnostics, so a
// quick-fix request sees the errors of the current text.
func (e *Engine) freshDiagnostics(ctx context.Context, s *session.Session, path, languageID string) error {
	sent := time.Now()
	d, err := e.Docs.Touch(ctx, s, path, languageID)
	if err != nil || s.Capabilities().Diagnostics {
		return err
	}
	deadline := time.Now().Add(diagnosticsTimeout)
	for {
		if _, ready := diagnosticsReady(s, d, sent); ready || time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// changedFiles lists modified, staged and untracked files git reports.
func (e *Engine) changedFiles(ctx context.Context) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, args := range [][]string{{"diff", "--name-only", "--no-renames", "--relative", "-z", "HEAD"}, {"ls-files", "--others", "--exclude-standard", "-z"}} {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", e.WS.Root()}, args...)...)
		b, err := cmd.Output()
		if err != nil {
			return nil, core.NewError(core.InvalidArgument, "git could not list changed files; pass paths")
		}
		for _, line := range strings.Split(string(b), "\x00") {
			if line != "" && !seen[line] && !(args[0] == "ls-files" && isOwnReport(filepath.Join(e.WS.Root(), line))) {
				seen[line] = true
				out = append(out, line)
			}
		}
	}
	return out, nil
}

// isOwnReport tells whether an untracked file is a page visualize_code or
// visualize_changes wrote. It is output, not a change to check.
func isOwnReport(path string) bool {
	if !strings.EqualFold(filepath.Ext(path), ".html") {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	head := make([]byte, 2048)
	n, _ := io.ReadFull(f, head)
	return strings.Contains(string(head[:n]), "· codeveloce</title>")
}

// DescribeSymbol returns the language server's signature, type and
// documentation for a name, plus the members of its type.
func (e *Engine) DescribeSymbol(ctx context.Context, in map[string]any) (map[string]any, error) {
	p, s, d, pos, err := e.target(ctx, in)
	if err != nil {
		return nil, err
	}
	if !capable(s.Capabilities(), "hover") {
		return nil, e.unsupported(p, "textDocument/hover")
	}
	var raw json.RawMessage
	callCtx, cancel := e.callContext(ctx)
	err = s.Request(callCtx, "textDocument/hover", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: d.URI}, "position": pos}, &raw)
	cancel()
	if err != nil {
		return nil, err
	}
	out := map[string]any{"path": relativeMust(e, d.Path), "name": stringVal(in, "name"), "line": intVal(in, "line")}
	if !isNullJSON(raw) {
		var h protocol.Hover
		if json.Unmarshal(raw, &h) == nil {
			text, _ := hoverText(h.Contents)
			if len(text) > hoverMaxBytes {
				text = text[:hoverMaxBytes]
			}
			out["hover"] = text
		}
	}
	if typ, members := e.typeMembers(ctx, s, d, pos); len(members) > 0 {
		out["type"] = typ
		out["members"] = members
	}
	return map[string]any{"symbol": out, "meta": core.Meta{Complete: true}}, nil
}

// typeMembers finds the declaration of the symbol's type (typeDefinition,
// else its own definition) and lists that declaration's children.
func (e *Engine) typeMembers(ctx context.Context, s *session.Session, d document.Document, pos protocol.Position) (map[string]any, []map[string]any) {
	for _, method := range []string{"textDocument/typeDefinition", "textDocument/definition"} {
		capName := "typeDefinition"
		if method == "textDocument/definition" {
			capName = "definition"
		}
		if !capable(s.Capabilities(), capName) {
			continue
		}
		locs, err := e.locationsAt(ctx, nil, s, d.URI, pos, method, nil)
		if err != nil || len(locs) == 0 {
			continue
		}
		loc := locs[0]
		profile, err := language.FromPath(loc.Path)
		if err != nil {
			continue
		}
		full, err := e.WS.Resolve(loc.Path)
		if err != nil {
			continue
		}
		td, err := e.Docs.Sync(ctx, s, full, profile.LanguageID)
		if err != nil {
			continue
		}
		raw, err := e.requestDocumentSymbolTree(ctx, profile, s, td)
		if err != nil {
			continue
		}
		var tree []protocol.DocumentSymbol
		if json.Unmarshal(raw, &tree) != nil {
			continue
		}
		target, err := document.ToLSP(td.Text, loc.Range.Start, s.Capabilities().PositionEncoding)
		if err != nil {
			continue
		}
		node := symbolAt(tree, target)
		if node == nil || len(node.Children) == 0 {
			continue
		}
		members := describeMembers(td.Text, node.Children)
		return map[string]any{"name": node.Name, "kind": normalize.Kind(node.Kind), "path": loc.Path, "line": node.SelectionRange.Start.Line + 1}, members
	}
	return nil, nil
}

// symbolAt returns the innermost declaration whose name range contains pos,
// or failing that the innermost declaration containing it.
func symbolAt(tree []protocol.DocumentSymbol, pos protocol.Position) *protocol.DocumentSymbol {
	for i := range tree {
		n := &tree[i]
		if !rangeContains(n.Range, pos) {
			continue
		}
		if inner := symbolAt(n.Children, pos); inner != nil {
			return inner
		}
		return n
	}
	return nil
}

// FileOutline lists a file's declarations with their lines.
func (e *Engine) FileOutline(ctx context.Context, in map[string]any) (map[string]any, error) {
	path := stringVal(in, "path")
	p, s, d, err := e.document(ctx, path, "")
	if err != nil {
		return nil, err
	}
	raw, err := e.requestDocumentSymbolTree(ctx, p, s, d)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	truncated := false
	src := bytes.Split(d.Text, []byte("\n"))
	var walk func(nodes []protocol.DocumentSymbol, depth int)
	walk = func(nodes []protocol.DocumentSymbol, depth int) {
		// tsserver returns children sorted by name; the outline is read top
		// to bottom, so it follows the file (Hono A/B: an alphabetical member
		// list sent the agent to describe_symbol and sed).
		nodes = append([]protocol.DocumentSymbol(nil), nodes...)
		sort.SliceStable(nodes, func(i, j int) bool {
			return nodes[i].SelectionRange.Start.Line < nodes[j].SelectionRange.Start.Line
		})
		for _, n := range nodes {
			kind := normalize.Kind(n.Kind)
			// Locals inside functions are noise for finding where to read.
			if depth > 0 && (kind == "variable" || kind == "constant") {
				continue
			}
			if len(rows) >= outlineMaxSymbols {
				truncated = true
				return
			}
			row := map[string]any{"name": n.Name, "kind": kind, "line": n.SelectionRange.Start.Line + 1,
				"end_line": n.Range.End.Line + 1, "depth": depth}
			if decl := declarationText(src, n.SelectionRange.Start.Line); decl != "" {
				row["declaration"] = decl
			}
			rows = append(rows, row)
			if kind != "function" && kind != "method" && kind != "constructor" {
				walk(n.Children, depth+1)
			}
		}
	}
	var tree []protocol.DocumentSymbol
	if json.Unmarshal(raw, &tree) == nil && len(tree) > 0 && tree[0].Name != "" {
		walk(tree, 0)
	} else {
		var flat []protocol.SymbolInformation
		if json.Unmarshal(raw, &flat) == nil {
			for _, f := range flat {
				if len(rows) >= outlineMaxSymbols {
					truncated = true
					break
				}
				rows = append(rows, map[string]any{"name": f.Name, "kind": normalize.Kind(f.Kind), "line": f.Location.Range.Start.Line + 1, "depth": 0})
			}
		}
	}
	lines := bytes.Count(d.Text, []byte("\n")) + 1
	return map[string]any{"path": relativeMust(e, d.Path), "file_lines": lines, "outline": rows,
		"meta": core.Meta{Complete: !truncated, Truncated: truncated}}, nil
}

// Refactor lists the language server's quick fixes and refactors at a line
// (or the file-level source actions when no line is given) and applies the
// one named by action: its number in the list or its exact title.
func (e *Engine) Refactor(ctx context.Context, in map[string]any) (map[string]any, error) {
	path := stringVal(in, "path")
	if path == "" {
		return nil, core.NewError(core.InvalidArgument, "path is required")
	}
	_, _, d, err := e.document(ctx, path, "")
	if err != nil {
		return nil, err
	}
	query := map[string]any{"path": path}
	lines := bytes.Split(d.Text, []byte("\n"))
	line := intVal(in, "line")
	if line == 0 {
		// File-level: missing imports, organize imports, fix all.
		query["line"], query["column"] = 1, 1
		query["end_line"] = len(lines)
		query["end_column"] = len([]rune(string(lines[len(lines)-1]))) + 1
		query["code_action_kinds"] = []string{"source"}
	} else {
		if line < 1 || line > len(lines) {
			return nil, core.NewError(core.InvalidArgument, "line out of range")
		}
		endLine := intVal(in, "end_line")
		if endLine < line {
			endLine = line
		}
		if endLine > len(lines) {
			endLine = len(lines)
		}
		start, end := 1, len([]rune(string(lines[endLine-1])))+1
		if name := stringVal(in, "name"); name != "" && endLine == line {
			if column, err := columnOfName(d.Text, line, name); err == nil {
				start, end = column, column+len([]rune(name))
			}
		}
		query["line"], query["column"], query["end_line"], query["end_column"] = line, start, endLine, end
	}
	if p, err := language.FromPath(d.Path); err == nil {
		if s, err := e.Sessions.ForPath(p.SessionKey, relativeMust(e, d.Path)); err == nil {
			if err := e.freshDiagnostics(ctx, s, d.Path, p.LanguageID); err != nil {
				return nil, err
			}
		}
	}
	query["diagnostics_ready"] = true
	result, err := e.codeActions(ctx, query)
	if err != nil {
		return nil, err
	}
	type option struct {
		action protocol.CodeAction
		raw    json.RawMessage
	}
	var options []option
	for _, raw := range result.Actions {
		if action, ok := decodeCodeAction(raw); ok {
			if action.Disabled == nil {
				options = append(options, option{action: action, raw: raw})
			}
			continue
		}
		var command protocol.Command
		if json.Unmarshal(raw, &command) == nil && command.Command != "" {
			options = append(options, option{action: protocol.CodeAction{Title: command.Title, Command: &command}, raw: raw})
		}
	}
	actionsOnly := make([]protocol.CodeAction, len(options))
	for i, o := range options {
		actionsOnly[i] = o.action
	}
	ambiguous := ambiguousImports(actionsOnly)
	choice := stringVal(in, "action")
	if choice == "" {
		listed := make([]map[string]any, 0, len(options))
		for i, o := range options {
			row := map[string]any{"number": i + 1, "title": o.action.Title, "kind": o.action.Kind}
			if name := missingName(o.action); name != "" && importModule(o.action.Title) != "" {
				row["for"] = name
			}
			listed = append(listed, row)
		}
		out := map[string]any{"path": relativeMust(e, d.Path), "line": line, "actions": listed, "applied": false, "meta": core.Meta{Complete: true}}
		if len(ambiguous) > 0 {
			out["ambiguous_imports"] = ambiguous
		}
		return out, nil
	}
	selected := -1
	for i, o := range options {
		if o.action.Title == choice {
			selected = i
			break
		}
	}
	if selected < 0 {
		if n, err := strconv.Atoi(strings.TrimSpace(choice)); err == nil && n >= 1 && n <= len(options) {
			selected = n - 1
		}
	}
	if selected < 0 {
		return nil, core.NewError(core.InvalidArgument, "no action "+strconv.Quote(choice)+" here; call refactor without action to list them")
	}
	files, edits, err := e.applyCodeAction(ctx, result.Session, options[selected].action)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"path": relativeMust(e, d.Path), "applied": true, "title": options[selected].action.Title,
		"files": files, "edit_count": edits, "meta": core.Meta{Complete: true}}
	if (strings.Contains(options[selected].action.Kind, "addMissingImports") || strings.Contains(options[selected].action.Title, "missing imports")) && len(ambiguous) > 0 {
		out["ambiguous_imports"] = ambiguous
	}
	return out, nil
}

var (
	importTitle = regexp.MustCompile(`^(?:Add|Update) import from "([^"]+)"`)
	quotedName  = regexp.MustCompile(`'([A-Za-z_$][A-Za-z0-9_$]*)'`)
)

// importModule is the module of an "Add import from "x"" quick fix.
func importModule(title string) string {
	if m := importTitle.FindStringSubmatch(title); m != nil {
		return m[1]
	}
	return ""
}

// missingName is the name a quick fix is for ("Cannot find name 'x'").
func missingName(action protocol.CodeAction) string {
	for _, d := range action.Diagnostics {
		if m := quotedName.FindStringSubmatch(d.Message); m != nil {
			return m[1]
		}
	}
	return ""
}

// ambiguousImports lists missing names that more than one module can
// provide. "Add all missing imports" silently picks one: on Hono it imported
// timingSafeEqual from node:crypto instead of the project's utils/buffer, and
// the agent spent a type-check and three more calls finding out.
func ambiguousImports(actions []protocol.CodeAction) []map[string]any {
	modules := map[string][]string{}
	var order []string
	for _, action := range actions {
		module, name := importModule(action.Title), missingName(action)
		if module == "" || name == "" {
			continue
		}
		if _, seen := modules[name]; !seen {
			order = append(order, name)
		}
		if !slices.Contains(modules[name], module) {
			modules[name] = append(modules[name], module)
		}
	}
	var out []map[string]any
	for _, name := range order {
		if len(modules[name]) > 1 {
			out = append(out, map[string]any{"name": name, "modules": modules[name]})
		}
	}
	return out
}

// applyCodeAction writes a code action: its WorkspaceEdit (resolved first if
// the server defers it), then its command, whose workspace/applyEdit requests
// are captured and written the same way.
func (e *Engine) applyCodeAction(ctx context.Context, s *session.Session, action protocol.CodeAction) ([]string, int, error) {
	if action.Edit == nil && action.Data != nil && s.Capabilities().CodeActionResolve {
		callCtx, cancel := e.callContext(ctx)
		var resolved protocol.CodeAction
		err := s.Request(callCtx, "codeAction/resolve", action, &resolved)
		cancel()
		if err != nil {
			return nil, 0, err
		}
		action = resolved
	}
	var edits []protocol.WorkspaceEdit
	if action.Edit != nil {
		edits = append(edits, *action.Edit)
	}
	if action.Command != nil {
		s.BeginEditCapture()
		callCtx, cancel := e.callContext(ctx)
		var ignored json.RawMessage
		err := s.Request(callCtx, "workspace/executeCommand", map[string]any{"command": action.Command.Command, "arguments": action.Command.Arguments}, &ignored)
		cancel()
		captured := s.EndEditCapture()
		if err != nil {
			return nil, 0, err
		}
		edits = append(edits, captured...)
	}
	if len(edits) == 0 {
		return nil, 0, core.NewError(core.MethodNotSupported, "the language server returned no edit for this action")
	}
	seen := map[string]bool{}
	var files []string
	total := 0
	for _, edit := range edits {
		plan, previews, count, err := e.workspaceEditPlan(edit, s.Capabilities().PositionEncoding)
		if err != nil {
			return nil, 0, err
		}
		if _, err := e.applyWorkspaceEditPlan(ctx, plan); err != nil {
			return nil, 0, err
		}
		total += count
		for _, preview := range previews {
			if !seen[preview.Path] {
				seen[preview.Path] = true
				files = append(files, preview.Path)
			}
		}
	}
	return files, total, nil
}

func stringList(v any) []string {
	var out []string
	switch items := v.(type) {
	case []any:
		for _, item := range items {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, items...)
	case string:
		if items != "" {
			out = append(out, items)
		}
	}
	return out
}

// describeMembers lists a type's members in source order, one entry per name.
// Overloads collapse into one entry with a count, and each entry carries its
// declaration line as written (`get url(): string`, `private errorHandler…`),
// so getters, visibility and signatures are visible without opening the file.
// In the Hono A/B the bare name list (header ×4, no getter or private mark)
// sent the agent back to reading request.ts.
func describeMembers(text []byte, children []protocol.DocumentSymbol) []map[string]any {
	lines := bytes.Split(text, []byte("\n"))
	sorted := append([]protocol.DocumentSymbol(nil), children...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return sorted[i].SelectionRange.Start.Line < sorted[j].SelectionRange.Start.Line
	})
	var members []map[string]any
	index := map[string]int{}
	for _, child := range sorted {
		if at, seen := index[child.Name]; seen {
			members[at]["overloads"] = members[at]["overloads"].(int) + 1
			continue
		}
		if len(members) >= membersMax {
			break
		}
		line := child.SelectionRange.Start.Line
		member := map[string]any{"name": child.Name, "kind": normalize.Kind(child.Kind), "line": line + 1, "overloads": 1}
		if decl := declarationText(lines, line); decl != "" {
			member["declaration"] = decl
			if strings.HasPrefix(child.Name, "#") || strings.HasPrefix(decl, "private ") || strings.Contains(decl, " private ") {
				member["private"] = true
			}
		}
		index[child.Name] = len(members)
		members = append(members, member)
	}
	return members
}

// declarationText is the declaration's first source line, trimmed, without
// a trailing "{", at most 120 runes.
func declarationText(lines [][]byte, line int) string {
	if line < 0 || line >= len(lines) {
		return ""
	}
	decl := strings.TrimSpace(string(lines[line]))
	decl = strings.TrimSpace(strings.TrimSuffix(decl, "{"))
	if utf8.RuneCountInString(decl) > 120 {
		decl = string([]rune(decl)[:120]) + "…"
	}
	return decl
}
