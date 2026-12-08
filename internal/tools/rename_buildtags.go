package tools

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// gopls renames only the files it loaded, and it does not load a file behind a
// build tag it was not configured with (//go:build withdeploy). The agent then
// found those calls with rg, edited them with sed and ran `go vet -tags … ./...`
// (390 s on Hugo). For a package-level declaration the remaining uses in such
// files are unambiguous text: `alias.Old` in a file importing the declaring
// package, or `Old` in a file of that package. Those are rewritten with the
// rest of the rename. A method's uses need the receiver type, so they stay in
// not_renamed.

var goPackageClause = regexp.MustCompile(`(?m)^package\s+(\w+)`)

type buildTagRewrite struct {
	file plannedEditFile
	hits map[int]int // line (1-based) -> rewritten occurrences
}

// goBuildTagRewrites returns the extra file edits for build-constrained files.
// plan holds the language server's edits; the declaration is found there.
func (e *Engine) goBuildTagRewrites(root, oldName, newName string, plan []plannedEditFile) []buildTagRewrite {
	declRel, pkgName := goPackageLevelDeclaration(plan, oldName)
	if declRel == "" {
		return nil
	}
	declDir := path.Dir(declRel)
	importPath := goModulePath(e)
	if importPath == "" {
		return nil
	}
	if declDir != "." {
		importPath += "/" + declDir
	}
	planned := map[string]bool{}
	for _, f := range plan {
		planned[f.path] = true
	}
	var out []buildTagRewrite
	needle := []byte(oldName)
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
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}
		if scanned++; scanned > projectWarmMaxFiles {
			return filepath.SkipAll
		}
		rel, err := filepath.Rel(e.WS.Root(), full)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if planned[rel] {
			return nil
		}
		content, err := os.ReadFile(full)
		if err != nil || !bytes.Contains(content, needle) || !goBuildConstrained(content) {
			return nil
		}
		var pattern *regexp.Regexp
		if path.Dir(rel) == declDir {
			if m := goPackageClause.FindSubmatch(content); m == nil || string(m[1]) != pkgName {
				return nil
			}
			// An unqualified use; a selector (x.Old) is another type's member.
			pattern = regexp.MustCompile(`(^|[^\w.$])` + regexp.QuoteMeta(oldName) + `\b`)
		} else {
			alias := goImportAlias(content, importPath, pkgName)
			switch alias {
			case "", "_":
				return nil
			case ".":
				pattern = regexp.MustCompile(`(^|[^\w.$])` + regexp.QuoteMeta(oldName) + `\b`)
			default:
				pattern = regexp.MustCompile(`(^|[^\w.$])(` + regexp.QuoteMeta(alias) + `\.)` + regexp.QuoteMeta(oldName) + `\b`)
			}
		}
		hits := map[int]int{}
		lines := bytes.Split(content, []byte("\n"))
		for i, line := range lines {
			n := 0
			lines[i] = pattern.ReplaceAllFunc(line, func(m []byte) []byte {
				n++
				// m aliases line: build a new slice instead of appending to it.
				out := make([]byte, 0, len(m)-len(oldName)+len(newName))
				out = append(out, m[:len(m)-len(oldName)]...)
				return append(out, newName...)
			})
			if n > 0 {
				hits[i+1] = n
			}
		}
		if len(hits) == 0 {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		out = append(out, buildTagRewrite{
			file: plannedEditFile{path: rel, full: full, mode: info.Mode(), original: content, updated: bytes.Join(lines, []byte("\n"))},
			hits: hits,
		})
		return nil
	})
	return out
}

// goPackageLevelDeclaration finds `func Old(`, `type Old`, `var Old` or
// `const Old` at the start of a line in the files the server edited, and
// returns that file and its package name. A method (`func (r T) Old`) or a
// local name has no such line.
func goPackageLevelDeclaration(plan []plannedEditFile, oldName string) (string, string) {
	decl := regexp.MustCompile(`(?m)^(?:func|type|var|const)\s+` + regexp.QuoteMeta(oldName) + `\b`)
	for _, f := range plan {
		if !strings.HasSuffix(f.path, ".go") || !decl.Match(f.original) {
			continue
		}
		if m := goPackageClause.FindSubmatch(f.original); m != nil {
			return f.path, string(m[1])
		}
	}
	return "", ""
}

// goImportAlias returns the name a file uses for importPath: the explicit alias,
// or the package name. "" means the file does not import it.
func goImportAlias(content []byte, importPath, pkgName string) string {
	spec := regexp.MustCompile(`(?m)^\s*(?:import\s+)?([\w.]+\s+)?"` + regexp.QuoteMeta(importPath) + `"`)
	m := spec.FindSubmatch(content)
	if m == nil {
		return ""
	}
	if alias := strings.TrimSpace(string(m[1])); alias != "" {
		return alias
	}
	return pkgName
}
