package tools

import (
	"bytes"
	"context"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/fileuri"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

// ResolveImports answers "where do I import these names from" for one file:
// for each name, the project module that exports it, as import lines ready
// to paste in the file's own style (quotes, semicolons, extension). Names
// exported by several modules list every candidate. In the Hono A/B the
// agent spent the largest read of the imports task (a 42k-character rg) on
// exactly this, and the language server's "add all missing imports" picked
// node:crypto over the project's utils/buffer.
func (e *Engine) ResolveImports(ctx context.Context, in map[string]any) (map[string]any, error) {
	target := stringVal(in, "path")
	if target == "" {
		return nil, core.NewError(core.InvalidArgument, "path (the file that needs the imports) is required")
	}
	names := stringList(in["names"])
	if len(names) == 0 {
		return nil, core.NewError(core.InvalidArgument, "names is required")
	}
	p, err := language.FromPath(target)
	if err != nil {
		return nil, err
	}
	// A new file may not exist yet: read it only if it does.
	var text []byte
	if full, err := e.WS.Resolve(target); err == nil {
		text, _ = os.ReadFile(full)
	} else if strings.Contains(target, "..") || filepath.IsAbs(target) {
		return nil, err
	}
	style := importStyleFor(e, target, text)
	already := importedNames(text)

	type choice struct {
		name, module string
		typeOnly     bool
		others       []string
	}
	var chosen []choice
	var missing, present, searchErrors []string
	for _, name := range names {
		if already[name] {
			present = append(present, name)
			continue
		}
		result, err := e.SearchSymbols(ctx, map[string]any{"query": name, "detail": "full", "limit": 50, "language": languageName(p.SessionKey)})
		if err != nil {
			searchErrors = append(searchErrors, name+": "+err.Error())
			missing = append(missing, name)
			continue
		}
		symbols, _ := result["symbols"].([]core.SymbolSummary)
		var candidates []importCandidate
		seenModule := map[string]bool{}
		for _, s := range symbols {
			if s.Name != name || s.Path == target || isTestPath(s.Path) {
				continue
			}
			decl := declarationLineText(e, s.Path, s.SelectionRange.Start.Line)
			exported, typeOnly := exportsName(p.SessionKey, decl, name)
			if !exported {
				continue
			}
			module := moduleSpecifier(e, p.SessionKey, target, s.Path, style)
			if module == "" || seenModule[module] {
				continue
			}
			seenModule[module] = true
			candidates = append(candidates, importCandidate{module: module, typeOnly: typeOnly, distance: pathDistance(target, s.Path)})
		}
		if len(candidates) == 0 {
			missing = append(missing, name)
			continue
		}
		sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].distance < candidates[j].distance })
		c := choice{name: name, module: candidates[0].module, typeOnly: candidates[0].typeOnly}
		for _, other := range candidates[1:] {
			c.others = append(c.others, other.module)
		}
		chosen = append(chosen, c)
	}

	// One line per module; type-only names get their own `import type` line.
	type group struct {
		module   string
		typeOnly bool
		names    []string
	}
	var groups []*group
	byKey := map[string]*group{}
	var ambiguous []map[string]any
	for _, c := range chosen {
		key := c.module
		if c.typeOnly {
			key = "type " + key
		}
		g, ok := byKey[key]
		if !ok {
			g = &group{module: c.module, typeOnly: c.typeOnly}
			byKey[key] = g
			groups = append(groups, g)
		}
		g.names = append(g.names, c.name)
		if len(c.others) > 0 {
			ambiguous = append(ambiguous, map[string]any{"name": c.name, "chosen": c.module, "also": c.others})
		}
	}
	sort.SliceStable(groups, func(i, j int) bool { return groups[i].module < groups[j].module })
	lines := make([]string, 0, len(groups))
	for _, g := range groups {
		lines = append(lines, style.line(p.SessionKey, g.module, g.names, g.typeOnly))
	}
	out := map[string]any{"path": target, "imports": lines, "meta": core.Meta{Complete: len(missing) == 0, Warnings: searchErrors}}
	if boolValDefault(in, "apply", false) && len(lines) > 0 {
		if text == nil {
			return nil, core.NewError(core.InvalidArgument, target+" does not exist yet; write it with these import lines: "+strings.Join(lines, " / "))
		}
		if p.SessionKey == "go" {
			return nil, core.NewError(core.MethodNotSupported, "apply is not supported for Go; add the imports to the import block")
		}
		if err := e.insertImports(ctx, target, text, p.SessionKey, lines); err != nil {
			return nil, err
		}
		out["applied"] = true
	}
	if len(ambiguous) > 0 {
		out["ambiguous"] = ambiguous
	}
	if len(missing) > 0 {
		out["not_found"] = missing
	}
	if len(present) > 0 {
		out["already_imported"] = present
	}
	return out, nil
}

