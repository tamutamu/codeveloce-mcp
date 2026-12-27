package tools

import (
	"context"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// Use the project's Go build context, without fetching dependencies or
// automatically upgrading the Go toolchain. A configured packages driver
// could execute an arbitrary program, so the graph always uses go list.
func graphGoConfig(ctx context.Context, dir string, mode packages.LoadMode) *packages.Config {
	modFlag := "-mod=readonly"
	// Respect an installed vendor tree in the nearest module or workspace.
	for current := dir; ; current = filepath.Dir(current) {
		if _, err := os.Stat(filepath.Join(current, "vendor", "modules.txt")); err == nil {
			modFlag = "-mod=vendor"
			break
		}
		if _, err := os.Stat(filepath.Join(current, "go.work")); err == nil {
			break
		}
		if _, err := os.Stat(filepath.Join(current, "go.mod")); err == nil {
			break
		}
		if current == filepath.Dir(current) {
			break
		}
	}
	return &packages.Config{
		Context: ctx, Dir: dir, Mode: mode,
		Env:        append(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GONOPROXY=none", "GOVCS=*:off", "GOTOOLCHAIN=local", "GOPACKAGESDRIVER=off"),
		BuildFlags: []string{modFlag},
	}
}

func (e *Engine) ArchitectureGraph(ctx context.Context, path string) (core.CodeGraph, error) {
	dir := e.WS.Root()
	if path != "." {
		resolved, err := e.WS.Resolve(e.WS.Normalize(path))
		if err != nil {
			return core.CodeGraph{}, err
		}
		info, err := os.Stat(resolved)
		if err != nil {
			return core.CodeGraph{}, err
		}
		dir = resolved
		if !info.IsDir() {
			dir = filepath.Dir(resolved)
		}
	}
	scope, err := e.WS.Relative(dir)
	if err != nil {
		return core.CodeGraph{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	cfg := graphGoConfig(ctx, dir, packages.NeedName|packages.NeedFiles|packages.NeedImports|packages.NeedModule)
	pkgs, err := packages.Load(cfg, "./...")
	if err != nil {
		return core.CodeGraph{}, err
	}
	b := newGraph("Go package architecture", "Go build packages under "+scope+"; arrows point from importing package to imported package. Test variants are excluded. External and out-of-scope dependencies are shown as boundary nodes.")
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].PkgPath < pkgs[j].PkgPath })
	local := map[string]bool{}
	for _, p := range pkgs {
		for _, problem := range p.Errors {
			b.warn(problem.Error())
		}
		for _, file := range p.GoFiles {
			rel, err := e.WS.Relative(file)
			if err != nil {
				continue
			}
			if _, err = e.WS.Resolve(rel); err != nil {
				continue
			}
			local[p.PkgPath] = true
			b.addNode(core.GraphNode{ID: p.PkgPath, Label: p.PkgPath, Kind: "package", Path: rel, Line: 1, Detail: fmt.Sprintf("%d Go files", len(p.GoFiles))})
			break
		}
	}
	if len(b.graph.Nodes) == 0 {
		return core.CodeGraph{}, core.NewError(core.SymbolNotFound, "no Go packages found under the selected path; select a Go module or package directory")
	}
	// Prioritize workspace packages, then add exact import edges including
	// external leaves. The import path comes from go list, not text matching.
	for _, p := range pkgs {
		if _, ok := b.nodes[p.PkgPath]; !ok {
			continue
		}
		imports := make([]string, 0, len(p.Imports))
		for name := range p.Imports {
			imports = append(imports, name)
		}
		sort.Strings(imports)
		for _, name := range imports {
			if local[name] {
				b.addEdge(p.PkgPath, name, "imports")
				continue
			}
			if b.addNode(core.GraphNode{ID: name, Label: name, Kind: "external", Detail: "Imported package outside the selected scope."}) {
				b.addEdge(p.PkgPath, name, "imports")
			}
		}
	}
	return b.graph, nil
}

// GoDataFlowGraph resolves the declaration with the live LSP, then builds
// typed SSA for the containing Go package. The displayed edges are explicit
// SSA value dependencies inside that one function.
func (e *Engine) GoDataFlowGraph(ctx context.Context, in map[string]any) (core.CodeGraph, error) {
	path := stringVal(in, "path")
	if !strings.EqualFold(filepath.Ext(path), ".go") {
		return core.CodeGraph{}, core.NewError(core.InvalidArgument, "data_flow currently supports Go functions")
	}
	_, s, d, pos, err := e.target(ctx, in)
	if err != nil {
		return core.CodeGraph{}, err
	}
	selected, err := document.FromLSP(d.Text, pos, s.Capabilities().PositionEncoding)
	if err != nil {
		return core.CodeGraph{}, err
	}
	return e.goDataFlowAt(ctx, d.Path, selected)
}

func (e *Engine) goDataFlowAt(ctx context.Context, filename string, selected core.Position) (core.CodeGraph, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	text, err := os.ReadFile(filename)
	if err != nil {
		return core.CodeGraph{}, err
	}
	bytePos, err := document.ToLSP(text, selected, "utf-8")
	if err != nil {
		return core.CodeGraph{}, err
	}
	cfg := graphGoConfig(ctx, filepath.Dir(filename), packages.LoadSyntax)
	cfg.Tests = strings.HasSuffix(filename, "_test.go")
	pkgs, err := packages.Load(cfg, "file="+filename)
	if err != nil {
		return core.CodeGraph{}, err
	}
	for _, p := range pkgs {
		if p.IllTyped || len(p.Errors) > 0 {
			continue
		}
		for _, file := range p.Syntax {
			if p.Fset.Position(file.Pos()).Filename != filename {
				continue
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				// The LSP target identifies the declaration by source
				// location, including methods and same-named symbols.
				location := p.Fset.Position(fn.Name.Pos())
				if location.Line != selected.Line || location.Column != bytePos.Character+1 {
					continue
				}
				obj, ok := p.TypesInfo.Defs[fn.Name].(*types.Func)
				if !ok {
					continue
				}
				prog, built := ssautil.Packages([]*packages.Package{p}, ssa.InstantiateGenerics)
				if len(built) == 0 || built[0] == nil {
					continue
				}
				built[0].Build()
				function := prog.FuncValue(obj)
				if function == nil || function.Blocks == nil {
					continue
				}
				return e.ssaGraph(function, prog.Fset), nil
			}
		}
	}
	return core.CodeGraph{}, core.NewError(core.SymbolNotFound, "could not build SSA for this function; check that it compiles, is active in this build, and dependencies are installed")
}

func (e *Engine) ssaGraph(fn *ssa.Function, fset *token.FileSet) core.CodeGraph {
	b := newGraph("Go data flow · "+fn.String(), "Static SSA value dependencies within one function. Arrows point from operands to consumers. Call bodies, execution order, and memory aliasing are outside this scope.")
	values := map[ssa.Value]string{}
	seq := 0
	add := func(label, kind, detail string, pos token.Pos) string {
		seq++
		id := fmt.Sprintf("v%d", seq)
		n := core.GraphNode{ID: id, Label: label, Kind: kind, Detail: detail}
		if physical := fset.Position(pos); physical.IsValid() {
			if rel, err := e.WS.Relative(physical.Filename); err == nil {
				n.Path = rel
				n.Line = physical.Line
				n.Preview = e.graphSource(rel, physical.Line)
			}
		}
		if !b.addNode(n) {
			return ""
		}
		return id
	}
	valueNode := func(v ssa.Value) string {
		if id, ok := values[v]; ok {
			return id
		}
		kind := "value"
		switch v.(type) {
		case *ssa.Parameter:
			kind = "parameter"
		case *ssa.FreeVar:
			kind = "captured"
		case *ssa.Const:
			kind = "constant"
		case *ssa.Global:
			kind = "global"
		case *ssa.Function, *ssa.Builtin:
			kind = "function"
		}
		id := add(v.String(), kind, types.TypeString(v.Type(), nil), v.Pos())
		values[v] = id
		return id
	}
	for _, param := range fn.Params {
		valueNode(param)
	}
	for _, free := range fn.FreeVars {
		valueNode(free)
	}
	instructions := map[ssa.Instruction]string{}
	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			kind := "operation"
			switch instr.(type) {
			case *ssa.Return:
				kind = "return"
			case *ssa.Phi:
				kind = "merge"
			case *ssa.Store, *ssa.MapUpdate, *ssa.Send:
				kind = "write"
			case *ssa.Call, *ssa.Go, *ssa.Defer:
				kind = "call"
			case *ssa.If:
				kind = "condition"
			case *ssa.Jump, *ssa.DebugRef:
				continue
			}
			label := instr.String()
			if val, ok := instr.(ssa.Value); ok {
				label = val.Name() + " = " + label
			}
			id := add(label, kind, fmt.Sprintf("SSA block %d", block.Index), instr.Pos())
			instructions[instr] = id
			if value, ok := instr.(ssa.Value); ok {
				values[value] = id
			}
			if id == "" && b.graph.Meta.Truncated {
				break
			}
		}
		if b.graph.Meta.Truncated {
			break
		}
	}
	for _, block := range fn.Blocks {
		for _, instr := range block.Instrs {
			id := instructions[instr]
			if id == "" {
				continue
			}
			for index, operand := range instr.Operands(nil) {
				if operand == nil || *operand == nil {
					continue
				}
				source := valueNode(*operand)
				if source == "" {
					continue
				}
				label := "operand"
				if _, ok := instr.(*ssa.Return); ok {
					label = fmt.Sprintf("result %d", index+1)
				}
				b.addEdge(source, id, label)
			}
		}
	}
	return b.graph
}
