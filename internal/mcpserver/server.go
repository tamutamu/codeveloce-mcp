package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"runtime/debug"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
)

// New exposes precise LSP navigation and edits to coding agents.
// serverInstructions is the only text Codex shows the model before it opens the
// MCP, cut at about 247 characters. It has to name the question each tool
// answers in the words a developer uses while changing code. A local one-line
// fix can stay on rg; a cross-file edit should not.
// serverInstructions: Codex previews only the first ~247 characters, and the
// agent opens the MCP only for questions that preview names. The relation
// phrases are the v3 text measured in the Hono A/B; a shorter rewrite
// ("Uses: find_references", ...) dropped MCP use to 2 calls in 24 sessions
// (2026-11-27). Keep them verbatim. The refactor phrase must stay inside the
// preview: placed after it, refactor was never chosen for a missing-import fix
// (2026-11-28).
const serverInstructions = "Rename: rename_symbol first, not rg or sed. Who calls it: get_incoming_calls. Every use, tests included: find_references. Implementers: find_implementations. Declaration a call runs: get_definition. Missing imports: resolve_imports(apply=true). Verify an edit: check_errors. Review edits: review_changes. Members: describe_symbol. Outline: file_outline. Unknown file: search_symbols. Call chain: follow_definition. Fixes: refactor."

func New(engine *tools.Engine, version string) *mcp.Server {
	return NewWithOptions(engine, version, "both")
}

// Text-only responses avoid transmitting the same JSON twice.
// The original dual response remains the compatible default.
func NewWithOptions(engine *tools.Engine, version, resultFormat string) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{
		Name:       "codeveloce-mcp",
		Title:      "Codeveloce semantic code navigation",
		Version:    version,
		WebsiteURL: "https://github.com/tamutamu/codeveloce-mcp",
	}, &mcp.ServerOptions{Instructions: serverInstructions})
	var history histories
	catalog := definitions()
	var references, checkErrors definition
	for _, d := range catalog {
		switch d.name {
		case "find_references":
			references = d
		case "check_errors":
			checkErrors = d
		}
	}
	for _, d := range catalog {
		def := d
		s.AddTool(&mcp.Tool{Name: def.name, Title: toolTitle(def.name), Description: def.description, InputSchema: def.schema, OutputSchema: outputSchemaForFormat(resultFormat), Annotations: toolAnnotations(def.name), Meta: alwaysLoad}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			var in map[string]any
			if len(req.Params.Arguments) > 0 {
				if err := json.Unmarshal(req.Params.Arguments, &in); err != nil {
					return resultWithFormat(map[string]any{"error": map[string]any{"code": core.InvalidArgument, "message": "invalid tool arguments"}}, true, resultFormat), nil
				}
			}
			// Applied renames already changed the workspace. A coding agent
			// normally needs paths/counts and should not reread every edit that
			// was just previewed. Keep legacy text/both output unchanged.
			// An explicit result_detail=full always wins.
			if def.name == "rename_symbol" && in["apply"] == true && in["result_detail"] == nil &&
				resultFormat == "readable" {
				in["result_detail"] = "summary"
			}
			// Target resolution fills in inferred positions. Replay only the original question.
			original := maps.Clone(in)
			// An applied rename reports the errors it introduced. The engine
			// keeps the content it replaced, so errors the files already had
			// are not mistaken for new ones (FastAPI: 3 Pyright errors that
			// predate the rename sent the agent to git diff).
			renameCheck := def.name == "rename_symbol" && in["apply"] == true && in["uses_only"] != true && resultFormat == "readable"
			if renameCheck {
				in["keep_original"] = true
			}
			out, err := def.call(ctx, engine, in)
			var originals map[string][]byte
			if out != nil {
				originals, _ = out["original_contents"].(map[string][]byte)
				delete(out, "original_contents")
			}
			if err != nil {
				if resultFormat == "readable" {
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: readableError(def.name, err)}}, IsError: true}, nil
				}
				return resultWithFormat(map[string]any{"error": errorObject(err)}, true, resultFormat), nil
			}
			history.observe(ctx, req.Session, engine, def, original, out)
			// A migration with no remaining uses establishes a new invariant.
			// Keep watching for callers added after the final scan.
			if out["uses_only"] == true && out["applied"] == true && out["remaining_count"] == 0 {
				history.observe(ctx, req.Session, engine, references, original, map[string]any{"locations": []core.Location{}, "meta": core.Meta{Complete: true}})
			}
			if resultFormat == "readable" && def.name == "rename_symbol" {
				if text, ok := renderAppliedRename(out); ok {
					// The agent checked errors in a turn of its own after every
					// rename (about 20k tokens of resent context); report them here.
					names := renameNames(original, out)
					declaring, _ := original["path"].(string)
					member := strings.Contains(fmt.Sprint(original["symbol_path"]), ".")
					if note := renameNeedsNoCheck(out, originals, names, engine.WS.Normalize(declaring), member); note != "" {
						return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text + "\n" + note}}}, nil
					}
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text + "\n" + checkAfterEdit(ctx, req.Session, engine, &history, checkErrors, editedPaths(out), originals, names)}}}, nil
				}
				if text, ok := renderRenamePreview(out); ok {
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
				}
			}
			if resultFormat == "readable" {
				if text, ok := renderAssist(def.name, out); ok {
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
				}
			}
			if resultFormat == "readable" && def.name == "search_symbols" && in["include_source"] != true {
				if text, ok := renderSearchSymbols(out); ok {
					return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, nil
				}
			}
			if resultFormat == "readable" {
				if in["include_source"] == true || in["relation_view"] == "source" || in["relation_view"] == "lines" {
					if formatted, ok := renderAgentSourceResponse(def.name, out); ok {
						return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: formatted}}}, nil
					}
				}
			}
			return resultWithFormat(out, false, resultFormat), nil
		})
	}
	return s
}

