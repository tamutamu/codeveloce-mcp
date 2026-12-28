package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
	"golang.org/x/mod/semver"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
)

// A dependency update can break the build without touching a source file. The
// files importing what changed are checked as if they had been edited.

type dependencyImpact struct {
	manifests []string // changed dependency files that were read
	changes   []string // "go.mod: example.org/dep"
	files     []string // source files importing a changed dependency
	// removed are imports of dependencies the change removes: the package is
	// often still installed, so the language server reports nothing.
	removed  []core.Diagnostic
	warnings []string
	goMods   []string // changed go.mod files, to be announced to gopls
	// npmState identifies the changed package and settings files together with
	// what is installed; tsserver reloads its projects when it changes.
	npmState string
}

// dependencyKind is the language server profile whose files a dependency file
// governs, or "".
func dependencyKind(rel string) string {
	switch name := path.Base(rel); {
	case isTSConfig(name):
		return "typescript-javascript"
	case name == "pyrightconfig.json":
		return "python"
	case name == "go.mod":
		return "go"
	case name == "package.json" || name == "package-lock.json" || name == "pnpm-lock.yaml" || name == "yarn.lock":
		return "typescript-javascript"
	case name == "pyproject.toml" || name == "poetry.lock" || name == "uv.lock" || strings.HasPrefix(name, "requirements") && strings.HasSuffix(name, ".txt"):
		return "python"
	}
	return ""
}

func isTSConfig(name string) bool {
	return (strings.HasPrefix(name, "tsconfig") || strings.HasPrefix(name, "jsconfig")) && strings.HasSuffix(name, ".json")
}

// affectsEveryFile reports whether a changed dependency changes what files
// that do not import it mean: the compiler, and global type packages.
func affectsEveryFile(dep string, imported bool) bool {
	return dep == "typescript" || !imported && strings.HasPrefix(dep, "@types/")
}

// dependencyVersions reads the dependencies a manifest declares, by name.
func dependencyVersions(name string, data []byte) (map[string]string, error) {
	out := map[string]string{}
	switch {
	case name == "go.mod":
		if len(data) == 0 {
			return out, nil
		}
		f, err := modfile.Parse(name, data, nil)
		if err != nil {
			return nil, err
		}
		for _, r := range f.Require {
			out[r.Mod.Path] = r.Mod.Version
		}
		for _, r := range f.Replace {
			out[r.Old.Path] += " => " + r.New.Path + " " + r.New.Version
		}
	case name == "package.json" || name == "package-lock.json":
		if len(data) == 0 {
			return out, nil
		}
		var manifest struct {
			Dependencies         map[string]any `json:"dependencies"`
			DevDependencies      map[string]any `json:"devDependencies"`
			PeerDependencies     map[string]any `json:"peerDependencies"`
			OptionalDependencies map[string]any `json:"optionalDependencies"`
			Packages             map[string]struct {
				Version string `json:"version"`
			} `json:"packages"`
		}
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, err
		}
		if name == "package-lock.json" {
			// A package can be installed several times, nested under others.
			for _, key := range slices.Sorted(maps.Keys(manifest.Packages)) {
				if i := strings.LastIndex(key, "node_modules/"); i >= 0 {
					dep := key[i+len("node_modules/"):]
					out[dep] = strings.TrimSpace(out[dep] + " " + manifest.Packages[key].Version)
				}
			}
			return out, nil
		}
		for _, section := range []map[string]any{manifest.Dependencies, manifest.DevDependencies, manifest.PeerDependencies, manifest.OptionalDependencies} {
			for dep, version := range section {
				out[dep] = fmt.Sprint(version)
			}
		}
	case isTSConfig(name) || name == "pyrightconfig.json":
		out["settings"] = string(data)
	case name == "pyproject.toml":
		pyprojectDependencies(string(data), out)
		// Pyright's settings live here too.
		if _, section, ok := strings.Cut(string(data), "[tool.pyright]"); ok {
			if next := strings.Index(section, "\n["); next >= 0 {
				section = section[:next]
			}
			out["tool.pyright"] = strings.TrimSpace(section)
		}
	default: // requirements*.txt
		for _, line := range strings.Split(string(data), "\n") {
			addRequirement(out, line)
		}
	}
	return out, nil
}

