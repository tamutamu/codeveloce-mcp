package tools

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/mod/modfile"
)

// goTarget is the Go declaration a search is about, used to tell whether a line
// of a file gopls did not load can refer to it. Without this every "New(" of a
// build-tagged file was reported as a possible use of any function called New.
type goTarget struct {
	name, dir, pkg, importPath string
	member                     bool // a method or field, used through a selector
}

// goTargetAt describes the declaration of name on the 0-based line of full,
// or nil when that cannot be told; then every line counts.
func (e *Engine) goTargetAt(full string, line int, name string) *goTarget {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, full, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	rel, err := e.WS.Relative(full)
	if err != nil {
		return nil
	}
	t := &goTarget{name: name, dir: path.Dir(rel), pkg: file.Name.Name, member: true}
	for dir := filepath.Dir(full); ; dir = filepath.Dir(dir) {
		if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			under, err := filepath.Rel(dir, filepath.Dir(full))
			module := modfile.ModulePath(data)
			if err != nil || module == "" {
				return nil
			}
			t.importPath = path.Join(module, filepath.ToSlash(under))
			break
		}
		if dir == e.WS.Root() || dir == filepath.Dir(dir) {
			return nil
		}
	}
	declares := func(id *ast.Ident) {
		if id.Name == name && fset.Position(id.Pos()).Line == line+1 {
			t.member = false
		}
	}
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				declares(d.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					declares(s.Name)
				case *ast.ValueSpec:
					for _, id := range s.Names {
						declares(id)
					}
				}
			}
		}
	}
	return t
}

// canRefer reports, for the lines of the Go file rel, whether one can use the
// declaration. A method or field is used through a selector that is not a
// package name, or as a composite literal key. Anything else is used by its
// bare name in its own package, or through the import of that package.
func (t *goTarget) canRefer(rel string, content []byte) func(line []byte) bool {
	if t == nil {
		return func([]byte) bool { return true }
	}
	imports := map[string]bool{} // local names of all imports
	qualifier, dot := "", false  // how this file imports the target's package
	if file, err := parser.ParseFile(token.NewFileSet(), "", content, parser.ImportsOnly); err == nil {
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			local := path.Base(imported)
			if imported == t.importPath {
				local = t.pkg
			}
			if spec.Name != nil {
				local = spec.Name.Name
			}
			imports[local] = true
			if imported == t.importPath {
				qualifier, dot = local, local == "."
			}
		}
	}
	samePackage := path.Dir(rel) == t.dir
	name := []byte(t.name)
	return func(line []byte) bool {
		if strings.HasPrefix(string(bytes.TrimSpace(line)), "//") {
			return false
		}
		for offset := 0; ; {
			i := bytes.Index(line[offset:], name)
			if i < 0 {
				return false
			}
			start, end := offset+i, offset+i+len(name)
			offset = end
			if start > 0 && identifierByte(line[start-1]) || end < len(line) && identifierByte(line[end]) {
				continue
			}
			selected := start > 0 && line[start-1] == '.'
			before := ""
			if selected {
				from := start - 1
				for from > 0 && identifierByte(line[from-1]) {
					from--
				}
				before = string(line[from : start-1])
			}
			declaration := bytes.HasPrefix(bytes.TrimSpace(line), []byte("func "))
			switch {
			case t.member:
				rest := bytes.TrimSpace(line[end:])
				key := !selected && bytes.HasPrefix(rest, []byte(":")) && !bytes.HasPrefix(rest, []byte(":="))
				if selected && !imports[before] || key {
					return true
				}
			case samePackage:
				if !selected {
					return true
				}
			case dot:
				if !selected && !declaration {
					return true
				}
			case qualifier != "":
				if selected && before == qualifier {
					return true
				}
			}
		}
	}
}