func toolTitle(name string) string {
	switch name {
	case "get_definition":
		return "Declaration this call runs"
	case "find_references":
		return "Every use, including tests"
	case "find_implementations":
		return "Classes that implement this"
	case "get_incoming_calls":
		return "Who calls this"
	case "rename_symbol":
		return "Rename first, not rg or sed"
	case "describe_symbol":
		return "Type, signature and members"
	case "file_outline":
		return "What is in this file"
	case "check_errors":
		return "Errors after editing"
	case "review_changes":
		return "Change review"
	case "refactor":
		return "Fixes and refactors"
	case "follow_definition":
		return "Where the work is actually done"
	case "resolve_imports":
		return "Import lines for these names"
	default:
		words := strings.Split(name, "_")
		if len(words) == 0 || words[0] == "" {
			return name
		}
		words[0] = strings.ToUpper(words[0][:1]) + words[0][1:]
		return strings.Join(words, " ")
	}
}

// prepareRelationInput keeps list and definition results to the matching line.
// A full function body did not stop the model from reading the file, so it
// only added context.
func prepareRelationInput(name string, in map[string]any) {
	switch name {
	case "get_definition", "get_incoming_calls", "find_implementations":
		in["relation_view"] = "lines"
	}
}

// checkAfterEdit runs check_errors on the changed files after a rename wrote
// them and returns its readable report. A rename rewrites identifiers only, so
// what it breaks is on a line it rewrote or names the symbol (an unresolved
// old name, a missing or colliding member). Other diagnostics are left out
// and counted. Files with diagnostics of the first kind are checked again
// with the content the rename replaced (originals), and what they reported
// then is dropped too: it predates the edit (FastAPI's override errors name
// SecurityBase). Checking every file before the write cost Pyright 4 s per
// rename even when nothing was wrong.
func checkAfterEdit(ctx context.Context, session *mcp.ServerSession, engine *tools.Engine, history *histories, def definition, paths []string, originals map[string][]byte, names renamePair) string {
	in := map[string]any{}
	if len(paths) > 0 {
		in["paths"] = paths
	}
	out, err := def.call(ctx, engine, in)
	if err != nil {
		return readableError(def.name, err)
	}
	if len(originals) > 0 && engine != nil {
		if suspects := dropUnrelated(out, names, changedLines(engine, originals)); len(suspects) > 0 {
			if before, ok := engine.DiagnosticsWithContent(ctx, originals, suspects); ok {
				dropOldErrors(out, map[string]any{"diagnostics": before}, names.toOld())
			}
		}
	}
	history.observe(ctx, session, engine, def, in, out)
	out["after_rename"] = true
	if text, ok := renderAssist(def.name, out); ok {
		return text
	}
	return ""
}

