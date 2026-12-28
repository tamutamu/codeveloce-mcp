package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

// A project-wide semantic rename may update hundreds of locations. Repeating
// each replacement string and complete range in the MCP response is usually
// wasted model context when the agent first wants to know which files change.
// All edits have already passed the exact workspaceEditPlan validation.
// Keep the complete preview available via preview_detail=full or
// rename_symbol(result_detail=full) for deliberate auditing.
func compactRenamePreview(result map[string]any) map[string]any {
	files, ok := result["files"].([]fileEditPreview)
	if !ok {
		return result
	}
	const inlineEditLimit = 12
	const samplePerFile = 2
	const maxTotalSamples = 12
	totalEdits := 0
	for _, file := range files {
		totalEdits += len(file.Edits)
	}
	if totalEdits <= inlineEditLimit {
		return result
	}
	summaries := make([]map[string]any, 0, len(files))
	sampled := 0
	for _, file := range files {
		entry := map[string]any{
			"path":       file.Path,
			"edit_count": len(file.Edits),
		}
		if len(file.Edits) > 0 {
			entry["first_line"] = file.Edits[0].Range.Start.Line
			entry["last_line"] = file.Edits[len(file.Edits)-1].Range.Start.Line
		}
		budget := samplePerFile
		if remaining := maxTotalSamples - sampled; budget > remaining {
			budget = remaining
		}
		if budget > len(file.Edits) {
			budget = len(file.Edits)
		}
		if budget > 0 {
			entry["sample_edits"] = file.Edits[:budget]
			sampled += budget
		}
		if omitted := len(file.Edits) - budget; omitted > 0 {
			entry["omitted_edits"] = omitted
		}
		summaries = append(summaries, entry)
	}
	result["files"] = summaries
	result["preview_detail"] = "summary"
	result["preview_truncated"] = true
	result["sample_edit_count"] = sampled
	result["full_preview_available"] = "rename_symbol(apply=false, result_detail=full)"
	return result
}

// RenameSymbol asks the selected language server to compute a semantic rename.
// It is preview-only unless apply=true. The server never computes replacements
// itself; it only validates and optionally applies the returned WorkspaceEdit.
func (e *Engine) RenameSymbol(ctx context.Context, in map[string]any) (map[string]any, error) {
	if in["uses_only"] == true {
		return e.migrateUses(ctx, in)
	}
	resultDetail := stringVal(in, "result_detail")
	if resultDetail != "" && resultDetail != "summary" && resultDetail != "full" {
		return nil, core.NewError(core.InvalidArgument, "result_detail must be summary or full")
	}
	newName := stringVal(in, "new_name")
	if strings.TrimSpace(newName) == "" {
		return nil, core.NewError(core.InvalidArgument, "new_name must be a non-empty string")
	}
	p, s, d, pos, err := e.target(ctx, in)
	if err != nil {
		return nil, err
	}
	caps := s.Capabilities()
	if !caps.Rename {
		return nil, e.unsupported(p, "textDocument/rename")
	}

	positionParams := map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: d.URI}, "position": pos}
	var preparation map[string]any
	if caps.PrepareRename {
		callCtx, cancel := e.callContext(ctx)
		var raw json.RawMessage
		err := s.Request(callCtx, "textDocument/prepareRename", positionParams, &raw)
		cancel()
		if err != nil {
			return nil, err
		}
		preparation, err = renamePreparation(d.Text, raw, caps.PositionEncoding)
		if err != nil {
			return nil, err
		}
	}

	// gopls, tsserver, and Pyright may not include unopened project files in rename
	// immediately after the first didOpen. Warm only source files that contain
	// the old symbol spelling; the language server still computes every edit.
	// The filesystem scan is bounded and fails closed instead of accepting a
	// potentially partial semantic rename.
	oldName := e.renameWarmName(in, d.Text, preparation)
	if p.SessionKey == "go" || p.SessionKey == "typescript-javascript" || p.SessionKey == "python" {
		name := oldName
		if name != "" {
			if p.SessionKey == "typescript-javascript" {
				_, err = e.warmOutsideProject(ctx, p, s, d, name)
			} else {
				err = e.warmProjectSymbolCandidates(ctx, p, s, name)
			}
			if err != nil {
				return nil, err
			}
			if err := e.primeProjectOnce(ctx, p, s, d, pos); err != nil {
				return nil, err
			}
		}
	}

	callCtx, cancel := e.callContext(ctx)
	var edit protocol.WorkspaceEdit
	err = s.Request(callCtx, "textDocument/rename", map[string]any{
		"textDocument": protocol.TextDocumentIdentifier{URI: d.URI},
		"position":     pos,
		"newName":      newName,
	}, &edit)
	cancel()
	if err != nil {
		return nil, err
	}
	plan, files, editCount, err := e.workspaceEditPlan(edit, caps.PositionEncoding)
	if err != nil {
		return nil, err
	}
	result := map[string]any{"old_name": oldName, "new_name": newName, "applied": false, "file_count": len(files), "edit_count": editCount, "files": files}
	if preparation != nil {
		result["prepare"] = preparation
	}
	// Comment and string spellings in the files the server edited are
	// rewritten too (mentions=false keeps the pure LSP edit).
	mentionHits := map[string]int{}
	if mentionsOn, ok := in["mentions"].(bool); !ok || mentionsOn {
		var mentions []renameMention
		for i := range plan {
			updated, found := renameMentions(p.SessionKey, plan[i].path, plan[i].updated, oldName, newName)
			if len(found) == 0 {
				continue
			}
			plan[i].updated = updated
			for _, m := range found {
				mentionHits[renameLineKey(m.Path, m.Line)] += m.hits
			}
			mentions = append(mentions, found...)
		}
		if len(mentions) > 0 {
			shown := mentions
			if len(shown) > renameLeftoverLimit {
				shown = shown[:renameLeftoverLimit]
			}
			result["mentions"] = map[string]any{"count": len(mentions), "lines": shown}
		}
	}
	if p.SessionKey == "go" && oldName != "" {
		var tagged []string
		count := 0
		for _, rw := range e.goBuildTagRewrites(s.Root(), oldName, newName, plan) {
			plan = append(plan, rw.file)
			tagged = append(tagged, rw.file.path)
			for line, n := range rw.hits {
				mentionHits[renameLineKey(rw.file.path, line)] += n
				count += n
			}
		}
		if len(tagged) > 0 {
			result["build_tag_edits"] = map[string]any{"count": count, "paths": tagged}
		}
	}
	// A plain word (path, name) is spelled on thousands of unrelated lines;
	// listing them sent nothing an agent could act on.
	if identifierShaped(oldName) {
		if leftovers, ok := e.renameLeftovers(ctx, p, s.Root(), oldName, files, mentionHits, nil); ok {
			result["not_renamed"] = leftovers
		}
	}
	apply, _ := in["apply"].(bool)
	if !apply {
		if resultDetail == "full" {
			return result, nil
		}
		return compactRenamePreview(result), nil
	}
	// keep_original: the caller checks the written files and, for those with
	// errors, asks DiagnosticsWithContent with the content replaced here.
	if in["keep_original"] == true {
		originals := make(map[string][]byte, len(plan))
		for _, f := range plan {
			originals[f.path] = f.original
		}
		result["original_contents"] = originals
	}
	warnings, err := e.applyWorkspaceEditPlan(ctx, plan)
	if err != nil {
		return nil, err
	}
	result["applied"] = true
	result["changed_lines"] = renameChangedLines(plan)
	if len(warnings) > 0 {
		result["warnings"] = warnings
	}
	if stringVal(in, "result_detail") == "summary" {
		return compactAppliedRename(result), nil
	}
	return result, nil
}

