package tools

import (
	"bytes"
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/document"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
)

// migrateUses redirects uses between two existing exported Go functions.
// A normal rename would also change the declaration, colliding with the
// destination. Validate the proposed bindings in gopls before writing.
func (e *Engine) migrateUses(ctx context.Context, in map[string]any) (map[string]any, error) {
	path, oldName, newName := stringVal(in, "path"), stringVal(in, "symbol_path"), stringVal(in, "new_name")
	if !strings.HasSuffix(path, ".go") || !token.IsIdentifier(oldName) || !token.IsIdentifier(newName) || !token.IsExported(oldName) || !token.IsExported(newName) || oldName == newName {
		return nil, core.NewError(core.InvalidArgument, "uses_only requires two different exported Go function names and their declaration file")
	}
	// Shared sessions must never see the speculative documents.
	e.OverlayMu.Lock()
	defer e.OverlayMu.Unlock()
	_, s, decl, _, err := e.target(ctx, map[string]any{"path": path, "symbol_path": oldName})
	if err != nil {
		return nil, err
	}
	fs := token.NewFileSet()
	path = relativeMust(e, decl.Path)
	tree, err := parser.ParseFile(fs, path, decl.Text, parser.SkipObjectResolution)
	if err != nil {
		return nil, core.NewError(core.InvalidArgument, "cannot parse the declaration file")
	}
	funcs := map[string]*ast.FuncDecl{}
	for _, d := range tree.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Recv == nil {
			funcs[fn.Name.Name] = fn
		}
	}
	if funcs[oldName] == nil || funcs[newName] == nil {
		return nil, core.NewError(core.InvalidArgument, "both package functions must exist in the same Go file")
	}
	args := map[string]any{"path": path, "symbol_path": oldName}
	refs, err := e.Relationship(ctx, "find_references", "textDocument/references", "references", args)
	if err != nil {
		return nil, err
	}
	if !refs["meta"].(core.Meta).Complete {
		return nil, core.NewError(core.IncompleteSearch, "too many references to migrate safely")
	}
	enc := s.Capabilities().PositionEncoding
	edits := protocol.WorkspaceEdit{Changes: map[string][]protocol.TextEdit{}}
	originals := map[string][]byte{}
	for _, loc := range refs["locations"].([]core.Location) {
		if loc.Path == path {
			for _, name := range []string{oldName, newName} {
				fn := funcs[name]
				if loc.Range.Start.Line >= fs.PositionFor(fn.Pos(), false).Line && loc.Range.Start.Line <= fs.PositionFor(fn.End(), false).Line {
					return nil, core.NewError(core.InvalidArgument, "migration would edit one of the two functions")
				}
			}
		}
		full, err := e.WS.Resolve(loc.Path)
		if err != nil {
			return nil, err
		}
		if _, ok := originals[loc.Path]; !ok {
			text, err := os.ReadFile(full)
			if err != nil {
				return nil, err
			}
			originals[loc.Path] = text
		}
		src := originals[loc.Path]
		a, aerr := byteOffsetAtCorePosition(src, loc.Range.Start)
		b, berr := byteOffsetAtCorePosition(src, loc.Range.End)
		if aerr != nil || berr != nil || b < a || string(src[a:b]) != oldName {
			return nil, core.NewError(core.StaleSymbol, "reference changed in "+loc.Path)
		}
		start, err := document.ToLSP(src, loc.Range.Start, enc)
		if err != nil {
			return nil, err
		}
		end, err := document.ToLSP(src, loc.Range.End, enc)
		if err != nil {
			return nil, err
		}
		uri := document.FileURI(full)
		edits.Changes[uri] = append(edits.Changes[uri], protocol.TextEdit{Range: protocol.Range{Start: start, End: end}, NewText: newName})
	}
	plan, files, n, err := e.workspaceEditPlan(edits, enc)
	if err != nil {
		return nil, err
	}
	for _, file := range plan {
		if !bytes.Equal(originals[file.path], file.original) {
			return nil, core.NewError(core.StaleSymbol, file.path+" changed during migration")
		}
	}
	if len(plan) > 0 {
		if err := e.verifyMigration(ctx, s, decl, plan, oldName, newName); err != nil {
			return nil, err
		}
	}
	out := map[string]any{"uses_only": true, "old_name": oldName, "new_name": newName, "applied": false, "file_count": len(files), "edit_count": n, "files": files}
	if in["apply"] != true {
		return compactRenamePreview(out), nil
	}
	if b, err := os.ReadFile(decl.Path); err != nil || !bytes.Equal(b, decl.Text) {
		return nil, core.NewError(core.StaleSymbol, "declarations changed during migration")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	warnings, err := e.applyWorkspaceEditPlan(ctx, plan)
	if err != nil {
		return nil, err
	}
	out["applied"] = true
	if len(warnings) > 0 {
		out["warnings"] = warnings
	}
	// Re-query after the write. Any new caller belongs to a later snapshot
	// and must be reported instead of being silently overwritten.
	args["relation_view"] = "lines"
	remaining, err := e.Relationship(ctx, "find_references", "textDocument/references", "references", args)
	if err != nil || !remaining["meta"].(core.Meta).Complete {
		out["remaining_unknown"] = true
	} else {
		locs := remaining["locations"].([]core.Location)
		out["remaining_count"] = len(locs)
		if len(locs) > 0 {
			out["remaining"] = locs[:min(5, len(locs))]
		}
	}
	return compactAppliedRename(out), nil
}

