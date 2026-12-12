package mcpserver

import (
	"maps"
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestFreshnessDeltaAndRepeat(t *testing.T) {
	var h history
	f := &fact{key: "uses", answer: map[string][32]byte{"gone.go:1:2": {}, "same.go:2:3": {}, "edit.go:3:4": {1}}}
	h.remember(f)
	next := map[string][32]byte{"new.go:1:2": {}, "same.go:2:3": {}, "edit.go:3:4": {2}}
	got := h.update(f, next)
	if got != "Context changed: uses +new.go:1:2 -gone.go:1:2 ~edit.go:3:4" {
		t.Fatal(got)
	}
	if repeat := h.update(h.recent[0], next); repeat != "" {
		t.Fatalf("repeated a delivered change: %s", repeat)
	}
}

func TestFreshnessBoundedDelta(t *testing.T) {
	var h history
	f := &fact{key: "uses", answer: map[string][32]byte{}}
	h.remember(f)
	next := map[string][32]byte{"a": {}, "b": {}, "c": {}, "d": {}, "e": {}, "f": {}}
	if got := h.update(f, next); !strings.HasSuffix(got, "+a +b +c +d +e (1 more)") {
		t.Fatal(got)
	}
}

func TestFreshnessPreviewEvidence(t *testing.T) {
	locs := []core.Location{{Path: "use.go", Preview: "return old(n)", Range: core.Range{Start: core.Position{Line: 2, Column: 8}}}}
	out := map[string]any{"locations": locs, "meta": core.Meta{Complete: true}}
	first := answerDigest("find_references", out)
	locs[0].Preview = "return old(n+1)"
	if maps.Equal(first, answerDigest("find_references", out)) {
		t.Fatal("source changed at the same position")
	}
	out["meta"] = core.Meta{Complete: true, SourceTruncated: true}
	if answerDigest("find_references", out) != nil {
		t.Fatal("truncated preview was treated as evidence")
	}
}
