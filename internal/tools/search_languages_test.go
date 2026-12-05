package tools

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

// A monorepo with go.mod at the root and a frontend/package.json used to fail
// search_symbols with "language must be specified", and the public schema has
// no language field. Search every configured project language instead.
func TestSearchLanguagesCoversEveryConfiguredLanguage(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{Servers: map[string][]config.Server{
		"go":                    {{Command: "gopls"}},
		"typescript-javascript": {{Command: "typescript-language-server", Directory: "frontend"}},
		"css":                   {{Command: "css"}},
	}})
	got, err := e.searchLanguages("")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"go", "typescript"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("searchLanguages = %v, want %v", got, want)
	}
	if got, err := e.searchLanguages("python"); err != nil || !reflect.DeepEqual(got, []string{"python"}) {
		t.Fatalf("explicit language = %v, %v", got, err)
	}
	empty := New(ws, config.Runtime{Servers: map[string][]config.Server{}})
	if got, err := empty.searchLanguages(""); err != nil || !reflect.DeepEqual(got, []string{"go"}) {
		t.Fatalf("marker fallback = %v, %v", got, err)
	}
}
