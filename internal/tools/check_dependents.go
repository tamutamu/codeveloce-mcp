package tools

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/language"
)

// tsImportSpecifier matches the module of `import … from 'x'`, `export … from
// 'x'`, `import('x')`, `require('x')` and bare `import 'x'`.
var tsImportSpecifier = regexp.MustCompile(`(?:\bfrom\s*|\bimport\s*\(\s*|\brequire\s*\(\s*|^\s*import\s+)['"]([^'"\n]+)['"]`)

// goImportPath matches a quoted import path inside a Go import block or line.
var goImportPath = regexp.MustCompile(`"([^"\n]+)"`)

// pyImport matches `from a.b import x, y` (also relative: `from . import x`,
// `from ..a import (x,\n y)`) with the module in group 1 and the names in
// group 2, and `import a.b, c as d` with the modules in group 3.
var pyImport = regexp.MustCompile(`(?m)^[ \t]*(?:from[ \t]+(\.*[\w.]*)[ \t]+import[ \t]+(\([^)]*\)|[^\n]+)|import[ \t]+([^\n]+))`)

// dependentFiles lists the project files that import one of changed, so that
// check_errors also reports the errors an edit causes in its importers: a
// changed interface breaks its implementers, a changed return type breaks its
// callers. Checking only the edited file reported "No errors" for an interface
// change whose implementers no longer compiled. One directory walk with a
// cheap text scan; the language server still computes every diagnostic.
func (e *Engine) dependentFiles(changed []string) []string {
	root := e.WS.Root()
	isChanged := map[string]bool{}
	tsTargets := map[string]bool{} // workspace-relative path without extension
	goPackages := map[string]bool{}
	goDirs := map[string]bool{}
	pyModules := map[string]bool{}
	goModule := ""
	for _, rel := range changed {
		rel = filepath.ToSlash(rel)
		isChanged[rel] = true
		p, err := language.FromPath(rel)
		if err != nil {
			continue
		}
		switch p.SessionKey {
		case "typescript-javascript":
			base := strings.TrimSuffix(rel, path.Ext(rel))
			tsTargets[base] = true
			// './router' names router/index.ts only when no router.ts sits
			// beside the directory; module resolution tries the file first.
			if dir := path.Dir(base); path.Base(base) == "index" && !tsFileExists(root, dir) {
				tsTargets[dir] = true
			}
		case "go":
			if goModule == "" {
				goModule = goModulePath(e)
			}
			goDirs[path.Dir(rel)] = true
			if goModule != "" {
				dir := path.Dir(rel)
				if dir == "." {
					goPackages[goModule] = true
				} else {
					goPackages[goModule+"/"+dir] = true
				}
			}
		case "python":
			mod := strings.TrimSuffix(rel, ".py")
			mod = strings.TrimSuffix(mod, "/__init__")
			pyModules[strings.ReplaceAll(mod, "/", ".")] = true
		}
	}
	if len(tsTargets) == 0 && len(goDirs) == 0 && len(pyModules) == 0 {
		return nil
	}
	var out []string
	goFiles := map[string][]string{}
	goHitDirs := map[string]bool{}
	scanned := 0
	// Files that pass on what they import (a TypeScript `export … from`, a
	// Python package __init__) carry a change to their own importers: Hono's
	// index.ts and FastAPI's __init__.py re-export most of the API, and the
	// files importing those were never checked. Their importers are found in
	// further rounds over the file lists of the first walk.
	var tsFiles, pyFiles []string
	nextTS, nextPy := map[string]bool{}, map[string]bool{}
	hitSet := map[string]bool{}
	record := func(rel, key string, reexports bool) {
		hitSet[rel] = true
		out = append(out, rel)
		if !reexports {
			return
		}
		switch key {
		case "typescript-javascript":
			base := strings.TrimSuffix(rel, path.Ext(rel))
			nextTS[base] = true
			if dir := path.Dir(base); path.Base(base) == "index" && !tsFileExists(root, dir) {
				nextTS[dir] = true
			}
		case "python":
			if path.Base(rel) == "__init__.py" && path.Dir(rel) != "." {
				nextPy[strings.ReplaceAll(path.Dir(rel), "/", ".")] = true
			}
		}
	}
	_ = filepath.WalkDir(root, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if full != root && (workspaceListExcludedDirs[entry.Name()] || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, full)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if isChanged[rel] {
			return nil
		}
		p, err := language.FromPath(rel)
		if err != nil {
			return nil
		}
		if scanned++; scanned > projectWarmMaxFiles {
			return filepath.SkipAll
		}
		switch p.SessionKey {
		case "typescript-javascript":
			tsFiles = append(tsFiles, rel)
			if len(tsTargets) > 0 {
				if hit, reexports := importsTSTarget(full, rel, tsTargets); hit {
					record(rel, p.SessionKey, reexports)
				}
			}
		case "go":
			// Go type-checks a package as a whole: a file that calls a
			// changed method through a field of another file's type breaks
			// without importing the changed package. So every file of the
			// changed packages and of each importing package is a dependent.
			dir := path.Dir(rel)
			goFiles[dir] = append(goFiles[dir], rel)
			if goDirs[dir] || len(goPackages) > 0 && importsGoPackage(full, goPackages) {
				goHitDirs[dir] = true
			}
		case "python":
			pyFiles = append(pyFiles, rel)
			if len(pyModules) > 0 && importsPyModule(full, rel, pyModules) {
				record(rel, p.SessionKey, true)
			}
		}
		return nil
	})
	// Direct importers first, then each re-export hop: when the list is
	// longer than a limit, the files nearest to the change are the ones checked.
	sort.Strings(out)
	for round := 0; round < dependentRounds && len(nextTS)+len(nextPy) > 0; round++ {
		start := len(out)
		ts, py := nextTS, nextPy
		nextTS, nextPy = map[string]bool{}, map[string]bool{}
		if len(ts) > 0 {
			for _, rel := range tsFiles {
				if hitSet[rel] {
					continue
				}
				if hit, reexports := importsTSTarget(filepath.Join(root, filepath.FromSlash(rel)), rel, ts); hit {
					record(rel, "typescript-javascript", reexports)
				}
			}
		}
		if len(py) > 0 {
			for _, rel := range pyFiles {
				if !hitSet[rel] && importsPyModule(filepath.Join(root, filepath.FromSlash(rel)), rel, py) {
					record(rel, "python", true)
				}
			}
		}
		sort.Strings(out[start:])
	}
	var goOut []string
	for dir := range goHitDirs {
		goOut = append(goOut, goFiles[dir]...)
	}
	sort.Strings(goOut)
	return append(out, goOut...)
}

