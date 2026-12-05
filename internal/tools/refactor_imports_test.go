package tools

import (
	"fmt"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

func TestAmbiguousImports(t *testing.T) {
	missing := func(name string) []protocol.Diagnostic {
		return []protocol.Diagnostic{{Message: "Cannot find name '" + name + "'."}}
	}
	actions := []protocol.CodeAction{
		{Title: `Add import from "node:crypto"`, Diagnostics: missing("timingSafeEqual")},
		{Title: `Add import from "../../helper/cookie"`, Diagnostics: missing("getCookie")},
		{Title: `Add import from "../../utils/buffer"`, Diagnostics: missing("timingSafeEqual")},
		{Title: `Add missing function declaration 'timingSafeEqual'`, Diagnostics: missing("timingSafeEqual")},
		{Title: "Add all missing imports", Kind: "source.addMissingImports.ts"},
	}
	got := fmt.Sprint(ambiguousImports(actions))
	if got != "[map[modules:[node:crypto ../../utils/buffer] name:timingSafeEqual]]" {
		t.Fatal(got)
	}
}