var requirementName = regexp.MustCompile(`^\s*([A-Za-z0-9][A-Za-z0-9._-]*)(.*)$`)

func addRequirement(out map[string]string, line string) {
	line, _, _ = strings.Cut(line, "#")
	if m := requirementName.FindStringSubmatch(line); m != nil {
		out[strings.ToLower(m[1])] = strings.TrimSpace(m[2])
	}
}

var (
	tomlSection = regexp.MustCompile(`^\s*\[+([^\]]+)\]+\s*$`)
	tomlString  = regexp.MustCompile(`"([^"]*)"|'([^']*)'`)
	tomlKey     = regexp.MustCompile(`^\s*"?([A-Za-z0-9._-]+)"?\s*=\s*(.*)$`)
)

// pyprojectDependencies reads the PEP 621 and Poetry dependency tables.
func pyprojectDependencies(data string, out map[string]string) {
	section, inList := "", false
	for _, line := range strings.Split(data, "\n") {
		if m := tomlSection.FindStringSubmatch(line); m != nil && !inList {
			section = m[1]
			continue
		}
		if strings.HasPrefix(section, "tool.poetry") && strings.HasSuffix(section, "dependencies") {
			if m := tomlKey.FindStringSubmatch(line); m != nil && m[1] != "python" {
				out[strings.ToLower(m[1])] = m[2]
			}
			continue
		}
		rest := line
		if !inList {
			m := tomlKey.FindStringSubmatch(line)
			listed := section == "project" && m != nil && m[1] == "dependencies" || (section == "project.optional-dependencies" || section == "dependency-groups") && m != nil
			if !listed {
				continue
			}
			inList, rest = true, m[2]
		}
		for _, s := range tomlString.FindAllStringSubmatch(rest, -1) {
			addRequirement(out, s[1]+s[2])
		}
		// The list ends at the bracket outside its strings.
		if strings.Contains(tomlString.ReplaceAllString(rest, ""), "]") {
			inList = false
		}
	}
}

// importLines returns the one-based lines of content that import name, and the
// column of the name on each.
func importLines(sessionKey, file string, content []byte, name string) [][2]int {
	var out [][2]int
	at := func(offset int) [2]int {
		line := bytes.Count(content[:offset], []byte("\n")) + 1
		return [2]int{line, offset - bytes.LastIndexByte(content[:offset], '\n')}
	}
	switch sessionKey {
	case "go":
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, content, parser.ImportsOnly)
		if err != nil {
			return nil
		}
		for _, spec := range f.Imports {
			if p, err := strconv.Unquote(spec.Path.Value); err == nil && (p == name || strings.HasPrefix(p, name+"/")) {
				pos := fset.Position(spec.Path.Pos())
				out = append(out, [2]int{pos.Line, pos.Column})
			}
		}
	case "typescript-javascript":
		re := regexp.MustCompile(`(?:\bfrom\s*|\brequire\(\s*|\bimport\(\s*|\bimport\s+|types=)['"](` + regexp.QuoteMeta(name) + `)(?:/[^'"]*)?['"]`)
		for _, m := range re.FindAllSubmatchIndex(content, -1) {
			out = append(out, at(m[2]))
		}
	case "python":
		// Distribution and module names mostly differ only in this.
		module := strings.ReplaceAll(strings.ReplaceAll(name, "-", "_"), ".", "_")
		re := regexp.MustCompile(`(?mi)^[ \t]*(?:from[ \t]+(` + regexp.QuoteMeta(module) + `)(?:[. \t])|import[ \t]+(?:[\w.]+[ \t]*,[ \t]*)*(` + regexp.QuoteMeta(module) + `)\b)`)
		for _, m := range re.FindAllSubmatchIndex(content, -1) {
			start := m[2]
			if start < 0 {
				start = m[4]
			}
			out = append(out, at(start))
		}
	}
	return out
}