// dependentRounds bounds how many re-export hops are followed.
const dependentRounds = 4

// importsTSTarget reports whether the file imports one of targets, and whether
// it also re-exports from one (`export * from './x'`, `export { a } from`).
func importsTSTarget(full, rel string, targets map[string]bool) (hit, reexports bool) {
	content, err := os.ReadFile(full)
	if err != nil || !bytes.Contains(content, []byte("./")) && !bytes.Contains(content, []byte("../")) {
		return false, false
	}
	dir := path.Dir(rel)
	for _, line := range bytes.Split(content, []byte("\n")) {
		if !bytes.Contains(line, []byte("'.")) && !bytes.Contains(line, []byte(`".`)) {
			continue
		}
		for _, m := range tsImportSpecifier.FindAllSubmatch(line, -1) {
			spec := string(m[1])
			if !strings.HasPrefix(spec, ".") {
				continue
			}
			resolved := path.Clean(path.Join(dir, spec))
			if targets[resolved] || targets[strings.TrimSuffix(resolved, path.Ext(resolved))] {
				hit = true
				if bytes.HasPrefix(bytes.TrimSpace(line), []byte("export")) {
					return true, true
				}
			}
		}
	}
	return hit, false
}

func importsGoPackage(full string, packages map[string]bool) bool {
	content, err := os.ReadFile(full)
	if err != nil {
		return false
	}
	// Imports end where the first declaration starts.
	if cut := bytes.Index(content, []byte("\nfunc ")); cut >= 0 {
		content = content[:cut]
	}
	for _, m := range goImportPath.FindAllSubmatch(content, -1) {
		if packages[string(m[1])] {
			return true
		}
	}
	return false
}