// renameNeedsNoCheck returns why an applied rename needs no type check, or
// "". The server rewrote only uses it resolved, so what a rename can break in
// the edited files is a collision with a name they already had. When the new
// name was spelled nowhere in them, there is none to find, and re-checking
// cost Pyright 5 s on FastAPI's 7000-line routing.py. Files rewritten as text
// (Go build tags) are always checked.
//
// A member (symbol_path Type.member) lives in its type's namespace: a local
// variable of that spelling elsewhere cannot collide with it (routing.py has
// route_path locals), so outside the declaring file only `.name` counts.
func renameNeedsNoCheck(out map[string]any, originals map[string][]byte, names renamePair, declaring string, member bool) string {
	if len(originals) == 0 || names.new == "" || out["build_tag_edits"] != nil {
		return ""
	}
	for path, content := range originals {
		if !member || path == declaring {
			if tools.SpellsIdentifier(content, names.new) {
				return ""
			}
		} else if tools.SpellsIdentifier(content, names.new) && bytes.Contains(content, []byte("."+names.new)) {
			return ""
		}
	}
	if member {
		return fmt.Sprintf("No type check needed: %s was not a name in %s and no edited file accessed .%s before, so the rename cannot collide with another member, and every line it rewrote is a use the language server resolved.", names.new, declaring, names.new)
	}
	return fmt.Sprintf("No type check needed: no edited file used the name %s before, so the rename cannot collide there, and every line it rewrote is a use the language server resolved.", names.new)
}

// renamePair is the old and new name of an applied rename.
type renamePair struct{ old, new string }

// toOld maps the new name back to the old one in diagnostic messages.
func (p renamePair) toOld() *strings.Replacer {
	if p.old == "" || p.new == "" {
		return strings.NewReplacer()
	}
	return strings.NewReplacer(p.new, p.old)
}

// names reports whether message spells either name as a whole identifier.
func (p renamePair) named(message string) bool {
	for _, name := range []string{p.old, p.new} {
		if name == "" {
			return true
		}
		for rest := message; ; {
			i := strings.Index(rest, name)
			if i < 0 {
				break
			}
			end := i + len(name)
			if (i == 0 || !identifierRune(rest[i-1])) && (end == len(rest) || !identifierRune(rest[end])) {
				return true
			}
			rest = rest[end:]
		}
	}
	return false
}

func identifierRune(b byte) bool {
	return b == '_' || b == '$' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= 0x80
}

// changedLines maps each rewritten file to the lines whose text differs from
// the content the rename replaced; nil for a file whose line count changed.
func changedLines(engine *tools.Engine, originals map[string][]byte) map[string]map[int]bool {
	out := map[string]map[int]bool{}
	for rel, old := range originals {
		full, err := engine.WS.Resolve(rel)
		if err != nil {
			continue
		}
		now, err := os.ReadFile(full)
		if err != nil {
			continue
		}
		before, after := bytes.Split(old, []byte("\n")), bytes.Split(now, []byte("\n"))
		if len(before) != len(after) {
			out[rel] = nil
			continue
		}
		lines := map[int]bool{}
		for i := range after {
			if !bytes.Equal(before[i], after[i]) {
				lines[i+1] = true
			}
		}
		out[rel] = lines
	}
	return out
}

