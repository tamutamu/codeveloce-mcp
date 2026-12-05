package tools

import (
	"context"
	"fmt"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
)

// source is opt-in. Default location responses do no file reads. For source,
// re-synchronize with the active language server and use its documentSymbol
// ranges, not a homegrown parser or a symbol-ID registry.
func relationSourceMaxLines(in map[string]any, view string) (int, error) {
	if view != "source" {
		return 0, nil
	}
	lines := intVal(in, "max_lines")
	if lines == 0 {
		lines = defaultSymbolSourceLines
	}
	if lines < 1 || lines > maxSymbolSourceLines {
		return 0, core.NewError(core.InvalidArgument, "max_lines out of bounds for source view")
	}
	return lines, nil
}

// relationSourceLimit limits code bodies, never the semantic location list.
// Existing positional limits remain independent. This avoids dropping LSP
// references merely because the agent requested implementation context.
func (e *Engine) relationSourceLimit(in map[string]any, view string) (int, error) {
	if view != "source" {
		return 0, nil
	}
	max := e.MaxResults
	if max <= 0 {
		max = 100
	}
	limit := intVal(in, "source_limit")
	if limit == 0 {
		limit = 5
	}
	if limit < 1 {
		return 0, core.NewError(core.InvalidArgument, "source_limit must be positive")
	}
	return min(limit, max), nil
}

// populateLocationSources includes distinct LSP declaration bodies, preserving
// all semantic locations. Repeated locations within one function do not use
// additional source_limit slots or repeat the same source text.
func (e *Engine) populateLocationSources(ctx context.Context, locations []core.Location, maxLines int, sourceLimit ...int) {
	budget := len(locations)
	if len(sourceLimit) != 0 {
		budget = sourceLimit[0]
	}
	type sourceFile struct {
		text  []byte
		nodes []symbolNode
		err   error
	}
	type key struct {
		path string
		rng  core.Range
	}
	files := make(map[string]sourceFile)
	seen := make(map[key]string)
	included := 0
	for idx := range locations {
		loc := &locations[idx]
		file, ok := files[loc.Path]
		if !ok && included >= budget {
			// Do not open unrelated files after reaching the body budget.
			loc.SourceOmitted = "source_limit"
			continue
		}
		if !ok {
			p, err := language.FromPath(loc.Path)
			if err != nil {
				file.err = err
			} else {
				_, d, nodes, err := e.documentNodes(ctx, p, loc.Path)
				file.text, file.nodes, file.err = d.Text, nodes, err
			}
			files[loc.Path] = file
		}
		if file.err != nil {
			loc.SourceUnavailable = "LSP document symbols unavailable for target file"
			continue
		}
		node, err := findInspectNode(file.nodes, loc.Range.Start, false)
		if err != nil {
			loc.SourceUnavailable = "no LSP declaration at or enclosing this location"
			continue
		}
		loc.SourceRange = &node.Range
		k := key{path: loc.Path, rng: node.Range}
		if previous, ok := seen[k]; ok {
			loc.SourceReused = previous
			continue
		}
		if included >= budget {
			loc.SourceOmitted = "source_limit"
			continue
		}
		source, truncated, err := extractSymbolSource(file.text, node.Range, maxLines, maxSymbolSourceBytes, false)
		if err != nil {
			loc.SourceUnavailable = "LSP declaration range is invalid for current source"
			continue
		}
		loc.Source = source
		loc.SourceTruncated = truncated
		if source != "" {
			included++
			seen[k] = fmt.Sprintf("%s:%d:%d", loc.Path, loc.Range.Start.Line, loc.Range.Start.Column)
		}
	}
}

// Hierarchy results already carry LSP item ranges. Only enrich them when
// requested; preserve the original semantic relationship and from_ranges.
func (e *Engine) populateHierarchySources(ctx context.Context, items []any, in map[string]any) {
	view := stringVal(in, "relation_view")
	if view != "source" && view != "lines" {
		return
	}
	maxLines, _ := relationSourceMaxLines(in, view)
	sourceLimit, _ := e.relationSourceLimit(in, view)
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
	if view == "lines" {
		if err := e.populateLocationPreviews(locations); err != nil {
			for _, idx := range indices {
				items[idx].(map[string]any)["source_unavailable"] = "source line could not be read"
			}
			return
		}
	} else {
		e.populateLocationSources(ctx, locations, maxLines, sourceLimit)
	}
	for j, idx := range indices {
		entry := items[idx].(map[string]any)
		loc := locations[j]
		if loc.Preview != "" {
			entry["preview"] = loc.Preview
		}
		if loc.Source != "" {
			entry["source"] = loc.Source
			entry["source_range"] = loc.SourceRange
			if loc.SourceTruncated {
				entry["source_truncated"] = true
			}
		}
		if loc.SourceUnavailable != "" {
			entry["source_unavailable"] = loc.SourceUnavailable
		}
		if loc.SourceOmitted != "" {
			entry["source_omitted"] = loc.SourceOmitted
		}
		if loc.SourceReused != "" {
			entry["source_reused"] = loc.SourceReused
			entry["source_range"] = loc.SourceRange
		}
	}
}

// Source-enabled discovery reuses ordinary LSP symbol locations. It does not
// introduce a second index or ask an agent to make a follow-up inspect call.
func (e *Engine) summariesWithSource(ctx context.Context, summaries []core.SymbolSummary, projection any, maxLines, sourceLimit int) any {
	compact, hasCompact := projection.([]map[string]any)
	out := make([]map[string]any, 0, len(summaries))
	locations := make([]core.Location, 0, len(summaries))
	for i, item := range summaries {
		var row map[string]any
		if hasCompact {
			row = compact[i]
		} else {
			row = map[string]any{
				"symbol_id": item.SymbolID, "name": item.Name, "kind": item.Kind,
				"language": item.Language, "path": item.Path,
				"range": item.Range, "selection_range": item.SelectionRange,
			}
			if item.SymbolPath != "" {
				row["symbol_path"] = item.SymbolPath
			}
			if item.ContainerName != "" {
				row["container_name"] = item.ContainerName
			}
		}
		out = append(out, row)
		locations = append(locations, core.Location{Path: item.Path, Range: item.SelectionRange})
	}
	e.populateLocationSources(ctx, locations, maxLines, sourceLimit)
	for i, loc := range locations {
		if loc.SourceReused != "" {
			out[i]["source_reused"] = loc.SourceReused
			out[i]["source_range"] = loc.SourceRange
			continue
		}
		if loc.SourceOmitted != "" {
			out[i]["source_omitted"] = loc.SourceOmitted
			continue
		}
		out[i]["source"] = loc.Source
		if loc.SourceRange != nil {
			out[i]["source_range"] = loc.SourceRange
		}
		if loc.SourceTruncated {
			out[i]["source_truncated"] = true
		}
		if loc.SourceUnavailable != "" {
			out[i]["source_unavailable"] = loc.SourceUnavailable
		}
	}
	return out
}
