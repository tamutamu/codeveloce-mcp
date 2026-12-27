package mcpserver

import (
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

const maxEmbeddedSourceFile = 256 << 10
const maxEmbeddedSourceTotal = 2 << 20

type embeddedSource struct {
	Path        string `json:"path"`
	Href        string `json:"href,omitempty"`
	Text        string `json:"text,omitempty"`
	Unavailable string `json:"unavailable,omitempty"`
}

// Graph locations and call sites already come from semantic analysis.
// Snapshot each distinct referenced workspace file once, under a strict
// size budget. The report can jump to exact lines even when opened offline.
func collectGraphSources(workspace, output string, graphs ...core.CodeGraph) []embeddedSource {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return nil
	}
	defer root.Close()

	var sources []embeddedSource
	seen := map[string]bool{}
	remaining := maxEmbeddedSourceTotal
	add := func(path string) {
		if path == "" || seen[path] || !filepath.IsLocal(path) {
			return
		}
		seen[path] = true
		source := embeddedSource{Path: path}
		defer func() { sources = append(sources, source) }()
		info, err := root.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			source.Unavailable = "Source could not be opened as a regular workspace file."
			return
		}
		f, err := root.Open(path)
		if err != nil {
			source.Unavailable = "Source could not be opened within the workspace."
			return
		}
		defer f.Close()
		info, err = f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			source.Unavailable = "Source is not a regular file."
			return
		}
		link, err := filepath.Rel(filepath.Dir(output), path)
		if err == nil {
			source.Href = (&url.URL{Path: filepath.ToSlash(link)}).String()
		}
		limit := min(maxEmbeddedSourceFile, remaining)
		if info.Size() > int64(limit) || limit == 0 {
			source.Unavailable = "Source exceeds the HTML embedding budget. Open the original file or use the graph preview."
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
		if err != nil || len(data) > limit || !utf8.Valid(data) {
			source.Unavailable = "Source could not be embedded as bounded UTF-8 text."
			return
		}
		source.Text = string(data)
		remaining -= len(data)
	}
	for _, graph := range graphs {
		for _, node := range graph.Nodes {
			add(node.Path)
		}
		for _, edge := range graph.Edges {
			for _, site := range edge.Sites {
				path, _, ok := graphSiteLocation(site)
				if ok {
					add(path)
				}
			}
		}
	}
	return sources
}

// Sites are emitted as path:line:column. Split from the right so ordinary
// colons in workspace-relative filenames do not change the target.
func graphSiteLocation(site string) (string, int, bool) {
	last := strings.LastIndex(site, ":")
	if last < 0 {
		return "", 0, false
	}
	if n, err := strconv.Atoi(site[last+1:]); err != nil || n < 1 {
		return "", 0, false
	}
	location := site[:last]
	second := strings.LastIndex(location, ":")
	if second <= 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(location[second+1:])
	return location[:second], n, err == nil && n > 0
}
