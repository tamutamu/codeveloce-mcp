package mcpserver

import (
	"encoding/json"
	"fmt"
	"path"
	"sort"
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
	case "review_changes":
		return renderReview(data), true
	case "check_errors":
		return renderCheckErrors(data), true
	case "describe_symbol":
		return renderDescribe(data), true
	case "file_outline":
		return renderOutline(data), true
	case "refactor":
		return renderRefactor(data), true
	case "follow_definition":
		return renderFollow(data), true
	case "resolve_imports":
		return renderImports(data), true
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

// outsideProjectLines caps the messages quoted for files without settings.
const outsideProjectLines = 20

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
	updates, _ := data["context_updates"].([]any)
	for _, note := range updates {
		fmt.Fprintln(&b, note)
	}
	if changes := dependencyChanges(data); changes != "" {
		if checked, _ := data["dependency_files"].([]any); len(checked) > 0 {
			fmt.Fprintf(&b, "Dependencies changed (%s): %d file(s) importing them were checked.\n", changes, len(checked))
		} else {
			fmt.Fprintf(&b, "Dependencies changed (%s): no source file imports them, so no file was checked for them.\n", changes)
		}
		if len(files) == 0 {
			return b.String()
		}
	}
	if len(files) == 0 {
		if skipped, _ := data["skipped"].([]any); len(skipped) > 0 {
			fmt.Fprintf(&b, "Nothing checked: %d file(s) are not source files of a configured language.\n", len(skipped))
		} else if !metaIndicatesComplete(data) {
			b.WriteString("Nothing checked.\n")
		} else {
			b.WriteString("No source files to check. Pass paths, or edit files first.\n")
		}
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
	outside, _ := data["outside_project"].([]any)
	if len(outside) > 0 {
		fmt.Fprintf(&b, "Not counted as errors: %d message(s) in files that no tsconfig.json or jsconfig.json includes. They were checked with default settings and may not occur in the project's own build:\n", len(outside))
		for _, d := range outside[:min(len(outside), outsideProjectLines)] {
			m, _ := d.(map[string]any)
			r, _ := m["range"].(map[string]any)
			start, _ := r["start"].(map[string]any)
			fmt.Fprintf(&b, "  %v:%d:%d: %v (%v)\n", m["path"], num(start["line"]), num(start["column"]), m["message"], m["code"])
		}
		if more := len(outside) - outsideProjectLines; more > 0 {
			fmt.Fprintf(&b, "  (%d more)\n", more)
		}
	}
	switch {
	case errors > 0:
		b.WriteString("refactor(path, line) lists the language server's fixes for an error line.\n")
	case len(outside) > 0:
	case len(diags) == 0 && num(data["dependents"]) > 0:
		fmt.Fprintf(&b, "No errors in the %d changed file(s) or the %d file(s) that import them.\n", num(data["changed"]), num(data["dependents"]))
	case len(diags) == 0:
		fmt.Fprintf(&b, "No errors in: %s.\n", strings.Join(names, ", "))
	}
	if tagged, _ := data["build_tagged"].([]any); len(tagged) > 0 {
		dirs := map[string]bool{}
		var list []string
		for _, t := range tagged {
			d := path.Dir(fmt.Sprint(t))
			if !dirs[d] {
				dirs[d] = true
				list = append(list, "./"+d+"/")
			}
		}
		sort.Strings(list)
		fmt.Fprintf(&b, "Not checked, behind build tags the language server does not load: %d edited file(s). To compile them build only their package with the tag (go build -tags <tag> %s), not ./...\n", len(tagged), strings.Join(list, " "))
	}
	if n := num(data["build_tagged_dependents"]); n > 0 {
		fmt.Fprintf(&b, "%d importing file(s) behind build tags were not checked.\n", n)
	}
	if pkgs, _ := data["uninstalled_dependents"].(map[string]any); len(pkgs) > 0 {
		var list []string
		total := 0
		for dir, n := range pkgs {
			list = append(list, dir)
			total += num(n)
		}
		sort.Strings(list)
		fmt.Fprintf(&b, "%d importing file(s) in packages without installed dependencies (%s) were not checked; their errors would not come from this change.\n", total, strings.Join(list, ", "))
	}
	if prior, _ := data["errors_before"].(map[string]any); len(prior) > 0 {
		// A changed file's line numbers and names differ from the committed
		// ones, so its old errors cannot be told from new ones one by one.
		var list []string
		for file, n := range prior {
			list = append(list, fmt.Sprintf("%s (%d)", file, num(n)))
		}
		sort.Strings(list)
		fmt.Fprintf(&b, "Errors these changed files already had before the change: %s. That many of the errors listed for them may be old ones; compare before fixing.\n", strings.Join(list, ", "))
	}
	if n := num(data["preexisting_in_changed"]); n > 0 {
		fmt.Fprintf(&b, "%d error(s) these files already had before the edit are not listed.\n", n)
	}
	if n := num(data["unaffected_dependents"]); n > 0 {
		fmt.Fprintf(&b, "%d importing file(s) were not checked: nothing they import changed its type.\n", n)
	}
	if n := num(data["unrelated_in_changed"]); n > 0 {
		fmt.Fprintf(&b, "%d error(s) not on a renamed line and not naming the symbol are not listed: a rename does not cause those.\n", n)
	}
	if n := num(data["preexisting_errors"]); n > 0 {
		fmt.Fprintf(&b, "%d error(s) in importing files were already there before this change and are not listed.\n", n)
	}
	if n := num(data["warnings_omitted"]); n > 0 {
		fmt.Fprintf(&b, "%d warning(s) in importing files you did not edit are not listed.\n", n)
	}
	if num(data["dependents"])+num(data["unaffected_dependents"]) > 0 && metaIndicatesComplete(data) {
		// Repository-wide build/vet runs took minutes per session on Hugo
		// and found nothing this check had not.
		b.WriteString("This covers the compile and vet errors a repository-wide build (go build/vet ./..., tsc) would report for this change; do not run one. Run the tests of the changed packages.\n")
	} else if data["after_rename"] == true {
		// The rename's own report states scope, not a task: whether to run
		// tests is the task's call (the instruction made the agent run them
		// where the task did not ask).
		b.WriteString("Only the renamed files were checked.\n")
	} else {
		b.WriteString("Only these files were checked; run the tests before finishing.\n")
	}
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
		b.WriteString("Source order, one line per member: line, kind (method, getter, setter, field, constructor), declaration; overloads collapsed. Private: # or private.\n")
		for _, raw := range members {
			m, _ := raw.(map[string]any)
			decl, _ := m["declaration"].(string)
			if decl == "" {
				decl = fmt.Sprint(m["name"])
			}
			fmt.Fprintf(&b, "- %d: %s  %s", num(m["line"]), memberKind(fmt.Sprint(m["kind"]), decl), decl)
			if n := num(m["overloads"]); n > 1 {
				fmt.Fprintf(&b, "  (%d overloads)", n)
			}
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// memberKind labels a type member so that "public methods and getters" can be
// read off the list: listing fields such as raw and path with the methods made
// Claude Code answer them as methods in two of three Hono runs (2026-12-04).
func memberKind(kind, decl string) string {
	d := decl
	for _, prefix := range []string{"public ", "protected ", "private ", "static ", "readonly ", "override ", "async "} {
		d = strings.TrimPrefix(d, prefix)
	}
	switch {
	case strings.HasPrefix(d, "get ") && !strings.HasPrefix(d, "get ="):
		return "getter"
	case strings.HasPrefix(d, "set ") && !strings.HasPrefix(d, "set ="):
		return "setter"
	case kind == "constructor" || strings.HasPrefix(d, "constructor"):
		return "constructor"
	case kind == "method" || kind == "function":
		return "method"
	case strings.Contains(d, "=>") && strings.Contains(d, "="):
		return "field (function)"
	case kind == "property" || kind == "field" || kind == "variable" || kind == "constant":
		return "field"
	}
	return kind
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
		b.WriteString("Several modules export these names; resolve_imports(path, names, apply=true) adds them all from the nearest project module in one call:\n")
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

func renderFollow(data map[string]any) string {
	var b strings.Builder
	hops, _ := data["hops"].([]any)
	fmt.Fprintf(&b, "## follow_definition — %d hop(s)\n", len(hops))
	metaWarnings(data, &b)
	var last map[string]any
	for i, raw := range hops {
		h, _ := raw.(map[string]any)
		last = h
		fmt.Fprintf(&b, "%d. %v:%d %v — %v [%v]\n", i+1, h["path"], num(h["line"]), h["name"], h["declaration"], h["role"])
	}
	if stop, _ := data["stopped"].(string); stop != "" {
		fmt.Fprintf(&b, "Stopped: %s. Continue from the last hop with get_definition if needed.\n", stop)
	}
	if body, _ := data["body"].(string); body != "" && last != nil {
		start := num(data["body_start"])
		fmt.Fprintf(&b, "\nBody of %v (%v from line %d), line-numbered:\n", last["name"], last["path"], start)
		for i, line := range strings.Split(body, "\n") {
			fmt.Fprintf(&b, "%d\t%s\n", start+i, line)
		}
		if data["body_truncated"] == true {
			b.WriteString("… body truncated; read the rest of the file from here.\n")
		}
		helpers, _ := data["helpers"].([]any)
		for _, raw := range helpers {
			h, _ := raw.(map[string]any)
			start := num(h["body_start"])
			fmt.Fprintf(&b, "\nCalled from the body, same file — %v (line %d):\n", h["name"], start)
			for i, line := range strings.Split(fmt.Sprint(h["body"]), "\n") {
				fmt.Fprintf(&b, "%d\t%s\n", start+i, line)
			}
		}
		if len(helpers) > 0 {
			b.WriteString("\nThis is where the behavior is implemented, with the short same-file functions it calls; no need to reread these lines or open the files of the hops above.\n")
		} else {
			b.WriteString("This is where the behavior is implemented; no need to open the files of the hops above.\n")
		}
	}
	return b.String()
}

func renderImports(data map[string]any) string {
	var b strings.Builder
	lines, _ := data["imports"].([]any)
	fmt.Fprintf(&b, "## resolve_imports — %v\n", data["path"])
	if len(lines) > 0 {
		if applied, _ := data["applied"].(bool); applied {
			fmt.Fprintf(&b, "Added these lines to %v (done; no quick fixes needed for them):\n", data["path"])
		} else {
			b.WriteString("Add these lines:\n")
		}
		for _, l := range lines {
			fmt.Fprintf(&b, "%v\n", l)
		}
	}
	if amb, _ := data["ambiguous"].([]any); len(amb) > 0 {
		b.WriteString("Several project modules export these names; the nearest was chosen:\n")
		for _, raw := range amb {
			a, _ := raw.(map[string]any)
			fmt.Fprintf(&b, "- %v: chose %v; also %v\n", a["name"], a["chosen"], a["also"])
		}
	}
	if nf, _ := data["not_found"].([]any); len(nf) > 0 {
		fmt.Fprintf(&b, "Not exported by any project module (a dependency or a builtin?): %v\n", nf)
	}
	if ai, _ := data["already_imported"].([]any); len(ai) > 0 {
		fmt.Fprintf(&b, "Already imported: %v\n", ai)
	}
	return b.String()
}

func renderReview(data map[string]any) string {
	var b strings.Builder
	files, _ := data["changes"].(map[string]any)
	fmt.Fprintf(&b, "## review_changes — vs HEAD · %d finding(s), %d pre-existing error(s)\n", num(data["total"]), num(data["preexisting_errors"]))
	count := 0
	for _, kind := range []string{"staged", "unstaged", "untracked"} {
		paths, _ := files[kind].([]any)
		if len(paths) == 0 {
			continue
		}
		count += len(paths)
		fmt.Fprintf(&b, "%s (%d):", kind, len(paths))
		for _, path := range paths[:min(len(paths), 10)] {
			fmt.Fprintf(&b, " %v", path)
		}
		if len(paths) > 10 {
			b.WriteString(" …")
		}
		b.WriteByte('\n')
	}
	if changes := dependencyChanges(data); changes != "" {
		fmt.Fprintf(&b, "Dependencies changed (%s): the files importing them were checked.\n", changes)
	} else if count == 0 {
		b.WriteString("No changed source files.\n")
	}
	rows, _ := data["findings"].([]any)
	labels := map[string]string{"new_error": "New error", "current_error": "Error (baseline unknown)", "use": "Check use", "implementation": "Check implementation", "test": "Related test", "unconfigured_error": "Possible error (no tsconfig includes the file)", "dependency_error": "Error in a file importing a changed dependency"}
	// One line per kind, file and reason: 19 test lines of one file for one
	// declaration cost 1,700 characters listed one by one.
	for i := 0; i < len(rows); {
		item, _ := rows[i].(map[string]any)
		kind, _ := item["kind"].(string)
		j := i + 1
		for ; j < len(rows); j++ {
			next, _ := rows[j].(map[string]any)
			if next["kind"] != item["kind"] || next["path"] != item["path"] || next["reason"] != item["reason"] {
				break
			}
		}
		if j-i == 1 {
			fmt.Fprintf(&b, "%s · %v:%d:%d — %v\n", labels[kind], item["path"], num(item["line"]), num(item["column"]), item["reason"])
		} else {
			var lines []string
			for _, row := range rows[i:j] {
				lines = append(lines, fmt.Sprint(num(row.(map[string]any)["line"])))
			}
			fmt.Fprintf(&b, "%s · %v lines %s — %v\n", labels[kind], item["path"], strings.Join(lines, ","), item["reason"])
		}
		i = j
	}
	metaWarnings(data, &b)
	if count > 0 {
		b.WriteString("Uses and tests are candidates for review. Tests were not run.\n")
	}
	return b.String()
}

// dependencyChanges lists the dependencies a change adds, moves or removes.
func dependencyChanges(data map[string]any) string {
	changes, _ := data["dependency_changes"].([]any)
	var list []string
	for _, c := range changes[:min(len(changes), 8)] {
		list = append(list, fmt.Sprint(c))
	}
	if len(changes) > len(list) {
		list = append(list, fmt.Sprintf("%d more", len(changes)-len(list)))
	}
	return strings.Join(list, ", ")
}
