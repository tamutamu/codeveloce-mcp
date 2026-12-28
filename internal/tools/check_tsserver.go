package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// typescript-language-server publishes diagnostics only after a debounce and
// never re-publishes an unchanged result, so check_errors had to wait for
// pushes to settle: 2–8 s for Hono's 21 files, and at most 50 files. Its
// typescript.tsserverRequest command reaches tsserver's synchronous
// diagnostics requests instead, which answer for the current text at once
// (0.04 s for 16 warm files).

type tsserverResponse struct {
	Success bool             `json:"success"`
	Message string           `json:"message"`
	Body    []tsserverDiagno `json:"body"`
}

type tsserverDiagno struct {
	Start    tsserverPos `json:"start"`
	End      tsserverPos `json:"end"`
	Text     string      `json:"text"`
	Code     int         `json:"code"`
	Category string      `json:"category"`
}

// tsserverPos is 1-based, offset in UTF-16 code units.
type tsserverPos struct {
	Line   int `json:"line"`
	Offset int `json:"offset"`
}

// tsserverDiagnostics returns the syntactic and semantic diagnostics of an
// open file, the syntactic ones first; syntax is how many those are. An error
// means the server does not offer the command; the caller then waits for
// pushes instead.
func tsserverDiagnostics(ctx context.Context, s *session.Session, full string) (out []protocol.Diagnostic, syntax int, err error) {
	for _, command := range []string{"syntacticDiagnosticsSync", "semanticDiagnosticsSync"} {
		var resp tsserverResponse
		err := s.Request(ctx, "workspace/executeCommand", map[string]any{
			"command":   "typescript.tsserverRequest",
			"arguments": []any{command, map[string]any{"file": full}},
		}, &resp)
		if err != nil {
			return nil, 0, err
		}
		if !resp.Success {
			return nil, 0, fmt.Errorf("tsserver %s: %s", command, resp.Message)
		}
		for _, d := range resp.Body {
			sev := 1
			switch d.Category {
			case "warning":
				sev = 2
			case "message":
				sev = 3
			case "suggestion":
				sev = 4
			}
			out = append(out, protocol.Diagnostic{
				Range: protocol.Range{
					Start: protocol.Position{Line: max(d.Start.Line-1, 0), Character: max(d.Start.Offset-1, 0)},
					End:   protocol.Position{Line: max(d.End.Line-1, 0), Character: max(d.End.Offset-1, 0)},
				},
				Severity: &sev,
				Code:     d.Code,
				Source:   "typescript",
				Message:  d.Text,
			})
		}
		if command == "syntacticDiagnosticsSync" {
			syntax = len(out)
		}
	}
	return out, syntax, nil
}

// outsideTSProject reports that tsserver checks full without the project's
// settings: a tsconfig.json or jsconfig.json applies to its folder and none
// includes the file, so it went into an inferred project with default options.
func (e *Engine) outsideTSProject(ctx context.Context, s *session.Session, full string) bool {
	configured := false
	for dir := filepath.Dir(full); ; dir = filepath.Dir(dir) {
		for _, name := range []string{"tsconfig.json", "jsconfig.json"} {
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				configured = true
			}
		}
		if configured || dir == e.WS.Root() || dir == filepath.Dir(dir) {
			break
		}
	}
	if !configured {
		return false
	}
	info, ok := e.tsserverProjectInfo(ctx, s, full, false)
	return ok && strings.Contains(info.ConfigFileName, "inferredProject")
}

type tsProjectInfo struct {
	ConfigFileName string   `json:"configFileName"`
	FileNames      []string `json:"fileNames"`
}

// tsserverProjectInfo asks which project tsserver put full into.
func (e *Engine) tsserverProjectInfo(ctx context.Context, s *session.Session, full string, files bool) (tsProjectInfo, bool) {
	callCtx, cancel := e.callContext(ctx)
	defer cancel()
	var resp struct {
		Success bool          `json:"success"`
		Body    tsProjectInfo `json:"body"`
	}
	err := s.Request(callCtx, "workspace/executeCommand", map[string]any{
		"command":   "typescript.tsserverRequest",
		"arguments": []any{"projectInfo", map[string]any{"file": full, "needFileNameList": files}},
	}, &resp)
	return resp.Body, err == nil && resp.Success
}

// tsserverReload makes tsserver reload its projects from disk, dropping the
// module lookups it cached as failed. Open documents keep their text.
func tsserverReload(ctx context.Context, s *session.Session) {
	var resp tsserverResponse
	_ = s.Request(ctx, "workspace/executeCommand", map[string]any{
		"command":   "typescript.tsserverRequest",
		"arguments": []any{"reloadProjects", map[string]any{}},
	}, &resp)
}