// dropUnrelated removes the diagnostics a rename cannot have caused: not on a
// line it rewrote and not naming the symbol. It counts the errors among them
// and returns the files left with diagnostics that may be the rename's.
func dropUnrelated(out map[string]any, names renamePair, changed map[string]map[int]bool) []string {
	ds, _ := out["diagnostics"].([]core.Diagnostic)
	kept := ds[:0:0]
	unrelated := 0
	seen := map[string]bool{}
	var suspects []string
	for _, d := range ds {
		lines, known := changed[d.Path]
		related := !known || lines == nil || lines[d.Range.Start.Line] || names.named(d.Message)
		if !related {
			if d.Severity == "error" {
				unrelated++
			}
			continue
		}
		kept = append(kept, d)
		if !seen[d.Path] {
			seen[d.Path] = true
			suspects = append(suspects, d.Path)
		}
	}
	out["diagnostics"] = kept
	if unrelated > 0 {
		out["unrelated_in_changed"] = unrelated
	}
	return suspects
}

// renameNames reads the old and new name of a rename.
func renameNames(in, out map[string]any) renamePair {
	oldName, _ := in["symbol_path"].(string)
	if i := strings.LastIndexAny(oldName, "./"); i >= 0 {
		oldName = oldName[i+1:]
	}
	if engineOld, _ := out["old_name"].(string); engineOld != "" {
		oldName = engineOld
	}
	newName, _ := out["new_name"].(string)
	return renamePair{old: oldName, new: newName}
}

// dropOldErrors removes the diagnostics a file already had before the edit:
// same file, line, column and message once the new name is read as the old.
// A rename does not move lines, so the keys still match.
func dropOldErrors(after, before map[string]any, names *strings.Replacer) {
	if before == nil {
		return
	}
	key := func(d core.Diagnostic) string {
		return fmt.Sprintf("%s:%d:%d:%s", d.Path, d.Range.Start.Line, d.Range.Start.Column, names.Replace(d.Message))
	}
	old := map[string]int{}
	prior, _ := before["diagnostics"].([]core.Diagnostic)
	for _, d := range prior {
		old[key(d)]++
	}
	now, _ := after["diagnostics"].([]core.Diagnostic)
	kept := now[:0:0]
	dropped := 0
	for _, d := range now {
		if k := key(d); old[k] > 0 {
			old[k]--
			if d.Severity == "error" {
				dropped++
			}
			continue
		}
		kept = append(kept, d)
	}
	after["diagnostics"] = kept
	if dropped > 0 {
		after["preexisting_in_changed"] = dropped
	}
}

// editedPaths lists the files of a rename result.
func editedPaths(out map[string]any) []string {
	raw, _ := json.Marshal(out["files"])
	var files []struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(raw, &files)
	paths := make([]string, 0, len(files))
	for _, f := range files {
		if f.Path != "" {
			paths = append(paths, f.Path)
		}
	}
	return paths
}

// alwaysLoad keeps every tool in Claude Code's first prompt. Deferred tools
// cost a ToolSearch turn (about 20k tokens of resent context) before the first
// call, and a tool the agent did not plan for was never loaded at all
// (docs/benchmarks/claude-2026-12-18.md). Thirteen lean schemas cost less.
var alwaysLoad = mcp.Meta{"anthropic/alwaysLoad": true}

func toolAnnotations(name string) *mcp.ToolAnnotations {
	closedWorld := false
	if name == "rename_symbol" || name == "refactor" || name == "resolve_imports" {
		destructive := true
		return &mcp.ToolAnnotations{DestructiveHint: &destructive, OpenWorldHint: &closedWorld}
	}
	return &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closedWorld}
}

