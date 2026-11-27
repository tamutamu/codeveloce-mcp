package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/simple-lsp-mcp/internal/config"
	"github.com/tamutamu/simple-lsp-mcp/internal/core"
	"github.com/tamutamu/simple-lsp-mcp/internal/workspace"
)

func TestRealGoSourceBudgetCountsDistinctEnclosingDeclarations(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls unavailable")
	}
	root := t.TempDir()
	code := "package fixture\n\nfunc target(v int) int { return v + 1 }\n\nfunc many() int {\n    sum := 0\n"
	for i := 0; i < 12; i++ {
		code += fmt.Sprintf("    sum += target(%d)\n", i)
	}
	code += "    return sum\n}\n\nfunc other() int { return target(99) }\n"
	for path, body := range map[string]string{
		"go.mod":     "module example.com/fixture\n\ngo 1.26.0\n",
		"fixture.go": code,
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Runtime{
		Workspace: root, RequestTimeout: 25 * time.Second, MaxResults: 100,
		Servers: map[string][]config.Server{"go": {{Command: "gopls", Directory: "."}}},
	}
	e := New(ws, cfg)
	defer e.Sessions.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	execute := func(bodyLimit int) []core.Location {
		result, err := e.Relationship(ctx, "find_references", "textDocument/references", "references", map[string]any{
			"path": "fixture.go", "line": 3, "column": 6, "include_declaration": true,
			"relation_view": "source", "source_limit": bodyLimit, "limit": 100,
		})
		if err != nil {
			t.Fatal(err)
		}
		if result["meta"].(core.Meta).Truncated {
			t.Fatal("semantic locations truncated")
		}
		return result["locations"].([]core.Location)
	}
	locs := execute(2)
	if len(locs) != 14 {
		t.Fatalf("expected target + 13 callsites; got %d", len(locs))
	}
	bodies := map[string]bool{}
	countBodies, reused, omitted := 0, 0, 0
	for _, loc := range locs {
		if loc.Source != "" {
			bodies[loc.Source] = true
			countBodies++
		}
		if loc.SourceReused != "" {
			reused++
		}
		if loc.SourceOmitted != "" {
			omitted++
		}
	}
	if countBodies != 2 || len(bodies) != 2 || reused != 11 || omitted != 1 {
		t.Fatalf("budget used by duplicate calls instead of distinct code: bodies=%d unique=%d reused=%d omitted=%d", countBodies, len(bodies), reused, omitted)
	}
	first := false
	second := false
	for body := range bodies {
		if strings.Contains(body, "func target(") {
			first = true
		}
		if strings.Contains(body, "func many(") {
			second = true
		}
	}
	if !first || !second {
		t.Fatalf("source budget did not capture two distinct functions: %v", bodies)
	}
	all := execute(3)
	newBody, reused, omitted := 0, 0, 0
	for _, loc := range all {
		if loc.Source != "" {
			newBody++
		}
		if loc.SourceReused != "" {
			reused++
		}
		if loc.SourceOmitted != "" {
			omitted++
		}
	}
	if len(all) != 14 || newBody != 3 || reused != 11 || omitted != 0 {
		t.Fatalf("expanded body budget lost semantic information: locations=%d bodies=%d reused=%d omitted=%d", len(all), newBody, reused, omitted)
	}
}
