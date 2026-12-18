package mcpserver

import (
	"encoding/json"
	"fmt"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"sort"
	"strings"
)

// renderAppliedRename puts the next step ahead of the file list. The line list
// made the model search those kept names again, which cost more than the rename.
func renderAppliedRename(data map[string]any) (string, bool) {
	if data["applied"] != true {
		return "", false
	}
	if data["uses_only"] == true {
		var message strings.Builder
		fmt.Fprintf(&message, "Go usage migration applied. %v -> %v, %v edits in %v files. Both declarations kept. ", data["old_name"], data["new_name"], data["edit_count"], data["file_count"])
		if count, ok := data["remaining_count"].(int); ok && data["remaining_unknown"] != true {
			fmt.Fprintf(&message, "%d remaining uses after writing.", count)
		} else {
			message.WriteString("Remaining uses unverified. Run find_references.")
		}
		if files, ok := data["files"].([]map[string]any); ok {
			for _, f := range files {
				fmt.Fprintf(&message, "\n%v (%v)", f["path"], f["edit_count"])
			}
		} else if data["files"] != nil {
			return "", false
		}
		for _, key := range []string{"remaining", "warnings", "meta"} {
			if data[key] != nil {
				raw, err := json.Marshal(data[key])
				if err != nil {
					return "", false
				}
				fmt.Fprintf(&message, "\n%s: %s", key, raw)
			}
		}
		return message.String(), true
	}
	// The changed lines, the same-named lines left alone and the docs still
	// naming it are quoted: given counts and paths, agents ran git diff and
	// grep to see them, one or two more turns per rename
	// (docs/benchmarks/claude-2026-12-18.md).
	var message strings.Builder
	fmt.Fprintf(&message, "Edits are already written: %v edit(s) in %v file(s).", data["edit_count"], data["file_count"])
	if n := notRenamedCount(data["mentions"]); n > 0 {
		// Doc comments and test titles that spell the old name were left
		// behind by the LSP rename; agents grepped and sed-edited them.
		fmt.Fprintf(&message, " Comments and strings naming it in the edited files were updated too (%d lines).", n)
	}
	if tagged, _ := data["build_tag_edits"].(map[string]any); tagged != nil {
		// gopls does not load files behind build tags; their calls were
		// rewritten as text (agents otherwise sed-edited them and ran
		// `go vet -tags … ./...` for minutes).
		fmt.Fprintf(&message, " Uses in files behind build tags, which the language server does not load, were rewritten too (%d).", notRenamedCount(tagged))
	}
	message.WriteString("\n")
	if changed, _ := data["changed_lines"].(map[string]any); changed != nil && notRenamedCount(changed) > 0 {
		message.WriteString("Changed lines, as written now:\n")
		writeQuotedLines(&message, changed)
	} else {
		for _, f := range fileSummaries(data["files"]) {
			fmt.Fprintf(&message, "%v (%v)\n", f["path"], f["edit_count"])
		}
	}
	// The leftover scan is a whole-project text search for the old name.
	// Saying so, and saying it when nothing is left, is what stops the agent
	// from grepping again after the rename (claude-fastapi-v8: every session
	// re-ran grep, and zsh's unquoted --include=*.py cost one more turn).
	left, _ := data["not_renamed"].(map[string]any)
	old := fmt.Sprint(data["old_name"])
	if left != nil {
		n := notRenamedCount(left)
		scope := "Text search of every source file in the project"
		if left["incomplete"] == true {
			scope = "Partial text search (the project exceeded the scan limit)"
		}
		switch {
		case n == 0 && left["incomplete"] != true:
			fmt.Fprintf(&message, "%s: no source line still spells %s.", scope, old)
		case n == 0:
			fmt.Fprintf(&message, "%s: no line found still spelling %s.", scope, old)
		default:
			fmt.Fprintf(&message, "%s: these %d line(s) still spell %s and were not renamed, because the language server did not resolve them to this symbol (same-named declarations and their uses).", scope, n, old)
			if left["incomplete"] != true {
				message.WriteString(" No other source line spells it.")
			}
		}
		if others := notRenamedCount(map[string]any{"count": left["other_declarations"]}); others > 0 {
			fmt.Fprintf(&message, " %d more line(s) use other declarations of the same name in files the server loaded.", others)
		}
		if quotedLinesHave(left, "build_tag") {
			message.WriteString(" A line marked build tag is in a file the server does not load and may be a real use to edit by hand.")
		}
		message.WriteString("\n")
		writeQuotedLines(&message, left)
	}
	if docs, _ := left["docs"].(map[string]any); docs != nil {
		// No server renames prose; agents grepped for it after every rename.
		fmt.Fprintf(&message, "Docs still naming it, not edited: %v line(s) in %v file(s).\n", docs["count"], docs["file_count"])
		writeQuotedLines(&message, docs)
		if shown := len(quotedLines(docs)); shown < notRenamedCount(docs) {
			paths := stringItems(docs["paths"])
			if fmt.Sprint(len(paths)) != fmt.Sprint(docs["file_count"]) {
				paths = append(paths, "…")
			}
			fmt.Fprintf(&message, "Files: %s\n", strings.Join(paths, ", "))
		}
	}
	return strings.TrimRight(message.String(), "\n"), true
}

