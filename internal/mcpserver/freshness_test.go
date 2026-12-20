package mcpserver

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
)

func TestFactsIgnoreOrderingAndEphemeralIDs(t *testing.T) {
	loc := func(path, id string) core.Location {
		return core.Location{Path: path, SymbolID: id, Preview: "func Price()", Range: core.Range{Start: core.Position{Line: 1, Column: 6}}}
	}
	out := map[string]any{"locations": []core.Location{loc("a.go", "1"), loc("b.go", "2")}, "meta": core.Meta{Complete: true}}
	before := answerDigest("find_implementations", out)
	out["locations"] = []core.Location{loc("b.go", "4"), loc("a.go", "3")}
	if len(before) != 2 || !maps.Equal(before, answerDigest("find_implementations", out)) {
		t.Fatal("order or IDs changed the answer")
	}
	out["meta"] = core.Meta{Truncated: true}
	if answerDigest("find_implementations", out) != nil {
		t.Fatal("partial results must not become facts")
	}
}

func TestFreshnessWindow(t *testing.T) {
	var h history
	for i := 0; i < 7; i++ {
		h.remember(&fact{key: fmt.Sprint(i), answer: map[string][32]byte{}})
	}
	latest := h.recent[0]
	h.remember(&fact{key: "6", answer: map[string][32]byte{}})
	if len(h.recent) != 4 || h.recent[3].key != "3" {
		t.Fatal("expected four distinct queries")
	}
	if s := h.update(latest, nil); s != "" {
		t.Fatal("obsolete refresh overwrote a new query")
	}
}

func TestFreshnessRecoveryAndConcurrency(t *testing.T) {
	var h history
	f := &fact{key: "find_references", answer: map[string][32]byte{}}
	h.remember(f)
	if note := h.update(f, nil); !strings.Contains(note, "unverified") {
		t.Fatal(note)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if notes := h.refresh(ctx, nil); len(notes) != 1 || !strings.Contains(notes[0], "unverified") {
		t.Fatal(notes)
	}
	var wg sync.WaitGroup
	var count atomic.Int32
	for range 8 {
		wg.Go(func() {
			if h.update(f, map[string][32]byte{"b.go:2:7": {}}) != "" {
				count.Add(1)
			}
		})
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatalf("reported the same change %d times", count.Load())
	}
}

func TestRefreshReplaysOriginalQuestion(t *testing.T) {
	var h history
	f := &fact{key: "find_references", args: map[string]any{"path": "api.go"}, answer: map[string][32]byte{}}
	f.def = definition{name: "find_references", call: func(_ context.Context, _ *tools.Engine, in map[string]any) (map[string]any, error) {
		// The replay adds only the internal flag that skips the text
		// around the answer.
		if len(in) != 2 || in["path"] != "api.go" || in[tools.AnswerOnly] != true {
			t.Fatal(in)
		}
		in["line"] = 23
		return map[string]any{"locations": []core.Location{}, "meta": core.Meta{Complete: true}}, nil
	}}
	h.remember(f)
	for range 2 {
		if notes := h.refresh(context.Background(), nil); len(notes) > 0 {
			t.Fatal(notes)
		}
	}
}
