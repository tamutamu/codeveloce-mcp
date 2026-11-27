package tools

import (
	"context"
	"encoding/json"
	"time"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
	"github.com/tamutamu/simple-lsp-mcp/internal/document"
	"github.com/tamutamu/simple-lsp-mcp/internal/language"
	"github.com/tamutamu/simple-lsp-mcp/internal/lsp/protocol"
	"github.com/tamutamu/simple-lsp-mcp/internal/lsp/session"
)

type codeActionRequestResult struct {
	Profile  language.Profile
	Session  *session.Session
	Document document.Document
	Actions  []json.RawMessage
}

func (e *Engine) codeActions(ctx context.Context, in map[string]any) (codeActionRequestResult, error) {
	path := stringVal(in, "path")
	if path == "" {
		return codeActionRequestResult{}, core.NewError(core.InvalidArgument, "path is required")
	}
	p, s, d, err := e.document(ctx, path, stringVal(in, "language"))
	if err != nil {
		return codeActionRequestResult{}, err
	}
	caps := s.Capabilities()
	if !caps.CodeAction {
		return codeActionRequestResult{}, e.unsupported(p, "textDocument/codeAction")
	}
	line, column := intVal(in, "line"), intVal(in, "column")
	if line < 1 || column < 1 {
		return codeActionRequestResult{}, core.NewError(core.InvalidArgument, "line and column are required and one-based")
	}
	endLine, endColumn := intVal(in, "end_line"), intVal(in, "end_column")
	if endLine == 0 {
		endLine = line
	}
	if endColumn == 0 {
		endColumn = column
	}
	start, err := document.ToLSP(d.Text, core.Position{Line: line, Column: column}, caps.PositionEncoding)
	if err != nil {
		return codeActionRequestResult{}, err
	}
	end, err := document.ToLSP(d.Text, core.Position{Line: endLine, Column: endColumn}, caps.PositionEncoding)
	if err != nil {
		return codeActionRequestResult{}, err
	}
	diagnostics := s.Diagnostics(d.URI)
	if caps.Diagnostics {
		var report struct {
			Items []protocol.Diagnostic `json:"items"`
		}
		callCtx, cancel := e.callContext(ctx)
		diagnosticErr := s.Request(callCtx, "textDocument/diagnostic", map[string]any{
			"textDocument":     protocol.TextDocumentIdentifier{URI: d.URI},
			"previousResultId": nil,
		}, &report)
		cancel()
		if diagnosticErr == nil {
			diagnostics = report.Items
		}
	} else if len(diagnostics) == 0 && e.DiagnosticsWait > 0 && !boolValDefault(in, "diagnostics_ready", false) {
		timer := time.NewTimer(e.DiagnosticsWait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return codeActionRequestResult{}, ctx.Err()
		case <-timer.C:
			diagnostics = s.Diagnostics(d.URI)
		}
	}
	contextValue := map[string]any{"diagnostics": diagnostics}
	var only []string
	switch kinds := in["code_action_kinds"].(type) {
	case []any:
		for _, raw := range kinds {
			if value, ok := raw.(string); ok && value != "" {
				only = append(only, value)
			}
		}
	case []string:
		for _, value := range kinds {
			if value != "" {
				only = append(only, value)
			}
		}
	}
	if len(only) > 0 {
		contextValue["only"] = only
	}
	callCtx, cancel := e.callContext(ctx)
	var actions []json.RawMessage
	err = s.Request(callCtx, "textDocument/codeAction", map[string]any{
		"textDocument": protocol.TextDocumentIdentifier{URI: d.URI},
		"range":        protocol.Range{Start: start, End: end},
		"context":      contextValue,
	}, &actions)
	cancel()
	if err != nil {
		return codeActionRequestResult{}, err
	}
	return codeActionRequestResult{Profile: p, Session: s, Document: d, Actions: actions}, nil
}

func decodeCodeAction(raw json.RawMessage) (protocol.CodeAction, bool) {
	var action protocol.CodeAction
	if json.Unmarshal(raw, &action) != nil || action.Title == "" {
		return protocol.CodeAction{}, false
	}
	// A bare Command has title+command. CodeAction uses a nested command object
	// and usually kind/edit/data/diagnostics/preferred/disabled fields.
	var probe map[string]json.RawMessage
	if json.Unmarshal(raw, &probe) != nil {
		return protocol.CodeAction{}, false
	}
	if _, bareCommand := probe["command"]; bareCommand && probe["kind"] == nil && probe["edit"] == nil && probe["data"] == nil && probe["diagnostics"] == nil && probe["isPreferred"] == nil && probe["disabled"] == nil {
		var commandString string
		if json.Unmarshal(probe["command"], &commandString) == nil && commandString != "" {
			return protocol.CodeAction{}, false
		}
	}
	return action, true
}