func (e *Engine) verifyMigration(ctx context.Context, s *session.Session, decl document.Document, plan []plannedEditFile, oldName, newName string) error {
	defer func() {
		for _, file := range plan {
			_, _ = e.Docs.Sync(context.WithoutCancel(ctx), s, file.full, "go")
		}
	}()
	for _, file := range plan {
		if err := e.Docs.Overlay(s, file.full, "go", file.updated); err != nil {
			return err
		}
	}
	syms, err := e.symbolsOf(ctx, reviewFile{rel: decl.Path, p: language.Profile{SessionKey: "go"}, s: s}, decl.URI)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(syms, func(x reviewSymbol) bool { return x.key == newName })
	if i < 0 {
		return core.NewError(core.IncompleteSearch, "destination declaration unavailable")
	}
	pos := syms[i].sel
	enc := s.Capabilities().PositionEncoding
	var refs []protocol.Location
	params := map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: decl.URI}, "position": pos, "context": map[string]bool{"includeDeclaration": false}}
	callCtx, cancel := e.callContext(ctx)
	defer cancel()
	if err := s.Request(callCtx, "textDocument/references", params, &refs); err != nil {
		return err
	}
	type key struct {
		uri string
		pos protocol.Position
	}
	targets := map[key]bool{}
	for _, ref := range refs {
		targets[key{ref.URI, ref.Range.Start}] = true
	}
	for _, file := range plan {
		uri := document.FileURI(file.full)
		line, delta := 0, 0
		for _, edit := range file.edits {
			p := edit.Range.Start
			if p.Line != line {
				line, delta = p.Line, 0
			}
			p.Column += delta
			loc, err := document.ToLSP(file.updated, p, enc)
			if err != nil || !targets[key{uri, loc}] {
				return core.NewError(core.InvalidArgument, fmt.Sprintf("%s:%d would not refer to %s", file.path, p.Line, newName))
			}
			delta += utf8.RuneCountInString(newName) - utf8.RuneCountInString(oldName)
		}
		ds, err := e.jobDiagnostics(ctx, checkJob{rel: file.path, full: file.full, key: "go", s: s})
		if err != nil {
			return err
		}
		for _, d := range ds {
			if d.Severity == "error" {
				return core.NewError(core.InvalidArgument, fmt.Sprintf("migration blocked by %s:%d: %s", d.Path, d.Range.Start.Line, d.Message))
			}
		}
	}
	return nil
}
