package tools

import (
	"testing"

	"github.com/tamutamu/simple-lsp-mcp/internal/lsp/protocol"
)

func lspRange(startLine, endLine int) protocol.Range {
	return protocol.Range{Start: protocol.Position{Line: startLine}, End: protocol.Position{Line: endLine, Character: 1}}
}

// TypeORM's SubjectDatabaseEntityLoader.load defines an arrow function
// loadSubjectGroup that makes the call. The call hierarchy names the arrow
// function; the agent asked which methods call the target, which is load.
func TestEnclosingCallableNamesTheOutermostMethod(t *testing.T) {
	tree := []protocol.DocumentSymbol{{
		Name: "SubjectDatabaseEntityLoader", Kind: 5, Range: lspRange(0, 20),
		Children: []protocol.DocumentSymbol{{
			Name: "load", Kind: 6, Range: lspRange(4, 18),
			Children: []protocol.DocumentSymbol{{Name: "loadSubjectGroup", Kind: 13, Range: lspRange(5, 10)}},
		}},
	}}
	got, ok := enclosingCallable(tree, protocol.Position{Line: 6, Character: 8}, "loadSubjectGroup")
	if !ok || got != "SubjectDatabaseEntityLoader.load" {
		t.Fatalf("enclosingCallable = %q, %v", got, ok)
	}
	// A method that is itself the caller needs no rewrite.
	if got, ok := enclosingCallable(tree, protocol.Position{Line: 12, Character: 4}, "load"); ok {
		t.Fatalf("a direct method caller was rewritten to %q", got)
	}
	// A top-level function is not inside another callable.
	top := []protocol.DocumentSymbol{{Name: "helper", Kind: 12, Range: lspRange(0, 5)}}
	if got, ok := enclosingCallable(top, protocol.Position{Line: 2}, "helper"); ok {
		t.Fatalf("a top-level caller was rewritten to %q", got)
	}
}
