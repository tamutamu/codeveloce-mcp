package tools

import (
	"path"
	"strings"
)

// Python's side of check_surface.go: modules are dotted paths, imports are
// `from m import a, b` (narrowed by name) or `import m` (anything), and a
// package's __init__.py re-exports what it imports.

// pyModuleKey is the dotted module of rel; a package for its __init__.py.
func pyModuleKey(rel string) string {
	rel = strings.TrimSuffix(rel, ".py")
	if path.Base(rel) == "__init__" {
		rel = path.Dir(rel)
	}
	return strings.ReplaceAll(rel, "/", ".")
}

// pyLookup finds the change of the module a dotted import names, also when
// the module lives under a source root (src/pkg/mod.py imported as pkg.mod).
func pyLookup(name string, visible map[string]*exportChange) (*exportChange, bool) {
	if c, ok := visible[name]; ok {
		return c, true
	}
	for key, c := range visible {
		if strings.HasSuffix(key, "."+name) {
			return c, true
		}
	}
	return nil, false
}

// pyFromBase resolves the module of `from <from> import …` written in rel.
func pyFromBase(rel, from string) (string, bool) {
	dots := len(from) - len(strings.TrimLeft(from, "."))
	base := strings.TrimLeft(from, ".")
	if dots == 0 {
		return base, base != ""
	}
	pkg := strings.Split(path.Dir(rel), "/")
	if path.Dir(rel) == "." {
		pkg = nil
	}
	if dots-1 > len(pkg) {
		return "", false
	}
	parts := append([]string{}, pkg[:len(pkg)-(dots-1)]...)
	if base != "" {
		parts = append(parts, base)
	}
	return strings.Join(parts, "."), len(parts) > 0
}

// pyImportedNames splits a `from … import` list into (imported, bound) pairs
// and reports a star import.
func pyImportedNames(list string) (pairs [][2]string, star bool) {
	for _, line := range strings.Split(list, "\n") {
		if i := strings.Index(line, "#"); i >= 0 {
			line = line[:i]
		}
		for _, item := range strings.Split(strings.Trim(strings.TrimSpace(line), "()\\"), ",") {
			fields := strings.Fields(strings.Trim(item, "() "))
			switch {
			case len(fields) == 0:
			case fields[0] == "*":
				star = true
			case len(fields) == 3 && fields[1] == "as":
				pairs = append(pairs, [2]string{fields[0], fields[2]})
			default:
				pairs = append(pairs, [2]string{fields[0], fields[0]})
			}
		}
	}
	return pairs, star
}

// pyAffected reports whether the file content (at rel) imports a name whose
// type changed in one of the visible modules, or imports such a module whole.
func pyAffected(content []byte, rel string, visible map[string]*exportChange) bool {
	for _, m := range pyImport.FindAllSubmatch(content, -1) {
		if len(m[3]) > 0 {
			// `import a.b`: anything of it may be used, also a submodule's.
			for _, name := range pyNames(m[3]) {
				if c, ok := pyLookup(name, visible); ok && !c.empty() {
					return true
				}
				for key, c := range visible {
					if (strings.HasPrefix(key, name+".") || strings.Contains(key, "."+name+".")) && !c.empty() {
						return true
					}
				}
			}
			continue
		}
		base, ok := pyFromBase(rel, string(m[1]))
		if !ok {
			continue
		}
		pairs, star := pyImportedNames(string(m[2]))
		if c, found := pyLookup(base, visible); found && !c.empty() {
			if star || c.all {
				return true
			}
			for _, p := range pairs {
				if c.names[p[0]] {
					return true
				}
			}
		}
		// `from pkg import mod` imports a module whole.
		for _, p := range pairs {
			if c, found := pyLookup(base+"."+p[0], visible); found && !c.empty() {
				return true
			}
		}
	}
	return false
}

// pyReexported returns what a package's __init__.py passes on of what the
// visible modules changed: the names it imports from them, under the names
// it binds them to.
func pyReexported(content []byte, rel string, visible map[string]*exportChange) *exportChange {
	out := &exportChange{names: map[string]bool{}}
	for _, m := range pyImport.FindAllSubmatch(content, -1) {
		if len(m[3]) > 0 {
			continue
		}
		base, ok := pyFromBase(rel, string(m[1]))
		if !ok {
			continue
		}
		pairs, star := pyImportedNames(string(m[2]))
		if c, found := pyLookup(base, visible); found && !c.empty() {
			if c.all {
				out.all = true
			}
			for n := range c.names {
				if star {
					out.names[n] = true
				}
			}
			for _, p := range pairs {
				if c.names[p[0]] {
					out.names[p[1]] = true
				}
			}
		}
		for _, p := range pairs {
			if c, found := pyLookup(base+"."+p[0], visible); found && !c.empty() {
				out.names[p[1]] = true // a submodule bound in the package
			}
		}
	}
	return out
}

// pyCommentOnly reports whether every line of r (1-based) is a `#` comment
// or blank.
func pyCommentOnly(lines []string, r lineRange) bool {
	if r.start < 1 || r.end > len(lines) {
		return false
	}
	for n := r.start; n <= r.end; n++ {
		if t := strings.TrimSpace(lines[n-1]); t != "" && !strings.HasPrefix(t, "#") {
			return false
		}
	}
	return true
}
