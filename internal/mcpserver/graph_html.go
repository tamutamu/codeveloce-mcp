package mcpserver

import (
	_ "embed"
	"html/template"
	"io"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

//go:embed graph.html
var graphHTML string
var graphTemplate = template.Must(template.New("graph").Parse(graphHTML))

type graphReport struct {
	core.CodeGraph
	Views   []core.CodeGraph `json:"views,omitempty"`
	Sources []embeddedSource `json:"sources"`
}

func renderGraphHTML(w io.Writer, graph core.CodeGraph, sources []embeddedSource, views ...core.CodeGraph) error {
	return graphTemplate.Execute(w, graphReport{CodeGraph: graph, Sources: sources, Views: views})
}