// quotedLines decodes a {lines: [{path, line, text}]} report.
func quotedLines(raw any) []map[string]any {
	body, _ := raw.(map[string]any)
	encoded, err := json.Marshal(body["lines"])
	if err != nil {
		return nil
	}
	var lines []map[string]any
	if json.Unmarshal(encoded, &lines) != nil {
		return nil
	}
	return lines
}

func quotedLinesHave(raw any, key string) bool {
	for _, line := range quotedLines(raw) {
		if line[key] == true {
			return true
		}
	}
	return false
}

// referenceMentionLines caps the non-use lines quoted after a reference
// list; past it only their count is given.
const referenceMentionLines = 8

// writeReferenceMentions states what a text search finds beyond the
// references: agents grepped for it after a complete list, one turn each
// (claude-fastapi-final, fastapi-kwarg).
func writeReferenceMentions(out *strings.Builder, mentions map[string]any) {
	name := fmt.Sprint(mentions["name"])
	scope := "Text search of every source file in the project"
	if mentions["incomplete"] == true {
		scope = "Partial text search (the project exceeded the scan limit)"
	}
	n := notRenamedCount(mentions)
	switch {
	case n == 0 && mentions["incomplete"] == true:
		fmt.Fprintf(out, "%s: no other line found spelling %s.", scope, name)
	case n == 0:
		fmt.Fprintf(out, "%s: no other line spells %s.", scope, name)
	case n <= referenceMentionLines:
		fmt.Fprintf(out, "%s: %d other line(s) spell %s and are not uses of this symbol (same-named symbols, comments, strings):", scope, n, name)
	default:
		fmt.Fprintf(out, "%s: %d other lines spell %s and are not uses of this symbol (same-named symbols, comments, strings); not listed.", scope, n, name)
	}
	if others := notRenamedCount(map[string]any{"count": mentions["other_declarations"]}); others > 0 {
		fmt.Fprintf(out, " %d more line(s) use other declarations of the same name.", others)
	}
	out.WriteString("\n")
	if n > 0 && n <= referenceMentionLines {
		writeQuotedLines(out, mentions)
	}
	if docs, _ := mentions["docs"].(map[string]any); docs != nil {
		fmt.Fprintf(out, "Docs naming it: %v line(s) in %v file(s).\n", docs["count"], docs["file_count"])
		writeQuotedLines(out, docs)
	} else if mentions["incomplete"] != true {
		out.WriteString("No doc file (.md, .rst, .adoc, .txt) names it.\n")
	}
}

// writeQuotedLines prints path:line: text, then how many were not quoted.
func writeQuotedLines(out *strings.Builder, raw any) {
	lines := quotedLines(raw)
	for _, line := range lines {
		if line["line"] == nil {
			fmt.Fprintf(out, "  %v\n", line["path"])
			continue
		}
		mark := ""
		if line["build_tag"] == true {
			mark = " [build tag]"
		}
		fmt.Fprintf(out, "  %v:%v:%s %v\n", line["path"], line["line"], mark, line["text"])
	}
	if more := notRenamedCount(raw) - len(lines); more > 0 && len(lines) > 0 {
		fmt.Fprintf(out, "  (%d more)\n", more)
	}
}