var (
	tsImportStatement = regexp.MustCompile(`(?ms)^import\b[^;'"]*?['"][^'"\n]+['"][ \t]*;?[ \t]*$`)
	pyImportStatement = regexp.MustCompile(`(?m)^(?:from\s+\S+\s+import\s+(?:\([^)]*\)|[^\n]*)|import\s+[^\n]+)$`)
	leadingComments   = regexp.MustCompile(`^(?:#![^\n]*\n)?(?:\s*(?:/\*(?:[^*]|\*[^/])*\*/|//[^\n]*|#[^\n]*)\n)*`)
)

// insertImports writes lines after the file's last import statement (or
// after its leading comments) through the validated edit path.
func (e *Engine) insertImports(ctx context.Context, target string, text []byte, profile string, lines []string) error {
	full, err := e.WS.Resolve(target)
	if err != nil {
		return err
	}
	pattern := tsImportStatement
	if profile == "python" {
		pattern = pyImportStatement
	}
	at := 0
	if all := pattern.FindAllIndex(text, -1); len(all) > 0 {
		at = all[len(all)-1][1]
	} else if m := leadingComments.FindIndex(text); m != nil {
		at = m[1]
	}
	// Insert on its own line right after `at`.
	insert := strings.Join(lines, "\n") + "\n"
	if at > 0 && text[at-1] != '\n' {
		if at < len(text) && text[at] == '\n' {
			at++ // after the statement's newline
		} else {
			insert = "\n" + insert
		}
	}
	line := bytes.Count(text[:at], []byte("\n"))
	col := at - (bytes.LastIndexByte(text[:at], '\n') + 1)
	return e.applyInsert(ctx, full, line, col, insert)
}

func (e *Engine) applyInsert(ctx context.Context, full string, line, character int, newText string) error {
	uri := fileuri.FromPath(full)
	pos := protocol.Position{Line: line, Character: character}
	edit := protocol.WorkspaceEdit{Changes: map[string][]protocol.TextEdit{uri: {{Range: protocol.Range{Start: pos, End: pos}, NewText: newText}}}}
	plan, _, _, err := e.workspaceEditPlan(edit, "utf-8")
	if err != nil {
		return err
	}
	_, err = e.applyWorkspaceEditPlan(ctx, plan)
	return err
}

type importCandidate struct {
	module   string
	typeOnly bool
	distance int
}

func isTestPath(p string) bool {
	base := path.Base(p)
	return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") || strings.HasSuffix(base, "_test.go") ||
		strings.HasPrefix(base, "test_") || strings.Contains(p, "/__tests__/")
}

func declarationLineText(e *Engine, rel string, line int) string {
	text, err := readWorkspaceFile(e.WS, rel)
	if err != nil {
		return ""
	}
	lines := bytes.Split(text, []byte("\n"))
	if line < 1 || line > len(lines) {
		return ""
	}
	return strings.TrimSpace(string(lines[line-1]))
}

var (
	tsExport     = regexp.MustCompile(`^export\s+(?:declare\s+)?(?:default\s+)?(?:async\s+)?(abstract\s+)?(const|let|var|function\*?|class|type|interface|enum|namespace)\b`)
	pyPrivate    = regexp.MustCompile(`^_`)
	goExportedID = regexp.MustCompile(`^[A-Z]`)
)

// exportsName reports whether the declaration line exports name,
// and whether it is a type that TypeScript imports with `import type`.
func exportsName(profile, decl, name string) (exported, typeOnly bool) {
	switch profile {
	case "typescript-javascript":
		m := tsExport.FindStringSubmatch(decl)
		if m == nil {
			return false, false
		}
		return true, m[2] == "type" || m[2] == "interface"
	case "python":
		indented := decl != strings.TrimLeft(decl, " \t")
		return !indented && !pyPrivate.MatchString(name), false
	case "go":
		return goExportedID.MatchString(name), false
	}
	return false, false
}

