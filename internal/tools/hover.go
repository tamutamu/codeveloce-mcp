package tools

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/tamutamu/simple-lsp-mcp/internal/lsp/protocol"
)

const hoverMaxBytes = 64 << 10

func hoverText(raw json.RawMessage) (text, kind string) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return "", ""
	}
	switch trimmed[0] {
	case 'n': // null
		return "", ""
	case '[':
		var xs []json.RawMessage
		if json.Unmarshal(trimmed, &xs) != nil {
			return "", ""
		}
		parts := make([]string, 0, len(xs))
		for _, x := range xs {
			if s := markedString(x); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, "\n\n"), "markdown"
	case '"':
		var s string
		if json.Unmarshal(trimmed, &s) != nil {
			return "", ""
		}
		return s, "markdown"
	case '{':
		var m struct {
			Kind     string `json:"kind"`
			Language string `json:"language"`
			Value    string `json:"value"`
		}
		if json.Unmarshal(trimmed, &m) != nil {
			return "", ""
		}
		if m.Kind != "" {
			return m.Value, m.Kind
		}
		return markedString(trimmed), "markdown"
	}
	return "", ""
}

// markedString renders one MarkedString element, or a bare string, as markdown.
func markedString(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if json.Unmarshal(trimmed, &s) == nil {
			return s
		}
		return ""
	}
	var m protocol.MarkedString
	if json.Unmarshal(trimmed, &m) != nil {
		return ""
	}
	if m.Language == "" {
		return m.Value
	}
	return "```" + m.Language + "\n" + m.Value + "\n```"
}

// isNullJSON reports whether an LSP result was absent or explicitly null.
// A JSON-RPC "result": null response reaches here as the four literal
// bytes "null", not as an empty slice, so both must be checked.
func isNullJSON(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || string(trimmed) == "null"
}
