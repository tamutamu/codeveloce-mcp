package mcpserver

import (
	"strings"
	"testing"
)

func TestReadableDefinitionLeadsWithCallsOnLine(t *testing.T) {
	data := map[string]any{
		"locations":  []any{map[string]any{"path": "src/hono-base.ts", "line": float64(139), "preview": "private _basePath: string = '/'"}},
		"not_called": "_basePath",
		"calls_on_line": []any{map[string]any{"name": "joinBase", "locations": []any{
			map[string]any{"path": "src/utils/url.ts", "line": float64(187), "preview": "export const mergePath = ("},
		}}},
		"meta": map[string]any{"complete": true},
	}
	text, ok := renderAgentSourceResponse("get_definition", data)
	if !ok {
		t.Fatal("not rendered")
	}
	call := strings.Index(text, "- joinBase() → src/utils/url.ts:187")
	own := strings.Index(text, "src/hono-base.ts:139")
	if call < 0 || own < 0 || call > own {
		t.Fatalf("calls on the line must come first:\n%s", text)
	}
	if strings.Contains(text, "This is the declaration the call runs") {
		t.Fatalf("the field must not be presented as the call's declaration:\n%s", text)
	}
}

func TestReadableDefinitionForAMissingNameShowsCallsOnLine(t *testing.T) {
	data := map[string]any{
		"locations":    []any{},
		"name_missing": true,
		"not_called":   "mergePath",
		"calls_on_line": []any{map[string]any{"name": "joinBase", "locations": []any{
			map[string]any{"path": "src/utils/url.ts", "line": float64(187), "preview": "export const mergePath = ("},
		}}},
		"meta": map[string]any{"complete": true},
	}
	text, ok := renderAgentSourceResponse("get_definition", data)
	if !ok || !strings.Contains(text, "mergePath is not written in this file") || !strings.Contains(text, "- joinBase() → src/utils/url.ts:187") || strings.Contains(text, "No declaration") {
		t.Fatalf("got:\n%s", text)
	}
}