// fileSummaries decodes the per-file edit counts of a rename.
func fileSummaries(raw any) []map[string]any {
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var files []map[string]any
	if json.Unmarshal(encoded, &files) != nil {
		return nil
	}
	return files
}

// renderRenamePreview withholds the edit list. Showing sample edits made the
// model re-read those files before applying, which cost more than the rename.
func renderRenamePreview(data map[string]any) (string, bool) {
	applied, ok := data["applied"].(bool)
	if !ok || applied {
		return "", false
	}
	mentions := ""
	if n := notRenamedCount(data["mentions"]); n > 0 {
		mentions = fmt.Sprintf(", plus %d comment/string lines naming it in those files", n)
	}
	return fmt.Sprintf("Preview only: %v edits in %v files%s. Call again with apply=true to write them.\n", data["edit_count"], data["file_count"], mentions), true
}

func notRenamedCount(raw any) int {
	body, _ := raw.(map[string]any)
	switch n := body["count"].(type) {
	case int:
		return n
	case float64:
		return int(n)
	default:
		return len(notRenamedPaths(raw))
	}
}

func notRenamedPaths(raw any) []string {
	body, _ := raw.(map[string]any)
	encoded, err := json.Marshal(body["lines"])
	if err != nil {
		return []string{}
	}
	var lines []map[string]any
	if json.Unmarshal(encoded, &lines) != nil {
		return []string{}
	}
	seen := map[string]bool{}
	paths := make([]string, 0)
	for _, item := range lines {
		path, _ := item["path"].(string)
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

// Optional presentation for code-reading agents. The semantic resolution
// remains entirely in the LSP adapter; this only renders source already
// returned by the requested LSP-backed operation.
func renderAgentSourceResponse(name string, data map[string]any) (string, bool) {
	key := ""
	switch name {
	case "get_definition", "find_references", "find_implementations":
		key = "locations"
	case "get_incoming_calls":
		key = "calls"
	case "search_symbols":
		key = "symbols"
	default:
		return "", false
	}
	bytes, err := json.Marshal(data[key])
	if err != nil {
		return "", false
	}
	var items []map[string]any
	if err := json.Unmarshal(bytes, &items); err != nil {
		return "", false
	}

	var output strings.Builder
	// Avoid repeating the same LSP declaration source in one readable reply.
	// This map exists only during response rendering.
	seenMembers := map[string]string{}
	seenSource := make(map[string]string)
	fmt.Fprintf(&output, "## %s — %d result(s)\n", name, len(items))
	if total, ok := data["total_matches"].(int); ok {
		fmt.Fprintf(&output, "Total semantic matches: %d\n", total)
	}
	if total, ok := data["total_symbols"].(int); ok {
		fmt.Fprintf(&output, "Total file declarations: %d\n", total)
	}
	truncated := false
	if meta, ok := data["meta"]; ok {
		raw, _ := json.Marshal(meta)
		var parsed map[string]any
		_ = json.Unmarshal(raw, &parsed)
		if warnings, ok := parsed["warnings"].([]any); ok {
			for _, warning := range warnings {
				if text, ok := warning.(string); ok && text != "" {
					fmt.Fprintf(&output, "Incomplete: %s\n", text)
				}
			}
		}
		if parsed["truncated"] == true {
			truncated = true
			fmt.Fprintf(&output, "Results truncated at %d; pass a higher limit (e.g. limit=%d) only if the task needs every hit.\n", len(items), 2*len(items))
		}
	}
	if name == "get_definition" && data["name_missing"] == true && renderCallsOnLine(&output, data) {
		return output.String(), true
	}
	if len(items) == 0 {
		if text, ok := emptyRelationText(name); ok {
			output.WriteString(text)
			return output.String(), true
		}
	}
	if name == "get_definition" && !truncated && renderCallsOnLine(&output, data) {
		// The calls on the line answer the question; the declaration of the
		// passed name follows for reference.
	} else if name == "get_definition" && !truncated {
		if itemsHaveSource(items) {
			output.WriteString("This is the body the call runs.\n")
		} else {
			output.WriteString("This is the declaration the call runs.\n")
		}
	}
	if name == "find_implementations" && !truncated {
		if itemsHaveSource(items) && !itemsOmitSource(items) {
			output.WriteString("These class bodies implement the interface, including through a base type.\n")
		} else {
			output.WriteString("Each result implements the queried type, including through a base type or import alias.\n")
		}
	}
	if name == "find_references" {
		// Codex called the tool three times when the reply sounded like an
		// unfinished edit checklist. Treat a complete list as the final answer.
		// A truncated list keeps the same compact path:line form.
		if truncated {
			// The truncation line above already says how to get the rest.
		} else if metaIndicatesComplete(data) {
			output.WriteString("Complete sorted list of every use site, including tests and aliased imports. Same-named symbols omitted.\n")
		} else {
			output.WriteString("Sorted use sites found, including tests and aliased imports. Same-named symbols omitted. The list may miss uses; see the Incomplete note.\n")
		}
		type referenceLine struct {
			path string
			line int
			text string
		}
		locations := make([]referenceLine, 0, len(items))
		for _, item := range items {
			path, _ := item["path"].(string)
			if path == "" {
				path, _ = data["path"].(string)
			}
			line, _ := sourceItemPosition(item)
			if path == "" || line <= 0 {
				continue
			}
			preview, _ := item["preview"].(string)
			first, rest, _ := strings.Cut(preview, "\n")
			text := fmt.Sprintf("%s:%d", path, line)
			if first = strings.TrimSpace(first); first != "" {
				text += ": " + first
			}
			// The rest of a multi-line call, numbered so an edit can address it.
			if rest != "" {
				for i, more := range strings.Split(rest, "\n") {
					text += fmt.Sprintf("\n    %d: %s", line+i+1, strings.TrimSpace(more))
				}
			}
			// The lines around a use, when the list has only a few
			// (relation_preview.go attachUseContext).
			for _, around := range stringItems(item["context"]) {
				text += "\n    " + around
			}
			locations = append(locations, referenceLine{path: path, line: line, text: text})
		}
		sort.SliceStable(locations, func(i, j int) bool {
			if locations[i].path != locations[j].path {
				return locations[i].path < locations[j].path
			}
			return locations[i].line < locations[j].line
		})
		seenLine := make(map[string]bool, len(locations))
		for _, location := range locations {
			key := fmt.Sprintf("%s:%d", location.path, location.line)
			if seenLine[key] {
				continue
			}
			seenLine[key] = true
			output.WriteString(location.text)
			output.WriteByte('\n')
		}
		// A short list comes with the declaration being changed.
		if decl, _ := data["declaration"].(map[string]any); decl != nil {
			fmt.Fprintf(&output, "Declaration (not a use), %v:%v-%v:\n", decl["path"], decl["start"], decl["end"])
			for _, line := range stringItems(decl["lines"]) {
				output.WriteString("    " + line + "\n")
			}
		}
		if mentions, _ := data["text_mentions"].(map[string]any); mentions != nil && !truncated {
			writeReferenceMentions(&output, mentions)
		}
		// An aliased import is two hits on one line; the header counts the
		// lines the agent reads so the two numbers agree.
		rendered := output.String()
		header := fmt.Sprintf("## %s — %d result(s)\n", name, len(items))
		if strings.HasPrefix(rendered, header) {
			output.Reset()
			fmt.Fprintf(&output, "## %s — %d line(s)\n", name, len(seenLine))
			output.WriteString(rendered[len(header):])
		}
	}
	if name == "get_incoming_calls" && !truncated {
		output.WriteString("These functions and methods call it. Tests and other uses are in find_references.\n")
	}
	for _, item := range items {
		path, _ := item["path"].(string)
		if path == "" {
			path, _ = data["path"].(string)
		}
		symbolName, _ := item["name"].(string)
		if symbolName == "" {
			symbolName, _ = item["symbol_name"].(string)
		}
		// Implementation locations often carry only a matching line; the class
		// name must still appear in the heading so listing answers can use it.
		if symbolName == "" && name == "find_implementations" {
			if preview, _ := item["preview"].(string); preview != "" {
				symbolName = classNameFromPreview(preview)
			}
			if symbolName == "" {
				if source, _ := item["source"].(string); source != "" {
					symbolName = classNameFromPreview(source)
				}
			}
		}
		kind, _ := item["kind"].(string)
		if path == "" {
			continue
		}
		if name == "find_references" {
			source, _ := item["source"].(string)
			_, reused := item["source_reused"].(string)
			_, omitted := item["source_omitted"].(string)
			_, unavailable := item["source_unavailable"].(string)
			// A lines-only hit is already in the sorted list above. Repeating
			// its matching line made the model re-check every site. Declaration
			// source still belongs with the location that carries it.
			if source == "" && !reused && !omitted && !unavailable {
				continue
			}
		}
		line, column := sourceItemPosition(item)
		extraCalls := 0
		if name == "get_incoming_calls" {
			if siteLine, siteColumn, count := firstCallSite(item); siteLine > 0 {
				line, column, extraCalls = siteLine, siteColumn, count-1
			}
		}
		switch {
		case line > 0 && column > 0:
			fmt.Fprintf(&output, "\n### %s:%d:%d", path, line, column)
		case line > 0:
			fmt.Fprintf(&output, "\n### %s:%d", path, line)
		default:
			fmt.Fprintf(&output, "\n### %s", path)
		}
		if symbolName != "" {
			fmt.Fprintf(&output, " — %s", symbolName)
		}
		if kind != "" {
			fmt.Fprintf(&output, " (%s)", kind)
		}
		if via, _ := item["via"].(string); via != "" {
			fmt.Fprintf(&output, " via nested %s", via)
		}
		switch {
		case extraCalls == 1:
			output.WriteString(" +1 more call in this caller")
		case extraCalls > 1:
			fmt.Fprintf(&output, " +%d more calls in this caller", extraCalls)
		}
		output.WriteByte('\n')
		if symbolPath, ok := item["symbol_path"].(string); ok && symbolPath != "" {
			fmt.Fprintf(&output, "Symbol path: %s\n", symbolPath)
		}
		if members := stringItems(item["members"]); len(members) > 0 {
			// Repeated class shapes (generated slots, copies) are shown once.
			key := strings.ReplaceAll(strings.Join(members, "\n"), symbolName, "\x00")
			if first, seen := seenMembers[key]; seen && symbolName != "" {
				fmt.Fprintf(&output, "Same members and lines as %s.\n", first)
			} else {
				seenMembers[key] = fmt.Sprintf("%s (%s)", symbolName, path)
				for _, member := range members {
					fmt.Fprintf(&output, "  %s\n", member)
				}
			}
		}
		if raw, ok := item["source_range"].(map[string]any); ok {
			if start, ok := raw["start"].(map[string]any); ok {
				if end, ok := raw["end"].(map[string]any); ok {
					fmt.Fprintf(&output, "Declaration range: %v-%v\n", start["line"], end["line"])
				}
			}
		}
		sourceField := "source"
		if source, ok := item[sourceField].(string); ok && source != "" {
			if key, known := declarationKey(path, item["source_range"]); known {
				if first, duplicated := seenSource[key]; duplicated {
					fmt.Fprintf(&output, "Declaration source already shown at %s (same LSP range).\n", first)
					continue
				}
				seenSource[key] = fmt.Sprintf("%s:%d:%d", path, line, column)
			}
			lang := ""
			switch {
			case strings.HasSuffix(path, ".py"):
				lang = "python"
			case strings.HasSuffix(path, ".go"):
				lang = "go"
			case strings.HasSuffix(path, ".ts"), strings.HasSuffix(path, ".tsx"):
				lang = "typescript"
			case strings.HasSuffix(path, ".js"), strings.HasSuffix(path, ".jsx"):
				lang = "javascript"
			}
			fence := "```"
			for strings.Contains(source, fence) {
				fence += "`"
			}
			fmt.Fprintf(&output, "%s%s\n%s", fence, lang, source)
			if !strings.HasSuffix(source, "\n") {
				output.WriteByte('\n')
			}
			fmt.Fprintf(&output, "%s\n", fence)
			if item["source_truncated"] == true {
				output.WriteString("WARNING: Declaration source truncated by max_lines or byte limit.\n")
			}
		} else if reason, ok := item["source_unavailable"].(string); ok {
			fmt.Fprintf(&output, "Source unavailable: %s\n", reason)
			if preview, ok := item["preview"].(string); ok && preview != "" {
				fmt.Fprintf(&output, "Matching line: %s\n", preview)
			}
		} else if previous, ok := item["source_reused"].(string); ok && previous != "" {
			fmt.Fprintf(&output, "Declaration source already shown at %s (same LSP range).\n", previous)
		} else if _, ok := item["source_omitted"].(string); ok {
			output.WriteString("Source omitted (source_limit); semantic location retained.\n")
		} else if preview, ok := item["preview"].(string); ok {
			// Listing answers already have the class name in the heading; repeating
			// the matching line burned tokens without helping the next action.
			if name == "find_implementations" && symbolName != "" {
				continue
			}
			fmt.Fprintf(&output, "Matching line: %s\n", preview)
		}
	}
	return output.String(), true
}

// classNameFromPreview pulls the TypeScript/Java class identifier from a
// matching line or declaration body when the LSP location has no name field.
func classNameFromPreview(s string) string {
	const marker = "class "
	i := strings.Index(s, marker)
	if i < 0 {
		return ""
	}
	rest := s[i+len(marker):]
	end := 0
	for end < len(rest) {
		c := rest[end]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '$' {
			end++
			continue
		}
		break
	}
	return rest[:end]
}

func itemsHaveSource(items []map[string]any) bool {
	for _, item := range items {
		if source, _ := item["source"].(string); source != "" {
			return true
		}
	}
	return false
}

func itemsOmitSource(items []map[string]any) bool {
	for _, item := range items {
		if item["source_truncated"] == true {
			return true
		}
		if omitted, _ := item["source_omitted"].(string); omitted != "" {
			return true
		}
	}
	return false
}

// declarationKey is local to a single response; it is not a symbol identifier.
func declarationKey(path string, value any) (string, bool) {
	rng, ok := value.(map[string]any)
	if !ok {
		return "", false
	}
	start, ok := rng["start"].(map[string]any)
	if !ok {
		return "", false
	}
	end, ok := rng["end"].(map[string]any)
	if !ok {
		return "", false
	}
	a, okA := start["line"].(float64)
	b, okB := start["column"].(float64)
	c, okC := end["line"].(float64)
	d, okD := end["column"].(float64)
	if !okA || !okB || !okC || !okD {
		return "", false
	}
	return fmt.Sprintf("%s:%g:%g-%g:%g", path, a, b, c, d), true
}

// emptyRelationText replaces the final-answer wording for an empty list. An
// empty reply after a wrong target must send the agent back to the target,
// not tell it to stop.
func emptyRelationText(name string) (string, bool) {
	switch name {
	case "get_definition":
		return "No declaration found at this position. Check that name appears in path; a library symbol may have no source in the workspace.\n", true
	case "find_references":
		return "No use sites found besides the declaration. If uses are expected, check that path is the file declaring symbol_path.\n", true
	case "find_implementations":
		return "No implementing classes found. Check that symbol_path is an interface or base class declared in path.\n", true
	case "get_incoming_calls":
		return "No callers found. Passing it as a value or exporting it is not a call; find_references lists those uses.\n", true
	}
	return "", false
}

func metaIndicatesComplete(data map[string]any) bool {
	meta, ok := data["meta"]
	if !ok {
		return true
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		return true
	}
	var parsed map[string]any
	if json.Unmarshal(raw, &parsed) != nil {
		return true
	}
	if parsed["truncated"] == true {
		return false
	}
	if complete, ok := parsed["complete"].(bool); ok {
		return complete
	}
	return true
}

// firstCallSite returns the first from_range of an incoming call and the
// number of call sites. The caller's own declaration line is not where it
// calls the target.
func firstCallSite(item map[string]any) (int, int, int) {
	raw, err := json.Marshal(item["from_ranges"])
	if err != nil {
		return 0, 0, 0
	}
	var sites []core.Range
	if json.Unmarshal(raw, &sites) != nil || len(sites) == 0 {
		return 0, 0, 0
	}
	return sites[0].Start.Line, sites[0].Start.Column, len(sites)
}

// sourceItemPosition prefers an exact semantic selection position. Compact
// outlines expose only line; never invent column zero as a navigable position.
func sourceItemPosition(item map[string]any) (int, int) {
	if position, ok := item["line"].(float64); ok && position > 0 {
		return int(position), 0
	}
	for _, field := range []string{"selection_range", "range"} {
		r, ok := item[field].(map[string]any)
		if !ok {
			continue
		}
		start, ok := r["start"].(map[string]any)
		if !ok {
			continue
		}
		line, ok := start["line"].(float64)
		if !ok {
			continue
		}
		column, _ := start["column"].(float64)
		return int(line), int(column)
	}
	return 0, 0
}

// renderSearchSymbols lists declarations as path:line — symbol_path (kind),
// the exact values the relation tools take as path and symbol_path.
func renderSearchSymbols(data map[string]any) (string, bool) {
	raw, err := json.Marshal(data["symbols"])
	if err != nil {
		return "", false
	}
	var items []map[string]any
	if json.Unmarshal(raw, &items) != nil {
		return "", false
	}
	var output strings.Builder
	fmt.Fprintf(&output, "## search_symbols — %d result(s)\n", len(items))
	if meta, ok := data["meta"]; ok {
		encoded, _ := json.Marshal(meta)
		var parsed map[string]any
		_ = json.Unmarshal(encoded, &parsed)
		if warnings, ok := parsed["warnings"].([]any); ok {
			for _, warning := range warnings {
				if text, ok := warning.(string); ok && text != "" {
					fmt.Fprintf(&output, "Incomplete: %s\n", text)
				}
			}
		}
		if parsed["truncated"] == true {
			total, _ := data["total_matches"].(int)
			fmt.Fprintf(&output, "Showing %d of %d; pass a more exact query or a higher limit.\n", len(items), total)
		}
	}
	if len(items) == 0 {
		output.WriteString("No declaration with that name in the workspace. The query must be an exact identifier, not a description.\n")
		return output.String(), true
	}
	if other, ok := data["other_matches"].(int); ok && other > 0 {
		fmt.Fprintf(&output, "Declarations named exactly this, tests included; %d imports, re-exports and other spellings omitted.\n", other)
	}
	for _, item := range items {
		path, _ := item["path"].(string)
		name, _ := item["symbol_path"].(string)
		if name == "" {
			name, _ = item["name"].(string)
		}
		kind, _ := item["kind"].(string)
		line, _ := item["line"].(float64)
		fmt.Fprintf(&output, "%s:%d — %s", path, int(line), name)
		if kind != "" {
			fmt.Fprintf(&output, " (%s)", kind)
		}
		output.WriteByte('\n')
	}
	return output.String(), true
}

// renderCallsOnLine writes the declarations of the calls on the queried line
// when the passed name itself is not called there (see Engine.Definition).
func renderCallsOnLine(output *strings.Builder, data map[string]any) bool {
	notCalled, _ := data["not_called"].(string)
	raw, err := json.Marshal(data["calls_on_line"])
	if notCalled == "" || err != nil {
		return false
	}
	var calls []struct {
		Name      string           `json:"name"`
		Locations []map[string]any `json:"locations"`
	}
	if json.Unmarshal(raw, &calls) != nil || len(calls) == 0 {
		return false
	}
	missing := data["name_missing"] == true
	if missing {
		fmt.Fprintf(output, "%s is not written in this file. The calls on this line run these declarations; answer with the one the question is about:\n", notCalled)
	} else {
		fmt.Fprintf(output, "%s is not called on this line. The calls on this line run these declarations; answer with the one the question is about:\n", notCalled)
	}
	for _, call := range calls {
		for _, item := range call.Locations {
			path, _ := item["path"].(string)
			line, _ := sourceItemPosition(item)
			if path == "" || line <= 0 {
				continue
			}
			preview, _ := item["preview"].(string)
			fmt.Fprintf(output, "- %s() → %s:%d: %s\n", call.Name, path, line, strings.TrimSpace(preview))
		}
	}
	if !missing {
		fmt.Fprintf(output, "Declaration of %s itself:\n", notCalled)
	}
	return true
}

// stringItems reads a JSON-decoded or native string list.
func stringItems(raw any) []string {
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, x := range v {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}