// definitions is the only tool catalog. Schemas stay short because a large tool
// list is resent on every model turn after the first call.
func definitions() []definition {
	calls := engineCalls()
	wrap := func(name, description string, schema map[string]any, required ...string) definition {
		base := definition{name: name, call: calls[name]}
		return definition{name: name, description: description, schema: leanSchema(schema, required...), call: func(c context.Context, e *tools.Engine, in map[string]any) (out map[string]any, err error) {
			// One daemon serves every session of a workspace: a panic in a
			// tool must fail that call, not disconnect all of them.
			defer func() {
				if r := recover(); r != nil {
					slog.Error("tool panicked", "tool", name, "panic", r, "stack", string(debug.Stack()))
					out, err = nil, core.NewError(core.InternalError, fmt.Sprintf("%s failed unexpectedly (%v); the server keeps running", name, r))
				}
			}()
			if err := requireArguments(name, required, in); err != nil {
				return nil, err
			}
			if path, ok := in["path"].(string); ok && e != nil && e.WS != nil {
				in["path"] = e.WS.Normalize(path)
			}
			// Reads continue past a warm-up limit and come back marked
			// incomplete; rename has no report and still fails closed.
			finish := func(map[string]any) {}
			if name != "rename_symbol" && name != "refactor" {
				c, finish = tools.WithWarmReport(c)
			}
			// check_errors briefly shows the servers the committed content
			// of the changed files; no other tool may read through that.
			if name != "check_errors" && name != "review_changes" && !(name == "rename_symbol" && in["uses_only"] == true) && e != nil {
				e.OverlayMu.RLock()
				defer e.OverlayMu.RUnlock()
			}
			if name == "find_references" {
				out, err = referenceLines(c, e, base, in)
			} else {
				prepareRelationInput(name, in)
				out, err = base.call(c, e, in)
			}
			if err == nil {
				finish(out)
			}
			return out, err
		}}
	}
	position := map[string]any{
		"path":   leanString("Workspace-relative file."),
		"line":   leanInt("One-based line."),
		"name":   leanString("Identifier on the line, e.g. Lang in s.Lang()."),
		"column": leanInt("Only if name repeats."),
	}
	return []definition{
		wrap("search_symbols", "Find declarations by exact identifier.", map[string]any{
			"query":          leanString("Exact identifier, not an English word."),
			"include_source": leanBool("Include source only when exactly one declaration matches."),
			"limit":          leanInt("Maximum matches."),
		}, "query"),
		wrap("get_definition", "Resolve a call to its declaration by path and name.", position, "path", "name"),
		wrap("find_references", "Every use, including tests and aliases, sorted by path and line. Same-named symbols omitted.", map[string]any{
			"path":        leanString("File containing the declaration."),
			"symbol_path": leanString("Symbol name inside that file."),
		}, "path", "symbol_path"),
		wrap("get_incoming_calls", "Direct callers of this declaration. For all uses see find_references.", map[string]any{
			"path":        leanString("File containing the declaration."),
			"symbol_path": leanString("Symbol name inside that file; Go method as Type.Method."),
		}, "path", "symbol_path"),
		wrap("find_implementations", "All implementers, including aliases and inherited implementations.", map[string]any{
			"path":        leanString("File declaring the interface."),
			"symbol_path": leanString("Interface name inside that file."),
		}, "path", "symbol_path"),
		wrap("rename_symbol", "Rename everywhere. For migration to an existing Go function use uses_only=true.", map[string]any{
			"path":        leanString("File containing the declaration."),
			"symbol_path": leanString("Symbol name inside that file."),
			"new_name":    leanString("New name."),
			"uses_only":   leanBool("Go: redirect uses to an existing function in the same file. Keep both declarations."),
			"apply":       leanBool("Write changes. Default preview."),
		}, "symbol_path", "new_name"),
		wrap("describe_symbol", "Signature, type, docs and members, including library types.", map[string]any{
			"path": leanString("File."),
			"name": leanString("Identifier."),
			"line": leanInt("Line, if name repeats."),
		}, "path", "name"),
		wrap("file_outline", "Declarations of one file with line ranges.", map[string]any{
			"path": leanString("File."),
		}, "path"),
		wrap("check_errors", "Type and vet errors in Git changes and importers, or given paths. Flags stale answers.", map[string]any{
			"refresh_context": leanBool("Recheck recent queries on this connection (default true)."),
			"paths":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Default: changed files."},
		}),
		wrap("refactor", "Language-server fixes: implement interface, extract, organize imports (missing imports: resolve_imports). No action: list for a line (no line: file). action: apply one.", map[string]any{
			"path":     leanString("File."),
			"line":     leanInt("Line."),
			"name":     leanString("Identifier on the line."),
			"end_line": leanInt("Range end."),
			"action":   leanString("Number or title."),
		}, "path"),
		wrap("follow_definition", "Follow getters, wrappers, aliases and re-exports to the implementation body. One line per hop.", map[string]any{
			"path": leanString("File with the call."),
			"name": leanString("Called name, e.g. query in c.req.query('q')."),
			"line": leanInt("Line of the call."),
		}, "path", "name"),
		wrap("resolve_imports", "Find project exports and add all missing imports in file style with apply=true. Lists ambiguous modules.", map[string]any{
			"path":  leanString("File that needs the imports."),
			"names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Names to import."},
			"apply": leanBool("Write the lines into the file. False only lists them."),
		}, "path", "names"),
		wrap("review_changes", "Review your diff vs HEAD (Go, TypeScript, Python): new errors, unchanged uses, implementations and tests of edited or removed declarations.", map[string]any{
			"limit": leanInt("Findings (default 50, max 200)."),
		}),
	}
}

