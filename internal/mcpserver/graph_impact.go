package mcpserver

import (
	"fmt"
	"sort"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

// A direct impact graph groups live semantic references by file, preserving
// every reported location (including test uses). References are candidates
// for review, not a claim that execution or a change reaches every site.
func impactGraph(path, symbol string, result map[string]any) core.CodeGraph {
	graph := core.CodeGraph{
		Title: "Direct change impact · " + symbol,
		Scope: "LSP-confirmed reference locations grouped by file. Arrows point from the declaration to files containing references; a reference is a review candidate, not proof that an edit breaks it.",
		Root:  "target",
		Nodes: []core.GraphNode{{ID: "target", Label: symbol, Kind: "declaration", Path: path}},
		Edges: []core.GraphEdge{},
	}
	if meta, ok := result["meta"].(core.Meta); ok {
		graph.Meta = meta
	}
	locations, ok := result["locations"].([]core.Location)
	if !ok {
		graph.Meta.Complete = false
		graph.Meta.Warnings = append(graph.Meta.Warnings, "Reference results were unavailable.")
		return graph
	}
	files := map[string][]core.Location{}
	for _, loc := range locations {
		files[loc.Path] = append(files[loc.Path], loc)
	}
	paths := make([]string, 0, len(files))
	for file := range files {
		paths = append(paths, file)
	}
	sort.Strings(paths)
	for i, file := range paths {
		if i >= 149 {
			graph.Meta.Complete = false
			graph.Meta.Truncated = true
			graph.Meta.Warnings = append(graph.Meta.Warnings, "Impact graph limited to 149 reference files.")
			break
		}
		refs := files[file]
		var preview []string
		var sites []string
		for _, loc := range refs {
			site := fmt.Sprintf("%s:%d:%d", file, loc.Range.Start.Line, loc.Range.Start.Column)
			sites = append(sites, site)
			if loc.Preview != "" {
				preview = append(preview, fmt.Sprintf("%d: %s", loc.Range.Start.Line, strings.TrimSpace(loc.Preview)))
			}
		}
		id := fmt.Sprintf("file-%d", i+1)
		graph.Nodes = append(graph.Nodes, core.GraphNode{ID: id, Label: file, Kind: "reference file", Path: file, Line: refs[0].Range.Start.Line, Preview: strings.Join(preview, "\n"), Detail: fmt.Sprintf("%d reference locations", len(refs)), Level: 1})
		graph.Edges = append(graph.Edges, core.GraphEdge{From: "target", To: id, Label: fmt.Sprintf("%d references", len(refs)), Sites: sites})
	}
	return graph
}
