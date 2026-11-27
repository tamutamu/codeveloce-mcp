package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tamutamu/simple-lsp-mcp/internal/config"
	"github.com/tamutamu/simple-lsp-mcp/internal/core"
	"github.com/tamutamu/simple-lsp-mcp/internal/language"
	"github.com/tamutamu/simple-lsp-mcp/internal/workspace"
)

// A common name such as Error or New in a large repository exceeded the warm
// limit and failed the whole read with "narrow the workspace/profile", which
// the agent cannot do. A read with a report keeps the partial warm-up and is
// marked incomplete; a rename (no report) still fails closed.
func TestWarmLimitIsPartialOnlyWhenReported(t *testing.T) {
	limit := core.NewError(core.IncompleteSearch, "project warm-up found more than 512 candidate files")

	if err := warmLimit(context.Background(), limit); !errors.Is(err, limit) && err != limit {
		t.Fatalf("without a report the limit must stay an error, got %v", err)
	}

	ctx, finish := WithWarmReport(context.Background())
	if err := warmLimit(ctx, limit); err == nil {
		t.Fatal("a reported limit must stop the walk")
	} else if !isWarmStop(err) {
		t.Fatalf("a reported limit must stop the walk quietly, got %v", err)
	}
	out := map[string]any{"locations": []core.Location{}, "meta": core.Meta{Complete: true}}
	finish(out)
	meta := out["meta"].(core.Meta)
	if meta.Complete || len(meta.Warnings) != 1 {
		t.Fatalf("meta after partial warm-up = %+v", meta)
	}
}

// Every call used to read every source file again. A repeated query reuses
// the candidate list until a source file changes.
func TestProjectCandidatesAreCachedUntilAFileChanges(t *testing.T) {
	root := t.TempDir()
	write := func(rel, content string) {
		if err := os.WriteFile(filepath.Join(root, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.ts", "export const target = 1\n")
	write("b.ts", "export const other = 1\n")
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := New(ws, config.Runtime{})
	p, _ := language.ForLanguage("typescript")
	first, err := e.projectCandidates(context.Background(), p, root, "target", false, false)
	if err != nil || len(first) != 1 {
		t.Fatalf("first = %v, %v", first, err)
	}
	reads := candidateReads.Load()
	again, err := e.projectCandidates(context.Background(), p, root, "target", false, false)
	if err != nil || len(again) != 1 {
		t.Fatalf("again = %v, %v", again, err)
	}
	if candidateReads.Load() != reads {
		t.Fatal("an unchanged tree was read again")
	}
	future := time.Now().Add(2 * time.Second)
	write("b.ts", "import { target } from './a'\n")
	if err := os.Chtimes(filepath.Join(root, "b.ts"), future, future); err != nil {
		t.Fatal(err)
	}
	changed, err := e.projectCandidates(context.Background(), p, root, "target", false, false)
	if err != nil || len(changed) != 2 {
		t.Fatalf("after an edit = %v, %v", changed, err)
	}
}