// referenceLines returns every matching line. A file list hid function-value
// uses such as "return FirstUpper", and past 40 hits it hid the lines an edit
// has to change. The readable renderer keys off relation_view=lines.
func referenceLines(c context.Context, e *tools.Engine, base definition, in map[string]any) (map[string]any, error) {
	delete(in, "reference_view")
	in["relation_view"] = "lines"
	return base.call(c, e, in)
}

// argumentExamples fill the example call of a missing-argument error.
var argumentExamples = map[string]string{
	"path": `"src/utils/url.ts"`, "symbol_path": `"mergePath"`, "name": `"mergePath"`, "query": `"mergePath"`,
	"new_name": `"joinPath"`, "names": `["Context"]`,
}

// requireArguments rejects a call that lacks a required argument with the
// list and an example call. Claude Code can call a deferred MCP tool before
// its schema is loaded; the engine's own message named internal parameters
// (symbol_id) and the agent fell back to rg.
func requireArguments(tool string, required []string, in map[string]any) error {
	var missing []string
	for _, name := range required {
		v, ok := in[name]
		if s, isString := v.(string); !ok || v == nil || isString && strings.TrimSpace(s) == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	example := make([]string, 0, len(required))
	for _, name := range required {
		value := argumentExamples[name]
		if value == "" {
			value = `"..."`
		}
		example = append(example, name+"="+value)
	}
	return core.NewError(core.InvalidArgument, fmt.Sprintf("%s needs %s, e.g. %s(%s)", tool, strings.Join(missing, " and "), tool, strings.Join(example, ", ")))
}

func leanSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func leanString(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func leanBool(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

func leanInt(description string) map[string]any {
	return map[string]any{"type": "integer", "minimum": 1, "description": description}
}

// definition binds MCP metadata to an engine operation.
type definition struct {
	name, description string
	schema            map[string]any
	call              func(context.Context, *tools.Engine, map[string]any) (map[string]any, error)
}

// engineCalls binds each public tool name to its engine operation. The
// public description and schema are in definitions().
func engineCalls() map[string]func(context.Context, *tools.Engine, map[string]any) (map[string]any, error) {
	return map[string]func(context.Context, *tools.Engine, map[string]any) (map[string]any, error){
		"search_symbols": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.SearchSymbols(c, i)
		},
		"get_definition": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.Definition(c, i)
		},
		"find_references":      relation("find_references", "textDocument/references", "references"),
		"get_incoming_calls":   hierarchy("get_incoming_calls"),
		"find_implementations": relation("find_implementations", "textDocument/implementation", "implementation"),
		"rename_symbol": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.RenameSymbol(c, i)
		},
		"describe_symbol": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.DescribeSymbol(c, i)
		},
		"file_outline": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.FileOutline(c, i)
		},
		"review_changes": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.ReviewChanges(c, i)
		},
		"check_errors": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.CheckErrors(c, i)
		},
		"follow_definition": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.FollowDefinition(c, i)
		},
		"resolve_imports": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.ResolveImports(c, i)
		},
		"refactor": func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
			return e.Refactor(c, i)
		},
	}
}

