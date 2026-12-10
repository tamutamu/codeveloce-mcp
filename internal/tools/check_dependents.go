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

// pyImport matches `from a.b import …` and `import a.b`.
var pyImport = regexp.MustCompile(`(?m)^\s*(?:from\s+([\w.]+)\s+import|import\s+([\w.]+))`)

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
		var hit bool
		switch p.SessionKey {
		case "typescript-javascript":
			if len(tsTargets) > 0 {
				hit = importsTSTarget(full, rel, tsTargets)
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
			if len(pyModules) > 0 {
				hit = importsPyModule(full, pyModules)
			}
		}
		if hit {
			out = append(out, rel)
		}
		return nil
	})
	for dir := range goHitDirs {
		out = append(out, goFiles[dir]...)
	}
	sort.Strings(out)
	return out
}

func importsTSTarget(full, rel string, targets map[string]bool) bool {
	content, err := os.ReadFile(full)
	if err != nil || !bytes.Contains(content, []byte("./")) && !bytes.Contains(content, []byte("../")) {
		return false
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
				return true
			}
		}
	}
	return false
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

func importsPyModule(full string, modules map[string]bool) bool {
	content, err := os.ReadFile(full)
	if err != nil {
		return false
	}
	for _, m := range pyImport.FindAllSubmatch(content, -1) {
		mod := string(m[1])
		if mod == "" {
			mod = string(m[2])
		}
		if modules[mod] {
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
