package tools

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/language"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
	"github.com/tamutamu/codeveloce-mcp/internal/lsp/session"
	"github.com/tamutamu/codeveloce-mcp/internal/normalize"
)

type outgoingGraphCall struct {
	To         protocol.CallHierarchyItem `json:"to"`
	FromRanges []protocol.Range           `json:"fromRanges"`
}

// CallGraph expands the language server's incoming and outgoing hierarchy
// from the selected declaration. The LSP items (including opaque Data) are
// passed back to the originating session without reconstructing names.
func (e *Engine) CallGraph(ctx context.Context, in map[string]any, depth int) (core.CodeGraph, error) {
	ctx, stop := context.WithTimeout(ctx, 60*time.Second)
	defer stop()
	p, s, d, pos, err := e.target(ctx, in)
	if err != nil {
		return core.CodeGraph{}, err
	}
	if !s.Capabilities().CallHierarchy {
		return core.CodeGraph{}, e.unsupported(p, "textDocument/prepareCallHierarchy")
	}
	if p.SessionKey != "typescript-javascript" {
		if err := e.warmProjectSymbolCandidates(ctx, p, s, e.warmNameForPosition(ctx, p, s, d, pos, in)); err != nil {
			return core.CodeGraph{}, err
		}
	}
	var roots []protocol.CallHierarchyItem
	c, cancel := e.callContext(ctx)
	err = s.Request(c, "textDocument/prepareCallHierarchy", map[string]any{"textDocument": protocol.TextDocumentIdentifier{URI: d.URI}, "position": pos}, &roots)
	cancel()
	if err != nil {
		return core.CodeGraph{}, err
	}
	if len(roots) != 1 {
		return core.CodeGraph{}, core.NewError(core.SymbolNotFound, "call hierarchy requires one resolved function or method")
	}
	b := newGraph("Call graph", fmt.Sprintf("LSP call hierarchy, up to %d levels of callers and callees. Callers also include their direct calls. Arrows point from caller to callee. External declarations are boundary nodes.", depth))
	root := roots[0]
	rootNode := e.callGraphNode(s, root, 0)
	b.graph.Root = rootNode.ID
	b.addNode(rootNode)
	type work struct {
		item       protocol.CallHierarchyItem
		level      int
		directOnly bool
	}
	var callers, testCallers []work
	for _, incoming := range []bool{true, false} {
		queue := []work{{item: root}}
		if !incoming {
			// Capture sibling calls without recursively walking unrelated branches.
			// Give production callers priority over test fixtures within the graph budget.
			queue = append(queue, callers...)
		}
		seen := map[string]bool{rootNode.ID: true}
		for len(queue) > 0 || (!incoming && len(testCallers) > 0) {
			if len(queue) == 0 {
				queue, testCallers = testCallers, nil
			}
			if len(b.graph.Nodes) >= graphNodeLimit || len(b.graph.Edges) >= graphEdgeLimit {
				b.truncate()
				return b.graph, nil
			}
			if err := ctx.Err(); err != nil {
				b.warn(err.Error())
				return b.graph, nil
			}
			cur := queue[0]
			queue = queue[1:]
			if !cur.directOnly && (cur.level == depth || cur.level == -depth) {
				continue
			}
			parent := e.callGraphNode(s, cur.item, cur.level)
			method := "callHierarchy/outgoingCalls"
			if incoming {
				method = "callHierarchy/incomingCalls"
				if cur.level != 0 && p.SessionKey != "typescript-javascript" {
					if err := e.warmProjectSymbolCandidates(ctx, p, s, identifierOfSegment(cur.item.Name)); err != nil {
						b.warn(fmt.Sprintf("%s: caller discovery warm-up: %v", parent.Label, err))
					}
				}
			}
			var raw json.RawMessage
			c, cancel := e.callContext(ctx)
			err := s.Request(c, method, map[string]any{"item": cur.item}, &raw)
			cancel()
			if err != nil {
				b.warn(fmt.Sprintf("%s: %s: %v", parent.Label, method, err))
				continue
			}
			add := func(item protocol.CallHierarchyItem, ranges []protocol.Range) {
				level := cur.level + 1
				if incoming {
					level = cur.level - 1
				}
				node := e.callGraphNode(s, item, level)
				if !b.addNode(node) {
					return
				}
				from, to := parent, node
				if incoming {
					from, to = node, parent
				}
				var sites []string
				for _, r := range ranges {
					if from.Path == "" {
						break
					}
					if rr, err := e.rangeIn(nil, from.Path, r, s.Capabilities().PositionEncoding); err == nil {
						sites = append(sites, fmt.Sprintf("%s:%d:%d", from.Path, rr.Start.Line, rr.Start.Column))
					} else {
						b.warn("Some call-site locations could not be resolved.")
					}
				}
				b.addEdge(from.ID, to.ID, "calls", sites...)
				if !cur.directOnly && !seen[node.ID] && node.Path != "" {
					seen[node.ID] = true
					queue = append(queue, work{item: item, level: level})
					if incoming {
						branch := work{item: item, level: level, directOnly: true}
						if strings.HasSuffix(node.Path, "_test.go") {
							testCallers = append(testCallers, branch)
						} else {
							callers = append(callers, branch)
						}
					}
				}
			}
			if incoming {
				var calls []protocol.CallHierarchyIncomingCall
				if err := json.Unmarshal(raw, &calls); err != nil {
					b.warn(err.Error())
					continue
				}
				if p.SessionKey == "typescript-javascript" {
					more, missed := e.graphOtherCallers(ctx, p, s, cur.item)
					if missed != "" {
						b.warn(fmt.Sprintf("%s: %s", parent.Label, missed))
					}
					calls = mergeIncomingCalls(append(calls, more...))
				}
				for _, call := range calls {
					add(call.From, call.FromRanges)
				}
			} else {
				var calls []outgoingGraphCall
				if err := json.Unmarshal(raw, &calls); err != nil {
					b.warn(err.Error())
					continue
				}
				for _, call := range calls {
					add(call.To, call.FromRanges)
				}
			}
		}
	}
	return b.graph, nil
}
func (e *Engine) callGraphNode(s *session.Session, item protocol.CallHierarchyItem, level int) core.GraphNode {
	identity := fmt.Sprintf("%s:%d:%d", item.URI, item.SelectionRange.Start.Line, item.SelectionRange.Start.Character)
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
	node := core.GraphNode{ID: id, Label: item.Name, Kind: normalize.Kind(item.Kind), Detail: item.Detail, Level: level}
	if path, err := normalize.URIPath(e.WS, item.URI); err == nil {
		node.Path = path
		if r, err := e.rangeIn(nil, path, item.SelectionRange, s.Capabilities().PositionEncoding); err == nil {
			node.Line = r.Start.Line
			node.Preview = e.graphSource(path, node.Line)
		}
	}
	return node
}

// graphOtherCallers is otherCallers for one item of the graph.
func (e *Engine) graphOtherCallers(ctx context.Context, p language.Profile, s *session.Session, item protocol.CallHierarchyItem) ([]protocol.CallHierarchyIncomingCall, string) {
	path, err := normalize.URIPath(e.WS, item.URI)
	if err != nil {
		return nil, "" // a declaration outside the workspace has no callers to search for
	}
	full, err := e.WS.Resolve(path)
	if err != nil {
		return nil, ""
	}
	fileProfile, err := language.FromPath(path)
	if err != nil {
		return nil, ""
	}
	d, err := e.Docs.Sync(ctx, s, full, fileProfile.LanguageID)
	if err != nil {
		return nil, err.Error()
	}
	outside, err := e.warmOutsideProject(ctx, p, s, d, identifierOfSegment(item.Name))
	if err != nil {
		return nil, fmt.Sprintf("caller discovery warm-up: %v", err)
	}
	return e.otherCallers(ctx, s, d, item.SelectionRange.Start, outside)
}
