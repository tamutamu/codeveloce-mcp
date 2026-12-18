package tools

import (
	"context"
	"fmt"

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
// open file. An error means the server does not offer the command; the caller
// then waits for pushes instead.
func tsserverDiagnostics(ctx context.Context, s *session.Session, full string) ([]protocol.Diagnostic, error) {
	var out []protocol.Diagnostic
	for _, command := range []string{"syntacticDiagnosticsSync", "semanticDiagnosticsSync"} {
		var resp tsserverResponse
		err := s.Request(ctx, "workspace/executeCommand", map[string]any{
			"command":   "typescript.tsserverRequest",
			"arguments": []any{command, map[string]any{"file": full}},
		}, &resp)
		if err != nil {
			return nil, err
		}
		if !resp.Success {
			return nil, fmt.Errorf("tsserver %s: %s", command, resp.Message)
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
	}
	return out, nil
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
