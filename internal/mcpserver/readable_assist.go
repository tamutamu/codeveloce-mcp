package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"
)

// renderAssist renders the four editing-assist tools as short text. Like the
// relation renderers, the wording says what the result means for the next
// step, so the agent does not re-check it with rg or a full build.
func renderAssist(name string, out map[string]any) (string, bool) {
	var data map[string]any
	raw, err := json.Marshal(out)
	if err != nil || json.Unmarshal(raw, &data) != nil {
		return "", false
	}
	switch name {
	case "check_errors":
		return renderCheckErrors(data), true
	case "describe_symbol":
		return renderDescribe(data), true
	case "file_outline":
		return renderOutline(data), true
	case "refactor":
		return renderRefactor(data), true
	}
	return "", false
}

func metaWarnings(data map[string]any, b *strings.Builder) {
	meta, _ := data["meta"].(map[string]any)
	warnings, _ := meta["warnings"].([]any)
	for _, w := range warnings {
		fmt.Fprintf(b, "Incomplete: %v\n", w)
	}
}

func num(v any) int {
	f, _ := v.(float64)
	return int(f)
}

func renderCheckErrors(data map[string]any) string {
	var b strings.Builder
	files, _ := data["files"].([]any)
	diags, _ := data["diagnostics"].([]any)
	errors, warnings := 0, 0
	for _, d := range diags {
		if m, _ := d.(map[string]any); m["severity"] == "error" {
			errors++
		} else {
			warnings++
		}
	}
	fmt.Fprintf(&b, "## check_errors — %d error(s), %d warning(s) in %d file(s)\n", errors, warnings, len(files))
	metaWarnings(data, &b)
	if len(files) == 0 {
		b.WriteString("No source files to check. Pass paths, or edit files first.\n")
		return b.String()
	}
	for _, d := range diags {
		m, _ := d.(map[string]any)
		r, _ := m["range"].(map[string]any)
		start, _ := r["start"].(map[string]any)
		fmt.Fprintf(&b, "%v:%d:%d: %v: %v", m["path"], num(start["line"]), num(start["column"]), m["severity"], m["message"])
		if code, ok := m["code"]; ok && code != nil && code != "" {
			fmt.Fprintf(&b, " (%v)", code)
		}
		b.WriteByte('\n')
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		names = append(names, fmt.Sprint(f))
	}
	switch {
	case errors > 0:
		b.WriteString("refactor(path, line) lists the language server's fixes for an error line.\n")
	case len(diags) == 0:
		fmt.Fprintf(&b, "No errors in: %s.\n", strings.Join(names, ", "))
	}
	b.WriteString("Only these files were checked; run the tests before finishing.\n")
	if skipped, _ := data["skipped"].([]any); len(skipped) > 0 {
		fmt.Fprintf(&b, "Not source files of a configured language: %d skipped.\n", len(skipped))
	}
	return b.String()
}

