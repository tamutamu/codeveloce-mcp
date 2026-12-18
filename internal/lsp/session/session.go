package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/transport"
	"github.com/tamutamu/codeveloce-mcp/internal/managedlsp"
)

type Session struct {
	key, root string
	cfg       config.Server
	mu        sync.RWMutex
	ready     chan struct{}
	starting  bool
	cmd       *exec.Cmd
	t         *transport.Transport
	caps      protocol.Capabilities
	// pullRegistered: the server registered textDocument/diagnostic
	// dynamically (Pyright); set by the request handler, cleared per launch.
	pullRegistered bool
	// Pyright in diagnosticMode "workspace": configured is set when the
	// python.analysis section was answered, wholeWorkspace when the server
	// then logged its source-file count. Both are cleared per launch.
	configured, wholeWorkspace bool
	workspaceFound             chan struct{}
	crashed                    error
	diagnostics                map[string]Published
	lastPublish                time.Time
	capturing                  bool
	captured                   []protocol.WorkspaceEdit
	// Workspace analysis kept warm for Pyright (warm.go). sourceFiles is
	// the count Pyright logged; warmWrite orders the request that stops the
	// analysis before the change that caused it.
	sourceFiles  int
	warm         warmState
	warmAt       time.Time
	warmDone     bool
	warmLoop     bool
	lastActivity time.Time
	warmWrite    sync.Mutex
}

// Published is the last publishDiagnostics for one document. Version is -1
// when the server did not send one; At is when it arrived.
type Published struct {
	Diagnostics []protocol.Diagnostic
	Version     int
	At          time.Time
}

func New(key, root string, cfg config.Server) *Session {
	return &Session{key: key, root: root, cfg: cfg, diagnostics: map[string]Published{}}
}

// Root returns the filesystem root served by this language-server instance.
// It is used by bounded fallback discovery when workspace/symbol is unavailable
// before a server has indexed or opened a project.
func (s *Session) Root() string { return s.root }

