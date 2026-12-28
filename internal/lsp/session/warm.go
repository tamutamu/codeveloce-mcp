package session

import (
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/fileuri"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/transport"
)

// Pyright answers a member's references by evaluating every access spelled
// like it. Cold, `Dependant.path` on FastAPI took 6–9 s; after Pyright had
// analysed the workspace, 0.3 s. A client that pulls diagnostics gets that
// analysis only while a workspace/diagnostic request with a partial-result
// token is open. While it is, every edit makes Pyright analyse all importers
// again, in the thread that answers requests (check_errors after a FastAPI
// field rename: 11 s → 21 s). So the session opens one when the server is
// idle and closes it before it sends a change: an edit discards the analysis
// anyway (Pyright starts a new type evaluator), so stopping then loses
// nothing.

const (
	// warmMaxSourceFiles bounds the projects analysed up front: FastAPI's
	// 1239 files took 45 s of one core and 900 MB.
	warmMaxSourceFiles = 3000
	warmToken          = "codeveloce-warm"
	warmProgressToken  = "codeveloce-warm-progress"
	// warmIdle is how long the session waits after its last message before
	// it analyses the workspace again (for the next agent session).
	warmIdle = time.Minute
	// mtimeSlack covers filesystem timestamp granularity.
	mtimeSlack = 2 * time.Second
)

type warmState int

const (
	warmOff warmState = iota
	warmRunning
	warmStopped
)

// WarmWorkspace starts Pyright's analysis of the whole workspace in the
// background and keeps it warm across idle periods. It reports whether the
// analysis started; servers other than Pyright in diagnosticMode "workspace",
// and projects over warmMaxSourceFiles, are left alone.
func (s *Session) WarmWorkspace() bool {
	s.mu.Lock()
	t := s.t
	ok := s.canWarmLocked() && s.warm != warmRunning
	if ok {
		s.warm, s.warmAt, s.warmDone = warmRunning, time.Now(), false
	}
	first := ok && !s.warmLoop
	if first {
		s.warmLoop = true
	}
	s.mu.Unlock()
	if !ok {
		return false
	}
	if err := t.Send("workspace/diagnostic", map[string]any{"previousResultIds": []any{}, "partialResultToken": warmToken, "workDoneToken": warmProgressToken}); err != nil {
		s.mu.Lock()
		s.warm = warmOff
		s.mu.Unlock()
		return false
	}
	if first {
		go s.rewarmWhenIdle(t)
	}
	return true
}

// WarmDone reports whether Pyright finished the analysis WarmWorkspace
// started and no change has been sent since.
func (s *Session) WarmDone() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.warm == warmRunning && s.warmDone
}

func (s *Session) canWarmLocked() bool {
	return s.key == "python" && s.t != nil && s.crashed == nil && s.wholeWorkspace && s.pullRegistered &&
		s.sourceFiles > 0 && s.sourceFiles <= warmMaxSourceFiles
}

// rewarmWhenIdle analyses the workspace again once the session has been idle
// for warmIdle after a change stopped the analysis, until the server exits.
func (s *Session) rewarmWhenIdle(t *transport.Transport) {
	tick := time.NewTicker(warmIdle / 6)
	defer tick.Stop()
	for range tick.C {
		s.mu.RLock()
		alive := s.t == t && s.crashed == nil
		idle := s.warm == warmStopped && time.Since(s.lastActivity) >= warmIdle
		s.mu.RUnlock()
		if !alive {
			s.mu.Lock()
			s.warmLoop = false
			s.mu.Unlock()
			return
		}
		if idle {
			s.WarmWorkspace()
		}
	}
}

// stopWarmBefore closes the workspace analysis before a notification that
// changes what Pyright sees. The caller holds warmWrite, so no other change
// reaches the server before the request that stops the analysis.
func (s *Session) stopWarmBefore(t *transport.Transport, method string, params any) {
	s.mu.Lock()
	s.lastActivity = time.Now()
	stop := s.warm == warmRunning && changesContent(method, params, s.warmAt)
	if stop {
		s.warm = warmStopped
	}
	s.mu.Unlock()
	if stop {
		// Without a partial-result token Pyright stops analysing the
		// workspace; the request stays open until the next one.
		_ = t.Send("workspace/diagnostic", map[string]any{"previousResultIds": []any{}})
	}
}

// changesContent reports whether a document notification can change the
// content Pyright analysed: an edit, a watched-file event, or opening a file
// written after the analysis started (opening an unchanged file does not).
func changesContent(method string, params any, since time.Time) bool {
	switch method {
	case "textDocument/didChange", "workspace/didChangeWatchedFiles":
		return true
	case "textDocument/didOpen":
		b, err := json.Marshal(params)
		if err != nil {
			return true
		}
		var p struct {
			TextDocument struct {
				URI string `json:"uri"`
			} `json:"textDocument"`
		}
		if json.Unmarshal(b, &p) != nil {
			return true
		}
		path, ok := fileuri.ToPath(p.TextDocument.URI)
		if !ok {
			return true
		}
		// File timestamps can lag the clock (coarse filesystem time): a
		// write right after the analysis started may carry an earlier
		// mtime. Stopping for an unchanged file only costs the warm cache.
		info, err := os.Stat(path)
		return err != nil || !info.ModTime().Before(since.Add(-mtimeSlack))
	}
	return false
}

// warmProgress records the end of the analysis WarmWorkspace started.
func (s *Session) warmProgress(m transport.Message) {
	var p struct {
		Token any `json:"token"`
		Value struct {
			Kind string `json:"kind"`
		} `json:"value"`
	}
	if json.Unmarshal(m.Params, &p) != nil || p.Token != warmProgressToken || p.Value.Kind != "end" {
		return
	}
	s.mu.Lock()
	if s.warm == warmRunning {
		s.warmDone = true
	}
	s.mu.Unlock()
}

// pyrightSourceFiles reads the count from "Found 1239 source files".
func pyrightSourceFiles(message string) int {
	rest, ok := strings.CutPrefix(message, "Found ")
	if !ok {
		return 0
	}
	n := 0
	for _, r := range rest {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}
