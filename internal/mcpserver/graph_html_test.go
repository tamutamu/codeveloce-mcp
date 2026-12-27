package mcpserver

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestGraphHTMLIncludesSafeInteractivePayload(t *testing.T) {
	graph := core.CodeGraph{
		Title: "Calls",
		Root:  "a",
		Nodes: []core.GraphNode{
			{ID: "a", Label: "Caller", Preview: "</script><script>alert(1)</script>"},
			{ID: "b", Label: "Callee"},
		},
		Edges: []core.GraphEdge{{From: "a", To: "b", Label: "calls", Sites: []string{"a.go:3:2"}}},
		Meta:  core.Meta{Complete: true},
	}
	var report bytes.Buffer
	if err := renderGraphHTML(&report, graph, []embeddedSource{{Path: "a.go", Text: "</script><script>alert(1)</script>"}}); err != nil {
		t.Fatal(err)
	}
	html := report.String()
	for _, want := range []string{"Caller", "Callee", "a.go:3:2", "Play flow", "@keyframes flow", "const graph =", "prefers-reduced-motion", "source-dialog", "View source code", "Open original file", "inline-toggle", "foreignObject", "Previous node", "Upstream &amp; downstream", "aria-expanded", "button.fold"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(html, "</script><script>alert(1)</script>") {
		t.Fatal("source could escape the script element")
	}
}

func TestImpactGraphGroupsReferencesAndKeepsPartialStatus(t *testing.T) {
	out := impactGraph("api.go", "Target", map[string]any{
		"locations": []core.Location{
			{Path: "use.go", Range: core.Range{Start: core.Position{Line: 2, Column: 1}}},
			{Path: "use.go", Range: core.Range{Start: core.Position{Line: 5, Column: 1}}},
			{Path: "use_test.go", Range: core.Range{Start: core.Position{Line: 8, Column: 1}}},
		},
		"meta": core.Meta{Complete: false, Warnings: []string{"Partial LSP query"}},
	})
	if out.Meta.Complete || len(out.Nodes) != 3 || len(out.Edges) != 2 || len(out.Edges[0].Sites) != 2 || out.Edges[0].Label != "2 references" {
		t.Fatalf("impact graph did not preserve locations/status: %#v", out)
	}
}
