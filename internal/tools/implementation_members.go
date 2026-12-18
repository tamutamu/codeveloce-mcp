package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

const (
	implementationMemberLimit = 25
	implementationFileLimit   = 40
)

// attachImplementationMembers lists each implementing class's members (line
// and declaration). Adding an interface method needs how every class stores
// its state; with locations only, the agent read all the implementing files
// in extra turns (Hono iface task, docs/benchmarks/claude-2026-12-18.md).
// A file the server cannot outline keeps its plain location.
func (e *Engine) attachImplementationMembers(ctx context.Context, locs []core.Location) {
	trees := map[string][]protocol.DocumentSymbol{}
	texts := map[string][][]byte{}
	for i := range locs {
		loc := &locs[i]
		tree, ok := trees[loc.Path]
		if !ok {
			if len(trees) >= implementationFileLimit {
				return
			}
			p, s, d, err := e.document(ctx, loc.Path, "")
			if err == nil {
				if raw, err := e.requestDocumentSymbolTree(ctx, p, s, d); err == nil {
					_ = json.Unmarshal(raw, &tree)
				}
				texts[loc.Path] = bytes.Split(d.Text, []byte("\n"))
			}
			trees[loc.Path] = tree
		}
		class := enclosingSymbol(tree, loc.Range.Start.Line-1)
		if class == nil || len(class.Children) == 0 {
			continue
		}
		members := append([]protocol.DocumentSymbol(nil), class.Children...)
		sort.SliceStable(members, func(a, b int) bool {
			return members[a].SelectionRange.Start.Line < members[b].SelectionRange.Start.Line
		})
		for _, m := range members {
			if len(loc.Members) >= implementationMemberLimit {
				loc.Members = append(loc.Members, "…")
				break
			}
			line := m.SelectionRange.Start.Line
			if decl := declarationText(texts[loc.Path], line); decl != "" {
				loc.Members = append(loc.Members, fmt.Sprintf("%d: %s", line+1, decl))
			}
		}
	}
}

// enclosingSymbol returns the outermost symbol whose name is on line.
func enclosingSymbol(nodes []protocol.DocumentSymbol, line int) *protocol.DocumentSymbol {
	for i := range nodes {
		n := &nodes[i]
		if n.SelectionRange.Start.Line == line {
			return n
		}
		if n.Range.Start.Line <= line && line <= n.Range.End.Line {
			if inner := enclosingSymbol(n.Children, line); inner != nil {
				return inner
			}
		}
	}
	return nil
}