// Once an edit has been applied, agents only need the changed file names,
// counts and warnings. The read-only preview retains full edit inspection.
func compactAppliedRename(result map[string]any) map[string]any {
	files, ok := result["files"].([]fileEditPreview)
	if !ok {
		return result
	}
	summaries := make([]map[string]any, 0, len(files))
	for _, file := range files {
		summaries = append(summaries, map[string]any{
			"path": file.Path, "edit_count": len(file.Edits),
		})
	}
	result["files"] = summaries
	result["result_detail"] = "summary"
	return result
}

func (e *Engine) renameWarmName(in map[string]any, text []byte, preparation map[string]any) string {
	if preparation != nil {
		if placeholder, _ := preparation["placeholder"].(string); placeholder != "" {
			return placeholder
		}
		if r, ok := preparation["range"].(core.Range); ok {
			start, startErr := byteOffsetAtCorePosition(text, r.Start)
			end, endErr := byteOffsetAtCorePosition(text, r.End)
			if startErr == nil && endErr == nil && start < end && end <= len(text) {
				return string(text[start:end])
			}
		}
	}
	return e.targetWarmName(in)
}

func renamePreparation(text []byte, raw json.RawMessage, encoding string) (map[string]any, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, core.NewError(core.InvalidArgument, "language server does not allow rename at the target")
	}
	var direct protocol.Range
	if json.Unmarshal(trimmed, &direct) == nil {
		var probe map[string]json.RawMessage
		if json.Unmarshal(trimmed, &probe) == nil && probe["start"] != nil && probe["end"] != nil {
			converted, err := rangeFromText(text, direct, encoding)
			if err != nil {
				return nil, err
			}
			return map[string]any{"range": converted}, nil
		}
	}
	var options struct {
		Range           *protocol.Range `json:"range,omitempty"`
		Placeholder     string          `json:"placeholder,omitempty"`
		DefaultBehavior bool            `json:"defaultBehavior,omitempty"`
	}
	if err := json.Unmarshal(trimmed, &options); err != nil {
		return nil, core.WithCause(core.InternalError, "invalid prepareRename response", err)
	}
	out := map[string]any{}
	if options.Range != nil {
		converted, err := rangeFromText(text, *options.Range, encoding)
		if err != nil {
			return nil, err
		}
		out["range"] = converted
	}
	if options.Placeholder != "" {
		out["placeholder"] = options.Placeholder
	}
	if options.DefaultBehavior {
		out["default_behavior"] = true
	}
	if len(out) == 0 {
		return nil, core.NewError(core.InvalidArgument, "language server returned an unusable prepareRename response")
	}
	return out, nil
}

// renameChangedLineLimit lines of the written files are quoted. Without them
// the agent ran git diff after every applied rename to see what changed.
const renameChangedLineLimit = 40

// renameChangedLines lists the lines a rename rewrote, as they read now. A
// rename never adds or removes lines, so lines are compared by number; a file
// whose line count changed is listed by path only.
func renameChangedLines(plan []plannedEditFile) map[string]any {
	lines := make([]map[string]any, 0)
	count := 0
	for _, f := range plan {
		before := bytes.Split(f.original, []byte("\n"))
		after := bytes.Split(f.updated, []byte("\n"))
		if len(before) != len(after) {
			count++
			if len(lines) < renameChangedLineLimit {
				lines = append(lines, map[string]any{"path": f.path})
			}
			continue
		}
		for i := range after {
			if bytes.Equal(before[i], after[i]) {
				continue
			}
			count++
			if len(lines) < renameChangedLineLimit {
				lines = append(lines, map[string]any{"path": f.path, "line": i + 1, "text": clipLine(after[i])})
			}
		}
	}
	return map[string]any{"count": count, "lines": lines}
}