// Launchable reports whether the server can start without a download:
// a managed server already in the cache, or a command found on PATH.
func (s *Session) Launchable() bool {
	if s.cfg.Managed {
		_, ready, missing, err := managedlsp.Status(s.key)
		return err == nil && ready && missing == ""
	}
	if s.cfg.Command == "" {
		return false
	}
	_, err := exec.LookPath(s.cfg.Command)
	return err == nil
}
func (s *Session) Ensure(ctx context.Context) error {
	s.mu.Lock()
	if s.t != nil && s.crashed == nil {
		s.mu.Unlock()
		return nil
	}
	if s.starting {
		ch := s.ready
		s.mu.Unlock()
		select {
		case <-ch:
			return s.status()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	s.starting = true
	s.ready = make(chan struct{})
	ch := s.ready
	s.mu.Unlock()
	err := s.start(ctx)
	s.mu.Lock()
	s.starting = false
	if err != nil {
		s.crashed = err
	}
	close(ch)
	s.mu.Unlock()
	return err
}
func (s *Session) start(ctx context.Context) error {
	found := make(chan struct{})
	s.mu.Lock()
	s.pullRegistered, s.configured, s.wholeWorkspace = false, false, false
	s.sourceFiles, s.warm, s.warmDone = 0, warmOff, false
	s.workspaceFound = found
	s.mu.Unlock()
	cmd, transport, err := s.launch(ctx)
	if err != nil {
		return err
	}
	s.watch(transport)

	caps, err := s.initialize(ctx, cmd, transport)
	if err != nil {
		return err
	}

	if s.key == "python" && !caps.Diagnostics {
		// Pyright registers pull diagnostics right after "initialized" and
		// then never pushes. A check that started before the registration
		// waited 20 s for a push; give the registration a moment to arrive.
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && ctx.Err() == nil {
			s.mu.RLock()
			registered := s.pullRegistered
			s.mu.RUnlock()
			if registered {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if s.wantsWholeWorkspace() {
		// Until Pyright has applied diagnosticMode "workspace" and listed the
		// source files, references cover only open files and would be
		// reported as complete. Past the wait the session falls back to
		// opening candidate files (SeesWholeWorkspace stays false).
		select {
		case <-found:
		case <-time.After(wholeWorkspaceWait):
		case <-ctx.Done():
		}
	}

	s.mu.Lock()
	s.cmd = cmd
	s.t = transport
	s.caps = caps
	s.crashed = nil
	s.mu.Unlock()
	return nil
}

func (s *Session) launch(ctx context.Context) (*exec.Cmd, *transport.Transport, error) {
	if s.cfg.Command == "" {
		return nil, nil, core.NewError(core.LanguageServerStartFailed, "language server command is empty")
	}
	command, args := s.cfg.Command, s.cfg.Args
	if s.cfg.Managed {
		var err error
		command, args, err = managedlsp.Ensure(ctx, s.key)
		if err != nil {
			return nil, nil, core.WithCause(core.LanguageServerStartFailed, "managed language server provisioning failed", err)
		}
	}
	cmd := exec.Command(command, args...)
	cmd.Dir = s.root

	// Apply custom environment variables
	if len(s.cfg.Env) > 0 {
		cmd.Env = os.Environ()
		for k, v := range s.cfg.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}

	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	if err := cmd.Start(); errors.Is(err, exec.ErrNotFound) {
		return nil, nil, core.WithCause(core.LanguageServerNotFound, "language server executable not found", err)
	} else if err != nil {
		return nil, nil, core.WithCause(core.LanguageServerStartFailed, "language server failed to start", err)
	}
	t := transport.New(out, in)
	t.OnRequest(s.serverRequest)
	t.OnNotification(s.notification)
	return cmd, t, nil
}

func (s *Session) watch(t *transport.Transport) {
	go func() {
		err := t.Run(context.Background())
		s.mu.Lock()
		if s.t == t {
			s.crashed = err
		}
		s.mu.Unlock()
	}()
}

func (s *Session) initialize(ctx context.Context, cmd *exec.Cmd, t *transport.Transport) (protocol.Capabilities, error) {
	var result struct {
		Capabilities     map[string]json.RawMessage `json:"capabilities"`
		PositionEncoding string                     `json:"positionEncoding"`
	}
	initializeTimeout := 15 * time.Second
	if s.cfg.Managed {
		initializeTimeout = 180 * time.Second
	}
	initCtx, cancel := context.WithTimeout(ctx, initializeTimeout)
	defer cancel()
	if err := t.Request(initCtx, "initialize", s.initializationParams(), &result); err != nil {
		_ = cmd.Process.Kill()
		return protocol.Capabilities{}, core.WithCause(core.LanguageServerStartFailed, "language server initialize failed", err)
	}
	if result.PositionEncoding == "" {
		result.PositionEncoding = "utf-16"
	}
	if err := t.Notify("initialized", map[string]any{}); err != nil {
		return protocol.Capabilities{}, err
	}
	settings := s.cfg.Settings
	if settings == nil {
		settings = map[string]any{}
	}
	if err := t.Notify("workspace/didChangeConfiguration", map[string]any{"settings": settings}); err != nil {
		return protocol.Capabilities{}, err
	}
	return decodeCaps(result.Capabilities, result.PositionEncoding), nil
}

func (s *Session) initializationParams() map[string]any {
	sessionRoot := s.root

	if s.key == "go" {
		// pullDiagnostics: gopls answers textDocument/diagnostic only when
		// asked to. Pulling lets check_errors read a package's errors without
		// re-sending (and so re-type-checking) every file it checks.
		initOpts := map[string]any{"symbolMatcher": "CaseInsensitive", "pullDiagnostics": true}
		for k, v := range s.cfg.InitializationOptions {
			initOpts[k] = v
		}
		return map[string]any{
			"rootUri": fileURI(sessionRoot),
			"capabilities": map[string]any{
				"workspace": map[string]any{"configuration": true},
				"textDocument": map[string]any{
					"documentSymbol": map[string]any{"hierarchicalDocumentSymbolSupport": true},
					"hover":          map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
					"diagnostic":     map[string]any{},
				},
			},
			"initializationOptions": initOpts,
		}
	}
	params := map[string]any{
		"processId":        nil,
		"clientInfo":       map[string]string{"name": "codeveloce-mcp"},
		"rootUri":          fileURI(sessionRoot),
		"workspaceFolders": []map[string]string{{"uri": fileURI(sessionRoot), "name": "workspace"}},
		"capabilities":     s.clientCapabilities(),
		"general":          map[string]any{"positionEncodings": []string{"utf-8", "utf-16", "utf-32"}},
	}
	if len(s.cfg.InitializationOptions) > 0 {
		params["initializationOptions"] = s.cfg.InitializationOptions
	}
	return params
}
func (s *Session) status() error { s.mu.RLock(); defer s.mu.RUnlock(); return s.crashed }
func (s *Session) Request(ctx context.Context, method string, params, result any) error {
	if err := s.Ensure(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	t := s.t
	s.lastActivity = time.Now()
	s.mu.Unlock()
	err := t.Request(ctx, method, params, result)
	if errors.Is(err, context.DeadlineExceeded) {
		return core.NewError(core.RequestTimeout, "language server request timed out")
	}
	return err
}
func (s *Session) Notify(method string, params any) error {
	s.mu.RLock()
	t := s.t
	s.mu.RUnlock()
	if t == nil {
		return core.NewError(core.LanguageServerStartFailed, "language server is not ready")
	}
	if s.key == "python" {
		s.warmWrite.Lock()
		defer s.warmWrite.Unlock()
		s.stopWarmBefore(t, method, params)
	}
	return t.Notify(method, params)
}
func (s *Session) Capabilities() protocol.Capabilities {
	s.mu.RLock()
	defer s.mu.RUnlock()
	caps := s.caps
	if s.pullRegistered && !caps.Diagnostics {
		caps.Diagnostics, caps.DiagnosticsOpenOnly = true, true
	}
	return caps
}
func (s *Session) Diagnostics(uri string) []protocol.Diagnostic {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]protocol.Diagnostic(nil), s.diagnostics[uri].Diagnostics...)
}

// PublishedDiagnostics returns the last push for uri with its version and
// arrival time, so a caller can tell a fresh result from one before an edit.
func (s *Session) PublishedDiagnostics(uri string) (Published, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.diagnostics[uri]
	p.Diagnostics = append([]protocol.Diagnostic(nil), p.Diagnostics...)
	return p, ok
}

// LastPublish is when the server last sent publishDiagnostics for any
// document. Servers without versioned diagnostics (typescript-language-server)
// publish only documents whose diagnostics changed, so a finished round for
// other documents is the only sign that an unchanged one is current.
func (s *Session) LastPublish() time.Time {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lastPublish
}

// BeginEditCapture accepts workspace/applyEdit requests until EndEditCapture.
// typescript-language-server runs refactors as commands that send the edit
// back to the client; the engine applies the captured edits itself, as an
// explicit write the agent asked for. Outside a capture they are refused.
func (s *Session) BeginEditCapture() {
	s.mu.Lock()
	s.capturing, s.captured = true, nil
	s.mu.Unlock()
}

// EndEditCapture stops accepting edits and returns the captured ones.
func (s *Session) EndEditCapture() []protocol.WorkspaceEdit {
	s.mu.Lock()
	defer s.mu.Unlock()
	edits := s.captured
	s.capturing, s.captured = false, nil
	return edits
}
func (s *Session) Shutdown(ctx context.Context) error {
	s.mu.RLock()
	t, cmd := s.t, s.cmd
	s.mu.RUnlock()
	if t == nil {
		return nil
	}
	_ = t.Request(ctx, "shutdown", map[string]any{}, nil)
	_ = t.Notify("exit", map[string]any{})
	if cmd != nil && cmd.Process != nil {
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		select {
		case <-done:
		case <-ctx.Done():
			_ = cmd.Process.Kill()
		}
	}
	return nil
}
func (s *Session) serverRequest(_ context.Context, m transport.Message) (any, *transport.ResponseError) {
	switch m.Method {
	case "workspace/configuration":
		var p struct {
			Items []struct {
				Section string `json:"section"`
			} `json:"items"`
		}
		if json.Unmarshal(m.Params, &p) != nil || len(p.Items) == 0 {
			return []map[string]any{{}}, nil
		}
		out := make([]map[string]any, len(p.Items))
		for i, item := range p.Items {
			out[i] = s.configSection(item.Section)
			if item.Section == "python" || item.Section == "python.analysis" {
				s.mu.Lock()
				s.configured = true
				s.mu.Unlock()
			}
		}
		return out, nil
	case "workspace/workspaceFolders":
		return []map[string]string{{"uri": fileURI(s.root), "name": "workspace"}}, nil
	case "workspace/applyEdit":
		var p struct {
			Edit protocol.WorkspaceEdit `json:"edit"`
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if !s.capturing || json.Unmarshal(m.Params, &p) != nil {
			return map[string]any{"applied": false, "failureReason": "workspace edits are applied only by explicit MCP write tools"}, nil
		}
		s.captured = append(s.captured, p.Edit)
		return map[string]any{"applied": true}, nil
	case "client/registerCapability":
		var p struct {
			Registrations []struct {
				Method string `json:"method"`
			} `json:"registrations"`
		}
		if json.Unmarshal(m.Params, &p) == nil {
			for _, r := range p.Registrations {
				if r.Method == "textDocument/diagnostic" {
					s.mu.Lock()
					s.pullRegistered = true
					s.mu.Unlock()
				}
			}
		}
		return map[string]any{}, nil
	case "client/unregisterCapability", "window/workDoneProgress/create":
		return map[string]any{}, nil
	case "workspace/diagnostic/refresh", "workspace/semanticTokens/refresh", "workspace/inlayHint/refresh", "workspace/codeLens/refresh":
		// Nothing is cached here to refresh. Pyright exits when its
		// diagnostic refresh request is answered with an error.
		return nil, nil
	default:
		return nil, &transport.ResponseError{Code: -32601, Message: "method not supported"}
	}
}
func (s *Session) notification(m transport.Message) {
	if m.Method == "window/logMessage" {
		s.logMessage(m)
		return
	}
	if m.Method == "$/progress" {
		s.warmProgress(m)
		return
	}
	if m.Method != "textDocument/publishDiagnostics" {
		return
	}
	var p struct {
		URI         string                `json:"uri"`
		Version     *int                  `json:"version"`
		Diagnostics []protocol.Diagnostic `json:"diagnostics"`
	}
	if json.Unmarshal(m.Params, &p) == nil {
		version := -1
		if p.Version != nil {
			version = *p.Version
		}
		s.mu.Lock()
		s.diagnostics[p.URI] = Published{Diagnostics: p.Diagnostics, Version: version, At: time.Now()}
		s.lastPublish = time.Now()
		s.mu.Unlock()
	}
}
func fileURI(path string) string { return "file://" + path }

// clientCapabilities adds what one server needs on top of the common set.
// Pyright offers pull diagnostics only through dynamic registration; with it
// check_errors asks for each file's diagnostics instead of waiting for pushes
// to settle (and stops at 300 files instead of 50).
func (s *Session) clientCapabilities() map[string]any {
	caps := clientCapabilities()
	if s.key == "python" {
		caps["textDocument"].(map[string]any)["diagnostic"] = map[string]any{"dynamicRegistration": true}
		// Pyright then asks for python.analysis through workspace/configuration,
		// answered by configSection (diagnosticMode "workspace").
		caps["workspace"].(map[string]any)["configuration"] = true
	}
	return caps
}
func clientCapabilities() map[string]any {
	return map[string]any{
		"workspace": map[string]any{
			"workspaceFolders":       true,
			"didChangeConfiguration": map[string]any{"dynamicRegistration": false},
			"symbol":                 map[string]any{"dynamicRegistration": false},
			"diagnostics":            map[string]any{},
			"workspaceEdit": map[string]any{
				"documentChanges": true,
			},
		},
		"textDocument": map[string]any{
			"synchronization":    map[string]any{"didSave": true},
			"publishDiagnostics": map[string]any{"relatedInformation": true, "versionSupport": true},
			"documentSymbol":     map[string]any{"hierarchicalDocumentSymbolSupport": true},
			"hover":              map[string]any{"contentFormat": []string{"markdown", "plaintext"}},
			"definition":         map[string]any{"linkSupport": true},
			"references":         map[string]any{},
			"implementation":     map[string]any{"linkSupport": true},
			"typeDefinition":     map[string]any{"linkSupport": true},
			"declaration":        map[string]any{"linkSupport": true},
			"callHierarchy":      map[string]any{},
			"typeHierarchy":      map[string]any{},
			"diagnostic":         map[string]any{},
			"rename": map[string]any{
				"dynamicRegistration": false,
				"prepareSupport":      true,
			},
			"formatting":      map[string]any{"dynamicRegistration": false},
			"rangeFormatting": map[string]any{"dynamicRegistration": false},
			"codeAction": map[string]any{
				"dynamicRegistration": false,
				"resolveSupport":      map[string]any{"properties": []string{"edit"}},
			},
		},
	}
}
func decodeCaps(m map[string]json.RawMessage, encoding string) protocol.Capabilities {
	has := func(k string) bool {
		b := m[k]
		return len(b) > 0 && string(b) != "false" && string(b) != "null"
	}
	rename, prepareRename := false, false
	if raw := m["renameProvider"]; len(raw) > 0 && string(raw) != "false" && string(raw) != "null" {
		rename = true
		if string(raw) != "true" {
			var options struct {
				PrepareProvider bool `json:"prepareProvider"`
			}
			if json.Unmarshal(raw, &options) == nil {
				prepareRename = options.PrepareProvider
			}
		}
	}
	codeAction, codeActionResolve := false, false
	if raw := m["codeActionProvider"]; len(raw) > 0 && string(raw) != "false" && string(raw) != "null" {
		codeAction = true
		if string(raw) != "true" {
			var options struct {
				ResolveProvider bool `json:"resolveProvider"`
			}
			if json.Unmarshal(raw, &options) == nil {
				codeActionResolve = options.ResolveProvider
			}
		}
	}
	return protocol.Capabilities{
		PositionEncoding: encoding, WorkspaceSymbol: has("workspaceSymbolProvider"), DocumentSymbol: has("documentSymbolProvider"),
		Hover: has("hoverProvider"), Definition: has("definitionProvider"), References: has("referencesProvider"),
		Implementation: has("implementationProvider"), TypeDefinition: has("typeDefinitionProvider"), Declaration: has("declarationProvider"),
		CallHierarchy: has("callHierarchyProvider"), TypeHierarchy: has("typeHierarchyProvider"), Diagnostics: has("diagnosticProvider"),
		WorkspaceDiagnostics: has("diagnosticProvider"), Rename: rename, PrepareRename: prepareRename,
		Formatting: has("documentFormattingProvider"), RangeFormatting: has("documentRangeFormattingProvider"),
		CodeAction: codeAction, CodeActionResolve: codeActionResolve,
	}
}

type Manager struct {
	root     string
	servers  map[string][]config.Server
	mu       sync.Mutex
	sessions map[string]*Session
}

func NewManager(root string, servers map[string][]config.Server) *Manager {
	return &Manager{root: root, servers: servers, sessions: map[string]*Session{}}
}

// Configured reports whether at least one server is configured for a profile.
func (m *Manager) Configured(key string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.servers[key]) > 0
}

// ForAll returns every configured server for a language, including separate
// monorepo roots. Workspace-wide symbol lookups must not query only the
// default/first server and silently omit the other projects.
func (m *Manager) ForAll(key string) ([]*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	servers := m.servers[key]
	if len(servers) == 0 {
		return nil, core.NewError(core.UnsupportedLanguage, "no language server profile")
	}
	sessions := make([]*Session, 0, len(servers))
	for i, server := range servers {
		sessions = append(sessions, m.forServer(key, server, i))
	}
	return sessions, nil
}

func (m *Manager) ForPath(key string, targetPath string) (*Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	servers := m.servers[key]
	if len(servers) == 0 {
		return nil, core.NewError(core.UnsupportedLanguage, "no language server profile")
	}
	chosen := config.SelectServer(servers, targetPath)
	for i, server := range servers {
		if reflect.DeepEqual(server, chosen) {
			return m.forServer(key, server, i), nil
		}
	}
	return nil, core.NewError(core.InternalError, "selected server is not configured")
}

// forServer must be called with m.mu held. An index is part of the key so
// profiles with two servers under one directory never share the wrong LSP.
func (m *Manager) forServer(key string, srv config.Server, index int) *Session {
	cacheKey := fmt.Sprintf("%s:%d:%s", key, index, srv.Directory)
	if s := m.sessions[cacheKey]; s != nil {
		return s
	}
	root := m.root
	if srv.Directory != "" && srv.Directory != "." {
		if filepath.IsAbs(srv.Directory) {
			root = srv.Directory
		} else {
			root = filepath.Join(m.root, srv.Directory)
		}
	}
	s := New(key, root, srv)
	m.sessions[cacheKey] = s
	return s
}

func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	ss := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		ss = append(ss, s)
	}
	m.mu.Unlock()
	for _, s := range ss {
		_ = s.Shutdown(ctx)
	}
}

var _ io.Closer

// configSection answers one workspace/configuration item from the server's
// settings, looked up by its dotted section. Pyright defaults to
// diagnosticMode "workspace": in its default "openFilesOnly" mode references,
// call hierarchy and rename see only the files the client opened.
func (s *Session) configSection(section string) map[string]any {
	var node any = s.cfg.Settings
	if section != "" {
		for _, part := range strings.Split(section, ".") {
			m, ok := node.(map[string]any)
			if !ok {
				node = nil
				break
			}
			node = m[part]
		}
	}
	out := map[string]any{}
	if m, ok := node.(map[string]any); ok {
		for k, v := range m {
			out[k] = v
		}
	}
	if s.key != "python" {
		return out
	}
	// Pyright 1.1.413 asks for "python" and reads analysis from it; older
	// releases asked for "python.analysis".
	analysis := out
	if section == "python" {
		nested, _ := out["analysis"].(map[string]any)
		analysis = map[string]any{}
		for k, v := range nested {
			analysis[k] = v
		}
		out["analysis"] = analysis
	} else if section != "python.analysis" {
		return out
	}
	if _, set := analysis["diagnosticMode"]; !set {
		analysis["diagnosticMode"] = "workspace"
	}
	return out
}

// SeesWholeWorkspace reports whether the server answers references, call
// hierarchy and rename from every workspace file, not only the open ones.
// Pyright does in diagnosticMode "workspace", the default configSection sends.
func (s *Session) SeesWholeWorkspace() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.wholeWorkspace
}

// wholeWorkspaceWait bounds the wait for Pyright to list the workspace's
// source files after start (FastAPI, 1239 files: under a second).
const wholeWorkspaceWait = 30 * time.Second

func (s *Session) wantsWholeWorkspace() bool {
	return s.key == "python" && s.configSection("python.analysis")["diagnosticMode"] == "workspace" &&
		s.configSection("python")["analysis"].(map[string]any)["diagnosticMode"] == "workspace"
}

// pyrightFoundFiles matches Pyright's log line after it enumerated the
// workspace: "Found 1239 source files" or "No source files found."
var pyrightFoundFiles = regexp.MustCompile(`^(Found \d+ source files?|No source files found)`)

func (s *Session) logMessage(m transport.Message) {
	var p struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(m.Params, &p) != nil || !pyrightFoundFiles.MatchString(p.Message) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.configured || s.wholeWorkspace || !s.wantsWholeWorkspace() {
		return
	}
	s.sourceFiles = pyrightSourceFiles(p.Message)
	s.wholeWorkspace = true
	close(s.workspaceFound)
}
