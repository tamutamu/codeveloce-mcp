package session

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/transport"
)

func TestDecodeCapsDetectsHoverProvider(t *testing.T) {
	if !decodeCaps(map[string]json.RawMessage{"hoverProvider": json.RawMessage("true")}, "utf-16").Hover {
		t.Fatal("Hover = false, want true")
	}
	if decodeCaps(map[string]json.RawMessage{"hoverProvider": json.RawMessage("false")}, "utf-16").Hover {
		t.Fatal("Hover = true, want false")
	}
	if decodeCaps(map[string]json.RawMessage{}, "utf-16").Hover {
		t.Fatal("Hover = true, want false when absent")
	}
}

func TestDecodeCapsDetectsEditingProviders(t *testing.T) {
	caps := decodeCaps(map[string]json.RawMessage{
		"renameProvider":     json.RawMessage(`{"prepareProvider":true}`),
		"codeActionProvider": json.RawMessage(`{"resolveProvider":true}`),
	}, "utf-16")
	if !caps.Rename || !caps.PrepareRename || !caps.CodeAction || !caps.CodeActionResolve {
		t.Fatalf("editing capabilities = %#v", caps)
	}
}

func TestClientCapabilitiesAdvertisePublishDiagnostics(t *testing.T) {
	caps := clientCapabilities()
	textDocument, _ := caps["textDocument"].(map[string]any)
	publish, ok := textDocument["publishDiagnostics"].(map[string]any)
	if !ok {
		t.Fatalf("publishDiagnostics capability missing: %#v", textDocument)
	}
	if publish["relatedInformation"] != true || publish["versionSupport"] != true {
		t.Fatalf("publishDiagnostics capability = %#v", publish)
	}
}