func renderDescribe(data map[string]any) string {
	var b strings.Builder
	sym, _ := data["symbol"].(map[string]any)
	fmt.Fprintf(&b, "## describe_symbol — %v\n", sym["name"])
	if hover, _ := sym["hover"].(string); strings.TrimSpace(hover) != "" {
		b.WriteString(strings.TrimSpace(hover))
		b.WriteByte('\n')
	} else {
		b.WriteString("The language server has no type information here. Check that name is on that line of path.\n")
	}
	members, _ := sym["members"].([]any)
	if typ, ok := sym["type"].(map[string]any); ok && len(members) > 0 {
		fmt.Fprintf(&b, "\nMembers of %v %v (%v:%d):\n", typ["kind"], typ["name"], typ["path"], num(typ["line"]))
		b.WriteString("Source order, one line per member as declared; overloads collapsed. Private: # or private.\n")
		for _, raw := range members {
			m, _ := raw.(map[string]any)
			decl, _ := m["declaration"].(string)
			if decl == "" {
				decl = fmt.Sprintf("%v (%v)", m["name"], m["kind"])
			}
			fmt.Fprintf(&b, "- %d: %s", num(m["line"]), decl)
			if n := num(m["overloads"]); n > 1 {
				fmt.Fprintf(&b, "  (%d overloads)", n)
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func renderOutline(data map[string]any) string {
	var b strings.Builder
	rows, _ := data["outline"].([]any)
	fmt.Fprintf(&b, "## file_outline — %v (%d lines, %d declarations)\n", data["path"], num(data["file_lines"]), len(rows))
	b.WriteString("Source order; each line is start-end: the declaration as written. Private: # or private.\n")
	metaWarnings(data, &b)
	for _, raw := range rows {
		r, _ := raw.(map[string]any)
		indent := strings.Repeat("  ", num(r["depth"]))
		line, end := num(r["line"]), num(r["end_line"])
		span := fmt.Sprintf("%d", line)
		if end > line {
			span = fmt.Sprintf("%d-%d", line, end)
		}
		if decl, _ := r["declaration"].(string); decl != "" {
			fmt.Fprintf(&b, "%s%s: %s\n", indent, span, decl)
		} else {
			fmt.Fprintf(&b, "%s%s %v %v\n", indent, span, r["kind"], r["name"])
		}
	}
	if len(rows) == 0 {
		b.WriteString("No declarations reported for this file.\n")
	}
	return b.String()
}

func renderRefactor(data map[string]any) string {
	var b strings.Builder
	if data["applied"] == true {
		files, _ := data["files"].([]any)
		names := make([]string, 0, len(files))
		for _, f := range files {
			names = append(names, fmt.Sprint(f))
		}
		fmt.Fprintf(&b, "Applied: %v. %d edit(s) written to %s. Run check_errors, then the tests.\n",
			data["title"], num(data["edit_count"]), strings.Join(names, ", "))
		writeAmbiguousImports(&b, data, true)
		return b.String()
	}
	actions, _ := data["actions"].([]any)
	where := fmt.Sprint(data["path"])
	if line := num(data["line"]); line > 0 {
		where = fmt.Sprintf("%s:%d", where, line)
	}
	fmt.Fprintf(&b, "## refactor — %s, %d action(s)\n", where, len(actions))
	if len(actions) == 0 {
		b.WriteString("The language server offers no fix or refactor here. Edit the code directly.\n")
		return b.String()
	}
	for _, raw := range actions {
		a, _ := raw.(map[string]any)
		fmt.Fprintf(&b, "%d. %v", num(a["number"]), a["title"])
		if name, _ := a["for"].(string); name != "" {
			fmt.Fprintf(&b, " for %s", name)
		}
		if kind, _ := a["kind"].(string); kind != "" {
			fmt.Fprintf(&b, " (%s)", kind)
		}
		b.WriteByte('\n')
	}
	writeAmbiguousImports(&b, data, false)
	b.WriteString("Call refactor again with the same path and line and action=<number> to apply one.\n")
	return b.String()
}

// writeAmbiguousImports names the missing names several modules export.
func writeAmbiguousImports(b *strings.Builder, data map[string]any, applied bool) {
	list, _ := data["ambiguous_imports"].([]any)
	if len(list) == 0 {
		return
	}
	if applied {
		b.WriteString("Check these imports: several modules export the name and the action picked one.\n")
	} else {
		b.WriteString("Several modules export these names; \"Add all missing imports\" picks one. Prefer the per-name action for the module you mean:\n")
	}
	for _, raw := range list {
		item, _ := raw.(map[string]any)
		modules, _ := item["modules"].([]any)
		parts := make([]string, 0, len(modules))
		for _, m := range modules {
			parts = append(parts, fmt.Sprintf("%q", m))
		}
		fmt.Fprintf(b, "- %v: %s\n", item["name"], strings.Join(parts, ", "))
	}
}