// dependencyImpact reads the changed dependency files among paths against HEAD
// and finds the source files that import what changed.
func (e *Engine) dependencyImpact(ctx context.Context, paths []string) dependencyImpact {
	var impact dependencyImpact
	root := e.WS.Root()
	files := map[string]bool{}
	for _, rel := range paths {
		kind := dependencyKind(rel)
		if kind == "" || !e.Sessions.Configured(kind) {
			continue
		}
		name := path.Base(rel)
		switch name {
		case "pnpm-lock.yaml", "yarn.lock", "poetry.lock", "uv.lock":
			impact.manifests = append(impact.manifests, rel)
			impact.warnings = append(impact.warnings, rel+" changed: which packages it moved is not read, so their importers were not checked: build the project to confirm")
			continue
		}
		now, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil && !os.IsNotExist(err) {
			impact.warnings = append(impact.warnings, rel+": "+err.Error())
			continue
		}
		// A file HEAD does not have declared nothing before.
		head, herr := gitOutput(ctx, root, "show", "HEAD:./"+rel)
		if herr != nil {
			head = nil
		}
		before, berr := dependencyVersions(name, head)
		after, aerr := dependencyVersions(name, now)
		if berr != nil || aerr != nil {
			impact.warnings = append(impact.warnings, rel+" could not be read, so the importers of its dependencies were not checked")
			continue
		}
		impact.manifests = append(impact.manifests, rel)
		var changed []string
		for _, dep := range slices.Sorted(maps.Keys(after)) {
			if old, ok := before[dep]; !ok || old != after[dep] {
				changed = append(changed, dep)
			}
		}
		var gone []string
		for _, dep := range slices.Sorted(maps.Keys(before)) {
			if _, ok := after[dep]; !ok {
				gone = append(gone, dep)
			}
		}
		if len(changed)+len(gone) == 0 {
			continue
		}
		switch kind {
		case "go":
			impact.goMods = append(impact.goMods, rel)
		case "typescript-javascript":
			impact.npmState += string(now) + installState(root, path.Dir(rel), changed)
			if name == "package.json" {
				impact.warnings = append(impact.warnings, notInstalled(root, path.Dir(rel), changed, after)...)
			}
		}
		// Settings have no importers.
		settings := isTSConfig(name) || name == "pyrightconfig.json" || slices.Contains(changed, "tool.pyright") || slices.Contains(gone, "tool.pyright")
		matched := map[string]bool{}
		var every []string
		e.walkImporters(ctx, kind, path.Dir(rel), func(file string, content []byte) {
			every = append(every, file)
			for _, dep := range slices.Concat(changed, gone) {
				imported := dep
				if scoped, ok := strings.CutPrefix(dep, "@types/"); ok {
					imported = strings.Replace(scoped, "__", "/", 1)
					if strings.Contains(scoped, "__") {
						imported = "@" + imported
					}
				}
				lines := importLines(kind, file, content, imported)
				if len(lines) == 0 {
					continue
				}
				files[file], matched[dep] = true, true
				// gopls reports a missing module by itself.
				if kind == "go" || imported != dep || !slices.Contains(gone, dep) {
					continue
				}
				for _, l := range lines {
					impact.removed = append(impact.removed, core.Diagnostic{Path: file, Severity: "error", Source: "codeveloce",
						Range:   core.Range{Start: core.Position{Line: l[0], Column: l[1]}, End: core.Position{Line: l[0], Column: l[1] + len(dep)}},
						Message: fmt.Sprintf("imports %q, which this change removes from %s", dep, rel)})
				}
			}
		})
		var unseen []string // updated, and imported by no file
		for _, dep := range slices.Concat(changed, gone) {
			if settings && (dep == "settings" || dep == "tool.pyright") {
				impact.changes = append(impact.changes, rel)
			} else {
				impact.changes = append(impact.changes, rel+": "+dep)
			}
			if dep == "settings" || dep == "tool.pyright" || kind == "typescript-javascript" && affectsEveryFile(dep, matched[dep]) {
				for _, file := range every {
					files[file] = true
				}
				continue
			}
			if _, updated := after[dep]; updated && before[dep] != "" && !matched[dep] && kind != "python" {
				unseen = append(unseen, dep)
			}
			// Python's module name need not be the distribution's.
			if kind == "python" && !matched[dep] {
				impact.warnings = append(impact.warnings, fmt.Sprintf("%s: no file imports a module named like %q; if it is imported under another name, check those files with check_errors paths", rel, dep))
			}
		}
		// Indirect dependencies, mostly: their types can reach the project
		// through the packages it does import.
		if len(unseen) > 0 {
			if len(unseen) > 5 {
				unseen = append(unseen[:5], fmt.Sprintf("%d more", len(unseen)-5))
			}
			impact.warnings = append(impact.warnings, fmt.Sprintf("%s: no source file imports %s, so what its update changes was not checked: build the project to confirm", rel, strings.Join(unseen, ", ")))
		}
	}
	impact.files = slices.Sorted(maps.Keys(files))
	return impact
}