// importsPyModule reports whether the Python file rel imports one of the
// changed modules (dotted paths from the workspace root). Relative imports
// are resolved against the file's package; `from pkg import mod` names the
// module pkg.mod; and a changed src/pkg/mod.py is matched by `pkg.mod`,
// because the import root is often a subdirectory. A relative-only matcher
// reported "No errors" for FastAPI after a function its __init__ re-exports
// was renamed.
func importsPyModule(full, rel string, modules map[string]bool) bool {
	content, err := os.ReadFile(full)
	if err != nil || !bytes.Contains(content, []byte("import")) {
		return false
	}
	pkg := strings.Split(path.Dir(rel), "/")
	if path.Dir(rel) == "." {
		pkg = nil
	}
	for _, m := range pyImport.FindAllSubmatch(content, -1) {
		if len(m[3]) > 0 {
			for _, name := range pyNames(m[3]) {
				if pyModuleChanged(name, modules) {
					return true
				}
			}
			continue
		}
		from := string(m[1])
		dots := len(from) - len(strings.TrimLeft(from, "."))
		base := strings.TrimLeft(from, ".")
		if dots > 0 {
			if dots-1 > len(pkg) {
				continue
			}
			parts := append([]string{}, pkg[:len(pkg)-(dots-1)]...)
			if base != "" {
				parts = append(parts, base)
			}
			base = strings.Join(parts, ".")
		}
		if base != "" && pyModuleChanged(base, modules) {
			return true
		}
		for _, name := range pyNames(m[2]) {
			candidate := name
			if base != "" {
				candidate = base + "." + name
			}
			if pyModuleChanged(candidate, modules) {
				return true
			}
		}
	}
	return false
}

// pyNames splits the name list of an import statement, dropping parentheses,
// comments and `as` aliases.
func pyNames(list []byte) []string {
	var out []string
	for _, line := range strings.Split(string(list), "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		for _, item := range strings.Split(strings.Trim(strings.TrimSpace(line), "()\\"), ",") {
			if fields := strings.Fields(strings.Trim(item, "() ")); len(fields) > 0 && fields[0] != "*" {
				out = append(out, fields[0])
			}
		}
	}
	return out
}

// pyModuleChanged matches an imported dotted name against the changed modules,
// also as the tail of one (src/pkg/mod.py imported as pkg.mod).
func pyModuleChanged(name string, modules map[string]bool) bool {
	if modules[name] {
		return true
	}
	for module := range modules {
		if strings.HasSuffix(module, "."+name) {
			return true
		}
	}
	return false
}

func tsFileExists(root, base string) bool {
	for _, ext := range []string{".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs"} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(base+ext))); err == nil {
			return true
		}
	}
	return false
}

// tsUninstalledPackage returns the directory of the npm package holding rel
// when that package is not the one of any changed file and its dependencies
// are not installed (a package.json without node_modules beside it), e.g.
// Hono's benchmarks/query-param. Its files fail with "Cannot find module" and
// implicit-any errors whatever the edit, so checking them only reported
// errors the agent then had to rule out. "" means check the file.
func tsUninstalledPackage(root, rel string, changedPackages map[string]bool, cache map[string]string) string {
	dir := path.Dir(rel)
	pkg, ok := cache[dir]
	if !ok {
		pkg = tsPackageDir(root, dir)
		cache[dir] = pkg
	}
	if pkg == "" || pkg == "." || changedPackages[pkg] {
		return ""
	}
	if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(pkg), "node_modules")); err == nil && info.IsDir() {
		return ""
	}
	return pkg
}

// tsPackageDir is the nearest directory at or above dir (workspace-relative)
// that holds a package.json, "." for the root, or "" when none does.
func tsPackageDir(root, dir string) string {
	for {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir), "package.json")); err == nil {
			return dir
		}
		if dir == "." || dir == "/" || dir == "" {
			return ""
		}
		dir = path.Dir(dir)
	}
}