func TestSessionStartsMCPConfiguredCommandAndArgs(t *testing.T) {
	t.Setenv("CODEVELOCE_FAKE_SERVER", "1")
	tempDir := t.TempDir()
	content := fmt.Sprintf(".:\n  go:\n    command: %q\n    args:\n      - \"-test.run=^TestFakeLanguageServer$\"\n      - \"--\"\n", os.Args[0])
	if err := os.WriteFile(filepath.Join(tempDir, config.ConfigFile), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	runtime, err := config.Load(config.Runtime{Workspace: tempDir})
	if err != nil {
		t.Fatal(err)
	}
	s := New("go", tempDir, runtime.Servers["go"][0])
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSessionPassesConfiguredEnvSettingsAndInitializationOptions(t *testing.T) {
	t.Setenv("CODEVELOCE_FAKE_SERVER", "1")
	t.Setenv("CODEVELOCE_FAKE_SERVER_ASSERT_CONFIG", "1")
	tempDir := t.TempDir()
	s := New("go", tempDir, config.Server{
		Command: os.Args[0],
		Args:    []string{"-test.run=^TestFakeLanguageServer$", "--"},
		Env:     map[string]string{"CODEVELOCE_CHILD_OPTION": "configured"},
		Settings: map[string]any{
			"analysis": map[string]any{"mode": "strict"},
		},
		InitializationOptions: map[string]any{
			"semanticTokens": true,
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestManagerRejectsUnconfiguredProfile(t *testing.T) {
	_, err := NewManager(t.TempDir(), map[string][]config.Server{}).ForPath("go", "")
	var appErr *core.AppError
	if !errors.As(err, &appErr) || appErr.Code != core.UnsupportedLanguage {
		t.Fatalf("For error = %v", err)
	}
}

func TestFakeLanguageServer(t *testing.T) {
	if os.Getenv("CODEVELOCE_FAKE_SERVER") != "1" {
		return
	}
	r := bufio.NewReader(os.Stdin)
	request, err := readMessage(r)
	if err != nil || request.Method != "initialize" || request.ID == nil {
		t.Fatalf("initialize = %#v, %v", request, err)
	}
	if os.Getenv("CODEVELOCE_FAKE_SERVER_ASSERT_CONFIG") == "1" {
		if os.Getenv("CODEVELOCE_CHILD_OPTION") != "configured" {
			t.Fatalf("configured child environment was not propagated")
		}
		var params map[string]any
		if err := json.Unmarshal(request.Params, &params); err != nil {
			t.Fatal(err)
		}
		init, _ := params["initializationOptions"].(map[string]any)
		if init["semanticTokens"] != true {
			t.Fatalf("initializationOptions = %#v", init)
		}
	}
	writeMessage(t, transport.Message{JSONRPC: "2.0", ID: request.ID, Result: json.RawMessage(`{"capabilities":{}}`)})
	if notification, err := readMessage(r); err != nil || notification.Method != "initialized" {
		t.Fatalf("initialized = %#v, %v", notification, err)
	}
	configuration, err := readMessage(r)
	if err != nil || configuration.Method != "workspace/didChangeConfiguration" {
		t.Fatalf("configuration = %#v, %v", configuration, err)
	}
	if os.Getenv("CODEVELOCE_FAKE_SERVER_ASSERT_CONFIG") == "1" {
		var params map[string]any
		if err := json.Unmarshal(configuration.Params, &params); err != nil {
			t.Fatal(err)
		}
		settings, _ := params["settings"].(map[string]any)
		analysis, _ := settings["analysis"].(map[string]any)
		if analysis["mode"] != "strict" {
			t.Fatalf("settings = %#v", settings)
		}
	}
	shutdown, err := readMessage(r)
	if err != nil || shutdown.Method != "shutdown" {
		t.Fatalf("shutdown = %#v, %v", shutdown, err)
	}
	writeMessage(t, transport.Message{JSONRPC: "2.0", ID: shutdown.ID, Result: json.RawMessage("null")})
	if exit, err := readMessage(r); err != nil || exit.Method != "exit" {
		t.Fatalf("exit = %#v, %v", exit, err)
	}
}

func readMessage(r *bufio.Reader) (transport.Message, error) {
	var length int
	if _, err := fmt.Fscanf(r, "Content-Length: %d\r\n\r\n", &length); err != nil {
		return transport.Message{}, err
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(r, body); err != nil {
		return transport.Message{}, err
	}
	var message transport.Message
	return message, json.Unmarshal(body, &message)
}

func writeMessage(t *testing.T, message transport.Message) {
	t.Helper()
	body, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintf(os.Stdout, "Content-Length: %d\r\n\r\n%s", len(body), body); err != nil {
		t.Fatal(err)
	}
}

func TestForAllIncludesEveryMonorepoServer(t *testing.T) {
	root := t.TempDir()
	manager := NewManager(root, map[string][]config.Server{"go": {
		{Command: "gopls", Directory: "apps/a"},
		{Command: "gopls", Directory: "apps/b"},
	}})
	sessions, err := manager.ForAll("go")
	if err != nil || len(sessions) != 2 || sessions[0] == sessions[1] {
		t.Fatalf("ForAll = %v, %v", sessions, err)
	}
	a, err := manager.ForPath("go", "apps/a/x.go")
	if err != nil || a != sessions[0] {
		t.Fatalf("ForPath(a) = %v, %v", a, err)
	}
	b, err := manager.ForPath("go", "apps/b/x.go")
	if err != nil || b != sessions[1] {
		t.Fatalf("ForPath(b) = %v, %v", b, err)
	}
}

// check_errors needs to tell a fresh publish from an old one: an empty list
// from before the last edit is not "no errors".
func TestPublishedDiagnosticsRecordVersionAndTime(t *testing.T) {
	s := New("typescript-javascript", t.TempDir(), config.Server{})
	before := time.Now()
	s.notification(transport.Message{Method: "textDocument/publishDiagnostics",
		Params: json.RawMessage(`{"uri":"file:///a.ts","version":3,"diagnostics":[{"message":"bad","range":{"start":{"line":0,"character":0},"end":{"line":0,"character":1}}}]}`)})
	got, ok := s.PublishedDiagnostics("file:///a.ts")
	if !ok || got.Version != 3 || len(got.Diagnostics) != 1 || got.At.Before(before) {
		t.Fatalf("published = %+v, %v", got, ok)
	}
	s.notification(transport.Message{Method: "textDocument/publishDiagnostics", Params: json.RawMessage(`{"uri":"file:///b.ts","diagnostics":[]}`)})
	if got, ok := s.PublishedDiagnostics("file:///b.ts"); !ok || got.Version != -1 {
		t.Fatalf("unversioned publish = %+v, %v", got, ok)
	}
	if _, ok := s.PublishedDiagnostics("file:///c.ts"); ok {
		t.Fatal("a file with no publish reported one")
	}
}

// Refactors in typescript-language-server run as commands; the server sends
// workspace/applyEdit back. Only inside an explicit capture are they accepted.
func TestApplyEditIsAcceptedOnlyWhileCapturing(t *testing.T) {
	s := New("typescript-javascript", t.TempDir(), config.Server{})
	edit := transport.Message{Method: "workspace/applyEdit", Params: json.RawMessage(`{"edit":{"changes":{"file:///a.ts":[]}}}`)}
	if res, _ := s.serverRequest(context.Background(), edit); res.(map[string]any)["applied"] != false {
		t.Fatalf("applyEdit outside a capture = %v", res)
	}
	s.BeginEditCapture()
	if res, _ := s.serverRequest(context.Background(), edit); res.(map[string]any)["applied"] != true {
		t.Fatalf("applyEdit inside a capture = %v", res)
	}
	if edits := s.EndEditCapture(); len(edits) != 1 || edits[0].Changes["file:///a.ts"] == nil {
		t.Fatalf("captured = %+v", edits)
	}
	if edits := s.EndEditCapture(); len(edits) != 0 {
		t.Fatal("a second end returned edits again")
	}
}

// Pyright answers references only from open files unless diagnosticMode is
// "workspace"; the session sends that unless the configuration says otherwise,
// and counts the workspace as seen once Pyright logs its file count.
func TestPythonConfigurationSeesWholeWorkspace(t *testing.T) {
	s := New("python", t.TempDir(), config.Server{Settings: map[string]any{"python": map[string]any{"pythonPath": "/venv/bin/python"}}})
	s.workspaceFound = make(chan struct{})
	ask := func(sections ...string) []map[string]any {
		items := make([]map[string]string, len(sections))
		for i, section := range sections {
			items[i] = map[string]string{"section": section}
		}
		params, _ := json.Marshal(map[string]any{"items": items})
		res, rerr := s.serverRequest(context.Background(), transport.Message{Method: "workspace/configuration", Params: params})
		if rerr != nil {
			t.Fatal(rerr)
		}
		return res.([]map[string]any)
	}
	logLine := func(text string) {
		params, _ := json.Marshal(map[string]any{"type": 3, "message": text})
		s.notification(transport.Message{Method: "window/logMessage", Params: params})
	}
	logLine("Found 1239 source files")
	if s.SeesWholeWorkspace() {
		t.Fatal("a file count logged before the configuration was answered counted")
	}
	got := ask("python", "pyright")
	analysis, _ := got[0]["analysis"].(map[string]any)
	if len(got) != 2 || got[0]["pythonPath"] != "/venv/bin/python" || analysis["diagnosticMode"] != "workspace" {
		t.Fatalf("configuration = %v", got)
	}
	if got := ask("python.analysis"); got[0]["diagnosticMode"] != "workspace" {
		t.Fatalf("python.analysis = %v", got)
	}
	logLine("Loading pyproject.toml file at /x/pyproject.toml")
	if s.SeesWholeWorkspace() {
		t.Fatal("an unrelated log line counted")
	}
	logLine("Found 1239 source files")
	if !s.SeesWholeWorkspace() {
		t.Fatal("the file count after the configuration did not count")
	}
	logLine("Found 1239 source files") // a second count must not close the channel twice

	open := New("python", t.TempDir(), config.Server{Settings: map[string]any{"python": map[string]any{"analysis": map[string]any{"diagnosticMode": "openFilesOnly"}}}})
	if open.wantsWholeWorkspace() {
		t.Fatal("a configured openFilesOnly was overridden")
	}
	if New("go", t.TempDir(), config.Server{}).wantsWholeWorkspace() {
		t.Fatal("gopls was configured for Pyright")
	}
}

// Pyright and typescript-language-server publish with vscode-uri's spelling.
func TestDiagnosticsAreFoundUnderAnotherURISpelling(t *testing.T) {
	s := New("typescript-javascript", t.TempDir(), config.Server{})
	s.notification(transport.Message{Method: "textDocument/publishDiagnostics", Params: json.RawMessage(`{"uri":"file:///p/%5Bid%5D.tsx","diagnostics":[{"message":"broken"}]}`)})
	if got := s.Diagnostics("file:///p/[id].tsx"); len(got) != 1 {
		t.Fatalf("diagnostics = %v", got)
	}
	if _, ok := s.PublishedDiagnostics("file:///p/[id].tsx"); !ok {
		t.Fatal("published diagnostics not found")
	}
}
