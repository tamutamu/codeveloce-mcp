package session

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/fileuri"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/transport"
)

// warmSession is a Pyright session in diagnosticMode "workspace" whose
// messages to the server arrive on the returned channel.
func warmSession(t *testing.T, files int) (*Session, <-chan transport.Message) {
	t.Helper()
	pr, pw := io.Pipe()
	t.Cleanup(func() { pw.Close() })
	s := New("python", t.TempDir(), config.Server{})
	s.t = transport.New(strings.NewReader(""), pw)
	s.wholeWorkspace, s.pullRegistered, s.sourceFiles = true, true, files
	s.warmLoop = true // no idle re-warm goroutine in tests
	out := make(chan transport.Message, 16)
	go func() {
		r := bufio.NewReader(pr)
		for {
			m, err := readMessage(r)
			if err != nil {
				close(out)
				return
			}
			out <- m
		}
	}()
	return s, out
}

func next(t *testing.T, out <-chan transport.Message) transport.Message {
	t.Helper()
	select {
	case m := <-out:
		return m
	case <-time.After(2 * time.Second):
		t.Fatal("no message sent")
	}
	return transport.Message{}
}

func hasPartialToken(m transport.Message) bool {
	var p map[string]any
	_ = json.Unmarshal(m.Params, &p)
	_, ok := p["partialResultToken"]
	return ok
}

func TestWarmAnalysisStopsBeforeTheFirstChange(t *testing.T) {
	unchanged := filepath.Join(t.TempDir(), "a.py")
	if err := os.WriteFile(unchanged, []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(unchanged, old, old); err != nil {
		t.Fatal(err)
	}
	s, out := warmSession(t, 1239)
	if !s.WarmWorkspace() {
		t.Fatal("warm-up did not start")
	}
	if m := next(t, out); m.Method != "workspace/diagnostic" || m.ID == nil || !hasPartialToken(m) {
		t.Fatalf("warm-up request = %s %s", m.Method, m.Params)
	}
	if s.WarmWorkspace() {
		t.Fatal("a second warm-up started while one runs")
	}

	// Opening a file that did not change since keeps the analysis.
	open := map[string]any{"textDocument": map[string]any{"uri": fileuri.FromPath(unchanged), "languageId": "python", "version": 1, "text": "x = 1\n"}}
	if err := s.Notify("textDocument/didOpen", open); err != nil {
		t.Fatal(err)
	}
	if m := next(t, out); m.Method != "textDocument/didOpen" {
		t.Fatalf("after didOpen: %s", m.Method)
	}
	progress, _ := json.Marshal(map[string]any{"token": warmProgressToken, "value": map[string]any{"kind": "end"}})
	s.notification(transport.Message{Method: "$/progress", Params: progress})
	if !s.WarmDone() {
		t.Fatal("the end of the analysis was not recorded")
	}

	// The first change is preceded by the request that stops the analysis.
	change := map[string]any{"textDocument": map[string]any{"uri": fileuri.FromPath(unchanged), "version": 2}, "contentChanges": []map[string]string{{"text": "x = 2\n"}}}
	if err := s.Notify("textDocument/didChange", change); err != nil {
		t.Fatal(err)
	}
	if m := next(t, out); m.Method != "workspace/diagnostic" || hasPartialToken(m) {
		t.Fatalf("before the change: %s %s", m.Method, m.Params)
	}
	if m := next(t, out); m.Method != "textDocument/didChange" {
		t.Fatalf("change: %s", m.Method)
	}
	if s.WarmDone() {
		t.Fatal("analysis still reported done after a change")
	}
	if err := s.Notify("textDocument/didChange", change); err != nil {
		t.Fatal(err)
	}
	if m := next(t, out); m.Method != "textDocument/didChange" {
		t.Fatalf("a second change sent %s first", m.Method)
	}
}

func TestWarmAnalysisStopsWhenAnEditedFileIsOpened(t *testing.T) {
	s, out := warmSession(t, 10)
	if !s.WarmWorkspace() {
		t.Fatal("warm-up did not start")
	}
	next(t, out)
	edited := filepath.Join(t.TempDir(), "b.py")
	if err := os.WriteFile(edited, []byte("y = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.Notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": fileuri.FromPath(edited)}}); err != nil {
		t.Fatal(err)
	}
	if m := next(t, out); m.Method != "workspace/diagnostic" || hasPartialToken(m) {
		t.Fatalf("before opening an edited file: %s", m.Method)
	}
}

func TestWarmAnalysisOnlyForSmallPyrightWorkspaces(t *testing.T) {
	if s, _ := warmSession(t, warmMaxSourceFiles+1); s.WarmWorkspace() {
		t.Fatal("warmed a workspace over the file limit")
	}
	s, _ := warmSession(t, 10)
	s.wholeWorkspace = false
	if s.WarmWorkspace() {
		t.Fatal("warmed Pyright in openFilesOnly mode")
	}
	g, _ := warmSession(t, 10)
	g.key = "go"
	if g.WarmWorkspace() {
		t.Fatal("warmed gopls")
	}
	if pyrightSourceFiles("Found 1239 source files") != 1239 || pyrightSourceFiles("No source files found.") != 0 {
		t.Fatal("source file count")
	}
}
