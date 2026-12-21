package mcpserver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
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
		description: "Save a searchable HTML report of callers, references, implementations or an outline.",
		schema: leanSchema(map[string]any{
			"view":        map[string]any{"type": "string", "enum": []string{"callers", "references", "implementations", "outline"}},
			"path":        leanString("Source file."),
			"symbol_path": leanString("Symbol in file (except outline)."),
			"output":      leanString("New workspace-relative .html file."),
		}, required...),
		call: func(ctx context.Context, engine *tools.Engine, in map[string]any) (map[string]any, error) {
			if err := requireArguments("visualize_code", required, in); err != nil {
				return nil, err
			}
			view, _ := in["view"].(string)
			output, _ := in["output"].(string)
			name, ok := views[view]
			if !ok {
				return nil, core.NewError(core.InvalidArgument, "unknown report view")
			}
			if !filepath.IsLocal(output) || !strings.EqualFold(filepath.Ext(output), ".html") {
				return nil, core.NewError(core.InvalidPath, "output must be a new workspace-relative .html file")
			}
			query := map[string]any{"path": in["path"]}
			if view != "outline" {
				query["symbol_path"] = in["symbol_path"]
			}
			for _, d := range catalog {
				if d.name != name {
					continue
				}
				result, err := d.call(ctx, engine, query)
				if err != nil {
					return nil, err
				}
				var report bytes.Buffer
				if err := renderHTML(&report, name, query, result); err != nil {
					return nil, err
				}
				if err := saveHTML(engine.WS.Root(), output, report.Bytes()); err != nil {
					return nil, err
				}
				return map[string]any{"output": filepath.ToSlash(output), "meta": result["meta"]}, nil
			}
			return nil, core.NewError(core.InternalError, "report query unavailable")
		},
	}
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
