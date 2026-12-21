package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestIncomingCallLineIsTheCallSite(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "a.ts"), []byte("export class Column {\n  value() {\n    return target.value()\n  }\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{RequestTimeout: time.Second, MaxResults: 20})
	items := []any{map[string]any{
		"path":  "a.ts",
		"range": core.Range{Start: core.Position{Line: 2, Column: 3}, End: core.Position{Line: 2, Column: 8}},
		"from_ranges": []core.Range{{
			Start: core.Position{Line: 3, Column: 12},
			End:   core.Position{Line: 3, Column: 17},
		}},
	}}
	e.populateHierarchyPreviews(items)
	preview, _ := items[0].(map[string]any)["preview"].(string)
	if !strings.Contains(preview, "target.value()") {
		t.Fatalf("preview is the function banner, not the call: %q", preview)
	}
}
