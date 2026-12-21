package tools

import (
	"context"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
)

// source is opt-in. Default location responses do no file reads. For source,
// re-synchronize with the active language server and use its documentSymbol
// ranges, not a homegrown parser or a symbol-ID registry.
func searchSourceMaxLines(in map[string]any) (int, error) {
	lines := intVal(in, "max_lines")
	if lines == 0 {
		lines = defaultSymbolSourceLines
	}
	if lines < 1 || lines > maxSymbolSourceLines {
		return 0, core.NewError(core.InvalidArgument, "max_lines out of bounds for source view")
	}
	return lines, nil
}

// Hierarchy results already carry LSP item ranges. Only enrich them when
// requested; preserve the original semantic relationship and from_ranges.
func (e *Engine) populateHierarchyPreviews(items []any) {
	locations := make([]core.Location, 0, len(items))
	indices := make([]int, 0, len(items))
	for i, item := range items {
		entry, ok := item.(map[string]any)
		if !ok {
			continue
		}
		path, ok := entry["path"].(string)
		if !ok {
			continue
		}
		span, ok := entry["range"].(core.Range)
		if !ok {
			continue
		}
		// The function range often starts on a comment banner. The call site
		// is what shows that this function really calls the target, including
		// when the caller has the same name.
		if sites, ok := entry["from_ranges"].([]core.Range); ok && len(sites) > 0 {
			span = sites[0]
		}
		indices = append(indices, i)
		locations = append(locations, core.Location{Path: path, Range: span})
	}
	if err := e.populateLocationPreviews(locations); err != nil {
		for _, idx := range indices {
			items[idx].(map[string]any)["source_unavailable"] = "source line could not be read"
		}
		return
	}
	for j, idx := range indices {
		if preview := locations[j].Preview; preview != "" {
			items[idx].(map[string]any)["preview"] = preview
		}
	}
}

// Attach source only to the single exact match selected by SearchSymbols.
func (e *Engine) attachSearchSource(ctx context.Context, item core.SymbolSummary, row map[string]any, maxLines int) {
	row["source"] = ""
	p, err := language.FromPath(item.Path)
	if err != nil {
		row["source_unavailable"] = "LSP document symbols unavailable for target file"
		return
	}
	_, d, nodes, err := e.documentNodes(ctx, p, item.Path)
	if err != nil {
		row["source_unavailable"] = "LSP document symbols unavailable for target file"
		return
	}
	node, err := findInspectNode(nodes, item.SelectionRange.Start, false)
	if err != nil {
		row["source_unavailable"] = "no LSP declaration at or enclosing this location"
		return
	}
	row["source_range"] = node.Range
	source, truncated, err := extractSymbolSource(d.Text, node.Range, maxLines, maxSymbolSourceBytes, false)
	if err != nil {
		row["source_unavailable"] = "LSP declaration range is invalid for current source"
		return
	}
	row["source"] = source
	if truncated {
		row["source_truncated"] = true
	}
}
