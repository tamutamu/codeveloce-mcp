package mcpserver

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
)

func visualizationDefinition(catalog []definition) definition {
	views := map[string]string{
		"callers":         "get_incoming_calls",
		"references":      "find_references",
		"implementations": "find_implementations",
		"outline":         "file_outline",
	}
	required := []string{"view", "path", "output"}
	return definition{
		name:        "visualize_code",
		description: "Save HTML. overview combines four graphs for a Go function.",
		schema: leanSchema(map[string]any{
			"view":        map[string]any{"type": "string", "enum": []string{"overview", "architecture", "call_graph", "data_flow", "impact", "callers", "references", "implementations", "outline"}},
			"path":        leanString("Source file or Go directory for architecture."),
			"symbol_path": leanString("Symbol in file (except architecture and outline)."),
			"output":      leanString("New workspace-relative .html file."),
			"depth":       leanInt("Call graph levels (default 2, max 5)."),
		}, required...),
		call: func(ctx context.Context, engine *tools.Engine, in map[string]any) (out map[string]any, err error) {
			defer func() {
				if r := recover(); r != nil {
					slog.Error("visualization panicked", "panic", r, "stack", string(debug.Stack()))
					out, err = nil, core.NewError(core.InternalError, "visualization failed unexpectedly")
				}
			}()
			if err := requireArguments("visualize_code", required, in); err != nil {
				return nil, err
			}
			view, _ := in["view"].(string)
			output, _ := in["output"].(string)
			if !filepath.IsLocal(output) || !strings.EqualFold(filepath.Ext(output), ".html") {
				return nil, core.NewError(core.InvalidPath, "output must be a new workspace-relative .html file")
			}
			var report bytes.Buffer
			var graphs []core.CodeGraph
			var meta any
			switch view {
			case "overview", "architecture", "call_graph", "data_flow":
				overview := view == "overview"
				if overview {
					view = "call_graph"
				}
				result, err := visualizeGraph(ctx, engine, view, in)
				if err != nil {
					return nil, err
				}
				graphs = append(graphs, result)
				if !overview {
					break
				}
				flow, err := visualizeGraph(ctx, engine, "data_flow", in)
				if err != nil {
					return nil, err
				}
				architecture, err := visualizeGraph(ctx, engine, "architecture", map[string]any{"path": "."})
				if err != nil {
					return nil, err
				}
				graphs = append(graphs, flow, architecture)
				view = "impact"
				fallthrough
			default:
				name := views[view]
				if view == "impact" {
					name = "find_references"
				}
				if name == "" {
					return nil, core.NewError(core.InvalidArgument, "unknown report view")
				}
				query := map[string]any{"path": in["path"]}
				if view != "outline" {
					query["symbol_path"] = in["symbol_path"]
				}
				var selected *definition
				for i := range catalog {
					if catalog[i].name == name {
						selected = &catalog[i]
						break
					}
				}
				if selected == nil {
					return nil, core.NewError(core.InternalError, "report query unavailable")
				}
				result, err := selected.call(ctx, engine, query)
				if err != nil {
					return nil, err
				}
				meta = result["meta"]
				if view == "impact" {
					path, _ := query["path"].(string)
					symbol, _ := query["symbol_path"].(string)
					impact := impactGraph(engine.WS.Normalize(path), symbol, result)
					root, err := engine.GraphDeclaration(ctx, engine.WS.Normalize(path), symbol)
					if err == nil {
						impact.Nodes[0] = root
					} else {
						impact.Meta.Complete = false
						impact.Meta.Warnings = append(impact.Meta.Warnings, "Declaration source location unavailable: "+err.Error())
					}
					graphs = append(graphs, impact)
				} else if err := renderHTML(&report, name, query, result); err != nil {
					return nil, err
				}
			}
			response := map[string]any{"output": filepath.ToSlash(output), "meta": meta}
			if len(graphs) > 0 {
				sources := collectGraphSources(engine.WS.Root(), output, graphs...)
				if err := renderGraphHTML(&report, graphs[0], sources, graphs[1:]...); err != nil {
					return nil, err
				}
				summary := graphs[0].Meta
				nodes, edges := 0, 0
				for i, g := range graphs {
					nodes += len(g.Nodes)
					edges += len(g.Edges)
					if i > 0 {
						summary.Complete = summary.Complete && g.Meta.Complete
						summary.Truncated = summary.Truncated || g.Meta.Truncated
						summary.Warnings = append(summary.Warnings, g.Meta.Warnings...)
					}
				}
				response["nodes"], response["edges"], response["meta"] = nodes, edges, summary
			}
			if err := saveHTML(engine.WS.Root(), output, report.Bytes()); err != nil {
				return nil, err
			}
			return response, nil
		},
	}
}

func visualizeGraph(ctx context.Context, engine *tools.Engine, view string, in map[string]any) (core.CodeGraph, error) {
	if engine == nil || engine.WS == nil {
		return core.CodeGraph{}, core.NewError(core.InternalError, "workspace unavailable")
	}
	path, _ := in["path"].(string)
	if path == "" {
		return core.CodeGraph{}, core.NewError(core.InvalidArgument, "path is required")
	}
	path = engine.WS.Normalize(path)
	// Do not observe a language-server overlay while another MCP request
	// temporarily loads committed content for diagnostics.
	engine.OverlayMu.RLock()
	defer engine.OverlayMu.RUnlock()
	if view == "architecture" {
		return engine.ArchitectureGraph(ctx, path)
	}
	if err := requireArguments("visualize_code", []string{"symbol_path"}, in); err != nil {
		return core.CodeGraph{}, err
	}
	query := map[string]any{"path": path, "symbol_path": in["symbol_path"]}
	if view == "data_flow" {
		return engine.GoDataFlowGraph(ctx, query)
	}
	depth := 2
	if raw, present := in["depth"]; present {
		switch n := raw.(type) {
		case float64:
			if n != float64(int(n)) {
				return core.CodeGraph{}, core.NewError(core.InvalidArgument, "depth must be an integer")
			}
			depth = int(n)
		case int:
			depth = n
		default:
			return core.CodeGraph{}, core.NewError(core.InvalidArgument, "depth must be an integer")
		}
	}
	if depth < 1 || depth > 5 {
		return core.CodeGraph{}, core.NewError(core.InvalidArgument, "depth must be between 1 and 5")
	}
	ctx, finish := tools.WithWarmReport(ctx)
	graph, err := engine.CallGraph(ctx, query, depth)
	if err == nil {
		out := map[string]any{"meta": graph.Meta}
		finish(out)
		graph.Meta = out["meta"].(core.Meta)
	}
	return graph, err
}

// Create only a new file and confine every path lookup to the workspace,
// including symlink resolution. Render before opening the destination.
func saveHTML(workspace, output string, data []byte) error {
	root, err := os.OpenRoot(workspace)
	if err != nil {
		return err
	}
	defer root.Close()
	file, err := root.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return core.NewError(core.InvalidPath, fmt.Sprintf("cannot create HTML report: %v", err))
	}
	_, err = file.Write(data)
	closeErr := file.Close()
	if err == nil {
		err = closeErr
	}
	if err != nil {
		_ = root.Remove(output)
	}
	return err
}
