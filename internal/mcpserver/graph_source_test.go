package mcpserver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestCollectGraphSourcesEmbedsGraphPathsAndCallSites(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{
		"api.go":       "package demo\nfunc Target() {}\n",
		"call site.go": "package demo\nfunc Caller() { Target() }\n",
		"large.go":     strings.Repeat("x", maxEmbeddedSourceFile+1),
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "reports"), 0700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.go")
	if err := os.WriteFile(outside, []byte("OUTSIDE SECRET"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link.go")); err != nil {
		t.Skip(err)
	}
	graph := core.CodeGraph{
		Nodes: []core.GraphNode{{Path: "api.go"}, {Path: "api.go"}, {Path: "large.go"}, {Path: "link.go"}, {Path: "../outside.go"}},
		Edges: []core.GraphEdge{{Sites: []string{"call site.go:2:17", "api.go:2:1"}}},
	}
	sources := collectGraphSources(root, "reports/graph.html", graph)
	if len(sources) != 4 {
		t.Fatalf("sources: %+v", sources)
	}
	byPath := map[string]embeddedSource{}
	for _, source := range sources {
		byPath[source.Path] = source
	}
	if byPath["api.go"].Text != "package demo\nfunc Target() {}\n" || byPath["api.go"].Href != "../api.go" {
		t.Fatalf("snapshot: %+v", byPath["api.go"])
	}
	if !strings.Contains(byPath["call site.go"].Text, "Target()") || byPath["call site.go"].Href != "../call%20site.go" {
		t.Fatalf("call site: %+v", byPath["call site.go"])
	}
	for _, path := range []string{"large.go", "link.go"} {
		if byPath[path].Text != "" || byPath[path].Unavailable == "" {
			t.Fatalf("unsafe snapshot: %s", path)
		}
	}
}

func TestGraphSiteLocation(t *testing.T) {
	path, line, ok := graphSiteLocation("a:b.go:12:5")
	if !ok || path != "a:b.go" || line != 12 {
		t.Fatal(path, line, ok)
	}
	for _, site := range []string{"a.go", "a.go:1", "a.go:0:1", "a.go:1:0", "a.go:no:1"} {
		if _, _, ok := graphSiteLocation(site); ok {
			t.Fatalf("accepted %s", site)
		}
	}
}
