package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

// manyChanges is a Go module of n functions, each in its own file with one
// caller that the change does not touch.
func manyChanges(t *testing.T, n int) *Engine {
	t.Helper()
	files := map[string]string{"go.mod": "module example.org/m\n\ngo 1.23\n"}
	for i := range n {
		files[fmt.Sprintf("f%02d.go", i)] = fmt.Sprintf("package m\n\nfunc F%02d() int { return %d }\n", i, i)
		files[fmt.Sprintf("use%02d.go", i)] = fmt.Sprintf("package m\n\nvar V%02d = F%02d()\n", i, i)
	}
	e, root := assistEngine(t, files, "go", "gopls")
	commitFixture(t, root)
	for i := range n {
		writeWorkspaceFile(t, root, fmt.Sprintf("f%02d.go", i), fmt.Sprintf("package m\n\nfunc F%02d() int { return %d }\n", i, i+1))
	}
	return e
}

func reviewedUses(t *testing.T, e *Engine, in map[string]any) ([]string, map[string]any) {
	t.Helper()
	out, err := e.ReviewChanges(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	var uses []string
	for _, f := range out["findings"].([]reviewFinding) {
		if f.Kind == "use" {
			uses = append(uses, f.Path)
		}
	}
	slices.Sort(uses)
	return uses, out
}

// A change larger than 24 declarations or 40 files was inspected in part.
func TestRealReviewInspectsEveryDeclaration(t *testing.T) {
	uses, out := reviewedUses(t, manyChanges(t, 45), map[string]any{"limit": 200})
	if meta := out["meta"].(core.Meta); len(uses) != 45 || !meta.Complete {
		t.Errorf("uses = %d %+v", len(uses), meta)
	}
}

// What does not fit in one call can be asked for in the next.
func TestRealReviewContinuesFromAnOffset(t *testing.T) {
	old := reviewBudget
	reviewBudget = time.Nanosecond
	t.Cleanup(func() { reviewBudget = old })
	e := manyChanges(t, 3)
	uses, out := reviewedUses(t, e, nil)
	meta := out["meta"].(core.Meta)
	if !slices.Equal(uses, []string{"use00.go"}) || meta.Complete || !strings.Contains(strings.Join(meta.Warnings, "\n"), "offset=1") {
		t.Fatalf("first call: %v %+v", uses, meta)
	}
	if uses, _ = reviewedUses(t, e, map[string]any{"offset": 1}); !slices.Equal(uses, []string{"use01.go"}) {
		t.Errorf("offset 1: %v", uses)
	}
	uses, out = reviewedUses(t, e, map[string]any{"offset": 2})
	if !slices.Equal(uses, []string{"use02.go"}) || !out["meta"].(core.Meta).Complete {
		t.Errorf("last: %v %+v", uses, out["meta"])
	}
}

// A build constraint that the build satisfies does not take the file out.
func TestRealBuildConstrainedFileInTheBuildIsChecked(t *testing.T) {
	const head = "//go:build !plan9\n\npackage m\n\n"
	e, root := assistEngine(t, map[string]string{
		"go.mod": "module example.org/m\n\ngo 1.23\n",
		"lib.go": head + "func Load() int { return 1 }\n",
		"use.go": "package m\n\nvar A = Load()\n",
		"off.go": "//go:build integration\n\npackage m\n\nfunc Off() {}\n",
	}, "go", "gopls")
	commitFixture(t, root)
	writeWorkspaceFile(t, root, "lib.go", head+"func Load() int { return \"x\" }\n")
	uses, out := reviewedUses(t, e, nil)
	meta := out["meta"].(core.Meta)
	if !slices.Equal(uses, []string{"use.go"}) || !meta.Complete {
		t.Errorf("review: %v %+v", uses, meta)
	}
	if !slices.ContainsFunc(out["findings"].([]reviewFinding), func(f reviewFinding) bool { return f.Kind == "new_error" && f.Path == "lib.go" }) {
		t.Errorf("no error reported: %+v", out["findings"])
	}
}