// walkImporters reads the source files of one language under dir.
func (e *Engine) walkImporters(ctx context.Context, sessionKey, dir string, fn func(rel string, content []byte)) {
	top := filepath.Join(e.WS.Root(), filepath.FromSlash(dir))
	_ = filepath.WalkDir(top, func(p string, entry fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			return filepath.SkipAll
		}
		if entry.IsDir() {
			if p != top && e.skipSourceDir(p) {
				return filepath.SkipDir
			}
			// A nested module has its own requirements.
			if p != top && sessionKey == "go" {
				if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		rel, err := e.WS.Relative(p)
		if err != nil || !entry.Type().IsRegular() {
			return nil
		}
		if profile, err := language.FromPath(rel); err != nil || profile.SessionKey != sessionKey {
			return nil
		}
		if content, err := os.ReadFile(p); err == nil {
			fn(rel, content)
		}
		return nil
	})
}

var simpleRange = regexp.MustCompile(`^(\^|~|=|)v?(\d+\.\d+\.\d+)$`)

// notInstalled warns about changed npm dependencies whose installed version is
// not one the new range allows: the types checked against are then old.
func notInstalled(root, dir string, changed []string, ranges map[string]string) []string {
	var stale []string
	for _, dep := range changed {
		version := ""
		for d := filepath.Join(root, filepath.FromSlash(dir)); ; d = filepath.Dir(d) {
			data, err := os.ReadFile(filepath.Join(d, "node_modules", filepath.FromSlash(dep), "package.json"))
			var installed struct {
				Version string `json:"version"`
			}
			if err == nil && json.Unmarshal(data, &installed) == nil {
				version = installed.Version
				break
			}
			if d == root || d == filepath.Dir(d) {
				break
			}
		}
		m := simpleRange.FindStringSubmatch(ranges[dep])
		if version == "" || m != nil && !rangeAllows(m[1], "v"+m[2], "v"+version) {
			stale = append(stale, dep)
		}
	}
	if len(stale) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("the installed version of %s does not match package.json: run the install, then check again", strings.Join(stale, ", "))}
}

func rangeAllows(operator, want, have string) bool {
	switch {
	case semver.Compare(have, want) < 0:
		return false
	case operator == "^" && semver.Major(want) != "v0":
		return semver.Major(have) == semver.Major(want)
	case operator == "^" || operator == "~":
		return semver.MajorMinor(have) == semver.MajorMinor(want)
	}
	return semver.Compare(have, want) == 0
}

// installState changes when the changed packages are installed or replaced.
func installState(root, dir string, changed []string) string {
	var b strings.Builder
	for _, name := range append([]string{".package-lock.json"}, changed...) {
		if name != ".package-lock.json" {
			name = filepath.Join(filepath.FromSlash(name), "package.json")
		}
		for d := filepath.Join(root, filepath.FromSlash(dir)); ; d = filepath.Dir(d) {
			if info, err := os.Stat(filepath.Join(d, "node_modules", name)); err == nil {
				fmt.Fprintf(&b, "|%s %d %d", name, info.Size(), info.ModTime().UnixNano())
				break
			}
			if d == root || d == filepath.Dir(d) {
				break
			}
		}
	}
	return b.String()
}
