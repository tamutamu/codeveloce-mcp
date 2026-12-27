package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestGoArchitectureAndDataFlow(t *testing.T) {
	root := t.TempDir()
	for name, contents := range map[string]string{
		"go.mod":     "module example.org/graph\n\ngo 1.26\n",
		"api.go":     "package graph\nimport \"example.org/graph/dep\"\nfunc Transform(x int) int { y := x * 2; return dep.Add(y) }\n",
		"dep/dep.go": "package dep\nfunc Add(x int) int { return x+1 }\n",
	} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{})
	ctx := context.Background()
	arch, err := e.ArchitectureGraph(ctx, ".")
	if err != nil {
		t.Fatal(err)
	}
	if !arch.Meta.Complete || len(arch.Nodes) != 2 || len(arch.Edges) != 1 || arch.Edges[0].From != "example.org/graph" || arch.Edges[0].To != "example.org/graph/dep" {
		t.Fatalf("architecture: %#v", arch)
	}
	flow, err := e.goDataFlowAt(ctx, filepath.Join(root, "api.go"), core.Position{Line: 3, Column: 6})
	if err != nil {
		t.Fatal(err)
	}
	var parameter, operation, call, ret string
	for _, n := range flow.Nodes {
		switch {
		case n.Kind == "parameter" && strings.Contains(n.Label, "x"):
			parameter = n.ID
		case n.Kind == "operation" && strings.Contains(n.Label, "*"):
			operation = n.ID
		case n.Kind == "call" && strings.Contains(n.Label, "Add"):
			call = n.ID
		case n.Kind == "return":
			ret = n.ID
		}
	}
	for _, ids := range [][2]string{{parameter, operation}, {operation, call}, {call, ret}} {
		found := false
		for _, edge := range flow.Edges {
			if ids[0] != "" && ids[1] != "" && edge.From == ids[0] && edge.To == ids[1] {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing SSA edge %q -> %q: %#v", ids[0], ids[1], flow)
		}
	}
	if _, err := e.ArchitectureGraph(ctx, "../outside"); err == nil {
		t.Fatal("accepted path outside workspace")
	}
}

func TestGraphDeduplicatesAndCapsNodes(t *testing.T) {
	b := newGraph("test", "scope")
	b.addNode(core.GraphNode{ID: "a"})
	b.addNode(core.GraphNode{ID: "b"})
	b.addNode(core.GraphNode{ID: "a"})
	b.addEdge("a", "b", "calls", "a.go:1")
	b.addEdge("a", "b", "calls", "a.go:1", "a.go:2")
	if len(b.graph.Nodes) != 2 || len(b.graph.Edges) != 1 || len(b.graph.Edges[0].Sites) != 2 {
		t.Fatalf("duplicates: %#v", b.graph)
	}
	for i := 0; i < graphNodeLimit; i++ {
		b.addNode(core.GraphNode{ID: strings.Repeat("x", i+1)})
	}
	if !b.graph.Meta.Truncated || b.graph.Meta.Complete || len(b.graph.Nodes) != graphNodeLimit {
		t.Fatalf("limit not enforced: %#v", b.graph.Meta)
	}
}
