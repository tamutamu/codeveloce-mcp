package core

// CodeGraph is a bounded, source-backed graph for a standalone HTML report.
// Edges point from caller to callee, importer to imported package, or operand
// to its consumer, according to the view.
type CodeGraph struct {
	Title string      `json:"title"`
	Scope string      `json:"scope"`
	Root  string      `json:"root,omitempty"`
	Nodes []GraphNode `json:"nodes"`
	Edges []GraphEdge `json:"edges"`
	Meta  Meta        `json:"meta"`
}

type GraphNode struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Kind    string `json:"kind"`
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	Preview string `json:"preview,omitempty"`
	Detail  string `json:"detail,omitempty"`
	Level   int    `json:"level"`
}
type GraphEdge struct {
	From  string   `json:"from"`
	To    string   `json:"to"`
	Label string   `json:"label"`
	Sites []string `json:"sites,omitempty"`
}
