package tools

import (
	"context"
	"fmt"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
)

const graphNodeLimit = 150
const graphEdgeLimit = 600

// Graph reports are deliberately bounded and stored only for the duration of
// the request. Deduplicate nodes by semantic identity and edges by endpoints
// and relation, retaining source sites.
type graphBuilder struct {
	graph core.CodeGraph
	nodes map[string]int
	edges map[[3]string]int
}

func newGraph(title, scope string) *graphBuilder {
	return &graphBuilder{
		graph: core.CodeGraph{Title: title, Scope: scope, Nodes: []core.GraphNode{}, Edges: []core.GraphEdge{}, Meta: core.Meta{Complete: true}},
		nodes: map[string]int{}, edges: map[[3]string]int{},
	}
}
func (b *graphBuilder) warn(message string) {
	b.graph.Meta.Complete = false
	for _, warning := range b.graph.Meta.Warnings {
		if warning == message {
			return
		}
	}
	if len(b.graph.Meta.Warnings) < 20 {
		b.graph.Meta.Warnings = append(b.graph.Meta.Warnings, message)
	}
}
func (b *graphBuilder) truncate() {
	b.graph.Meta.Truncated = true
	b.warn(fmt.Sprintf("Report limited to %d nodes and %d edges.", graphNodeLimit, graphEdgeLimit))
}
func (b *graphBuilder) addNode(node core.GraphNode) bool {
	if _, exists := b.nodes[node.ID]; exists {
		return true
	}
	if len(b.graph.Nodes) >= graphNodeLimit {
		b.truncate()
		return false
	}
	b.nodes[node.ID] = len(b.graph.Nodes)
	b.graph.Nodes = append(b.graph.Nodes, node)
	return true
}
func (b *graphBuilder) addEdge(from, to, label string, sites ...string) {
	if _, ok := b.nodes[from]; !ok {
		return
	}
	if _, ok := b.nodes[to]; !ok {
		return
	}
	key := [3]string{from, to, label}
	if i, ok := b.edges[key]; ok {
		e := &b.graph.Edges[i]
		for _, site := range sites {
			if len(e.Sites) >= 20 {
				b.graph.Meta.Truncated = true
				b.warn("Call-site evidence limited to 20 locations per edge.")
				break
			}
			found := false
			for _, old := range e.Sites {
				if old == site {
					found = true
					break
				}
			}
			if !found {
				e.Sites = append(e.Sites, site)
			}
		}
		return
	}
	if len(b.graph.Edges) >= graphEdgeLimit {
		b.truncate()
		return
	}
	if len(sites) > 20 {
		sites = sites[:20]
		b.graph.Meta.Truncated = true
		b.warn("Call-site evidence limited to 20 locations per edge.")
	}
	b.edges[key] = len(b.graph.Edges)
	b.graph.Edges = append(b.graph.Edges, core.GraphEdge{From: from, To: to, Label: label, Sites: sites})
}
func (e *Engine) graphSource(path string, line int) string {
	if path == "" || line <= 0 {
		return ""
	}
	text, err := readWorkspaceFile(e.WS, path)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(text), "\n")
	if line > len(lines) {
		return ""
	}
	start, end := max(1, line-2), min(len(lines), line+3)
	var preview []string
	for i := start; i <= end; i++ {
		runes := []rune(lines[i-1])
		if len(runes) > 240 {
			runes = append(runes[:240], '…')
		}
		marker := " "
		if i == line {
			marker = ">"
		}
		preview = append(preview, fmt.Sprintf("%s %d: %s", marker, i, string(runes)))
	}
	return strings.Join(preview, "\n")
}

// GraphDeclaration locates an impact graph's root at its live LSP declaration.
func (e *Engine) GraphDeclaration(ctx context.Context, path, symbol string) (core.GraphNode, error) {
	e.OverlayMu.RLock()
	defer e.OverlayMu.RUnlock()
	_, s, d, pos, err := e.target(ctx, map[string]any{"path": path, "symbol_path": symbol})
	if err != nil {
		return core.GraphNode{}, err
	}
	at, err := document.FromLSP(d.Text, pos, s.Capabilities().PositionEncoding)
	if err != nil {
		return core.GraphNode{}, err
	}
	rel, err := e.WS.Relative(d.Path)
	if err != nil {
		return core.GraphNode{}, err
	}
	return core.GraphNode{ID: "target", Label: symbol, Kind: "declaration", Path: rel, Line: at.Line, Preview: e.graphSource(rel, at.Line)}, nil
}