func relation(name, method, cap string) func(context.Context, *tools.Engine, map[string]any) (map[string]any, error) {
	return func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
		return e.Relationship(c, name, method, cap, i)
	}
}

func hierarchy(name string) func(context.Context, *tools.Engine, map[string]any) (map[string]any, error) {
	return func(c context.Context, e *tools.Engine, i map[string]any) (map[string]any, error) {
		return e.Hierarchy(c, name, i)
	}
}

func objectSchema() map[string]any { return map[string]any{"type": "object"} }

// Text-only mode sends JSON in content without a duplicate structuredContent.
func resultWithFormat(v map[string]any, isError bool, format string) *mcp.CallToolResult {
	b, _ := json.Marshal(v)
	out := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(b)}}, IsError: isError}
	if format == "both" {
		out.StructuredContent = v
	}
	return out
}

func outputSchemaForFormat(format string) any {
	if format != "both" {
		return nil
	}
	return objectSchema()
}

// readableError is the error an agent reads in readable mode: the code, the
// message, and the next step that can actually change the answer.
func readableError(tool string, err error) string {
	code, message := core.InternalError, fmt.Sprint(err)
	var app *core.AppError
	if errors.As(err, &app) {
		code, message = app.Code, app.Message
	}
	// Language servers attach stack traces ("    at Object.ThrowNoProject
	// ...") that cost context and say nothing the agent can act on.
	if cut := strings.Index(message, "\n    at "); cut >= 0 {
		message = message[:cut]
	}
	text := fmt.Sprintf("Error (%s): %s", code, message)
	if next := errorNextStep(tool, code); next != "" {
		text += "\nNext: " + next
	}
	return text + "\n"
}

func errorNextStep(tool string, code core.ErrorCode) string {
	switch code {
	case core.SymbolNotFound:
		if tool == "get_definition" {
			return "name must be an identifier written in path. If the file is unknown, call search_symbols(query=name)."
		}
		return "symbol_path is the name declared in path (Go methods as Type.Method). If the declaring file is unknown, call search_symbols(query=name)."
	case core.AmbiguousSymbol:
		return "pass path as the declaring file to choose one."
	case core.LanguageServerNotFound:
		return "install the language server, or register codeveloce-mcp with --auto-install-lsp. Use rg for this question meanwhile."
	case core.LanguageServerStartFailed, core.LSPServerCrashed:
		return "the language server is unavailable; use rg and tests for this question."
	case core.RequestTimeout:
		return "the language server may still be loading the project; retry once."
	case core.InvalidPath:
		return "path must be an existing file, relative to the workspace root."
	case core.IncompleteSearch:
		return "the language server could not answer for every file; use rg for this question."
	case core.MethodNotSupported, core.UnsupportedLanguage:
		return "this language server cannot answer it; use rg."
	}
	return ""
}

func errorObject(err error) map[string]any {
	if e, ok := err.(*core.AppError); ok {
		return map[string]any{"code": e.Code, "message": e.Message, "language": e.Language, "method": e.Method}
	}
	return map[string]any{"code": core.InternalError, "message": fmt.Sprint(err)}
}