func pathDistance(from, to string) int {
	a, b := strings.Split(path.Dir(from), "/"), strings.Split(path.Dir(to), "/")
	common := 0
	for common < len(a) && common < len(b) && a[common] == b[common] {
		common++
	}
	return len(a) - common + len(b) - common
}

// importStyle mirrors the file's existing relative imports.
type importStyle struct {
	quote     string
	semicolon bool
	extension string // "", ".js" or ".ts"
}

var tsImportFrom = regexp.MustCompile(`(?m)^\s*import\b[^\n]*?\bfrom\s+(['"])(\.{1,2}/[^'"]+)['"](;?)`)

func importStyleFor(e *Engine, target string, text []byte) importStyle {
	style := importStyle{quote: "'"}
	sample := text
	if !tsImportFrom.Match(sample) {
		// A new file: copy a sibling's style.
		dir := filepath.Dir(filepath.Join(e.WS.Root(), filepath.FromSlash(target)))
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			if entry.IsDir() || filepath.Ext(entry.Name()) != filepath.Ext(target) {
				continue
			}
			if b, err := os.ReadFile(filepath.Join(dir, entry.Name())); err == nil && tsImportFrom.Match(b) {
				sample = b
				break
			}
		}
	}
	if m := tsImportFrom.FindSubmatch(sample); m != nil {
		style.quote = string(m[1])
		style.semicolon = len(m[3]) > 0
		switch {
		case bytes.HasSuffix(m[2], []byte(".js")):
			style.extension = ".js"
		case bytes.HasSuffix(m[2], []byte(".ts")):
			style.extension = ".ts"
		}
	}
	return style
}

func (s importStyle) line(profile, module string, names []string, typeOnly bool) string {
	switch profile {
	case "python":
		return "from " + module + " import " + strings.Join(names, ", ")
	case "go":
		return "import " + s.quoteGo(module) + " // " + strings.Join(names, ", ")
	}
	keyword := "import"
	if typeOnly {
		keyword = "import type"
	}
	end := ""
	if s.semicolon {
		end = ";"
	}
	return keyword + " { " + strings.Join(names, ", ") + " } from " + s.quote + module + s.quote + end
}

func (s importStyle) quoteGo(module string) string { return `"` + module + `"` }

// moduleSpecifier is how target imports the file declaring the name.
func moduleSpecifier(e *Engine, profile, target, declared string, style importStyle) string {
	switch profile {
	case "typescript-javascript":
		if strings.Contains(declared, "node_modules/") || strings.HasSuffix(declared, ".d.ts") && !strings.HasPrefix(declared, "src/") {
			return ""
		}
		rel, err := filepath.Rel(filepath.Dir(filepath.FromSlash(target)), filepath.FromSlash(declared))
		if err != nil {
			return ""
		}
		rel = filepath.ToSlash(rel)
		rel = strings.TrimSuffix(rel, path.Ext(rel))
		if path.Base(rel) == "index" && style.extension == "" {
			rel = path.Dir(rel)
		} else if style.extension != "" {
			rel += style.extension
		}
		if rel == "." {
			return "."
		}
		if !strings.HasPrefix(rel, ".") {
			rel = "./" + rel
		}
		return rel
	case "python":
		mod := strings.TrimSuffix(declared, ".py")
		mod = strings.TrimSuffix(mod, "/__init__")
		return strings.ReplaceAll(mod, "/", ".")
	case "go":
		dir := path.Dir(declared)
		if dir == path.Dir(target) {
			return "" // same package: no import
		}
		return goModulePath(e) + "/" + dir
	}
	return ""
}

var goModuleLine = regexp.MustCompile(`(?m)^module\s+(\S+)`)

func goModulePath(e *Engine) string {
	b, err := os.ReadFile(filepath.Join(e.WS.Root(), "go.mod"))
	if err != nil {
		return ""
	}
	if m := goModuleLine.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

var importedName = regexp.MustCompile(`(?m)^\s*import\s+(?:type\s+)?\{([^}]*)\}`)

// importedNames lists the names a TypeScript file already imports.
func importedNames(text []byte) map[string]bool {
	names := map[string]bool{}
	for _, m := range importedName.FindAllSubmatch(text, -1) {
		for _, part := range strings.Split(string(m[1]), ",") {
			part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "type "))
			if _, alias, ok := strings.Cut(part, " as "); ok {
				part = alias
			}
			if part != "" {
				names[strings.TrimSpace(part)] = true
			}
		}
	}
	return names
}
