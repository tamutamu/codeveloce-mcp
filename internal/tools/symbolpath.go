package tools

import (
	"strconv"
	"strings"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
	"github.com/tamutamu/simple-lsp-mcp/internal/lsp/protocol"
	"github.com/tamutamu/simple-lsp-mcp/internal/normalize"
)

// symbolNode is one document symbol carrying its resolved symbol path and
// one-based ranges. It has no dependency on an LSP session or the symbol
// registry, so it can be built and tested without either.
type symbolNode struct {
	Name           string
	Detail         string
	Kind           string
	Segments       []string // raw (unescaped), outermost ancestor first
	SymbolPath     string   // escaped and joined, disambiguated among siblings
	ContainerName  string   // the immediate parent's raw name, or "" at the root
	Range          core.Range
	SelectionRange core.Range
	Children       []symbolNode
}

const symbolPathSeparator = "/"

// escapeSegment percent-encodes the two characters that would otherwise be
// ambiguous inside a symbol path: "%" and the separator itself.
func escapeSegment(name string) string {
	return strings.NewReplacer("%", "%25", "/", "%2F").Replace(name)
}

// unescapeSegment reverses escapeSegment.
func unescapeSegment(segment string) string {
	return strings.NewReplacer("%2F", "/", "%25", "%").Replace(segment)
}

// joinSymbolPath renders a full symbol path from its raw (unescaped) segments.
func joinSymbolPath(segments []string) string {
	escaped := make([]string, len(segments))
	for i, s := range segments {
		escaped[i] = escapeSegment(s)
	}
	return strings.Join(escaped, symbolPathSeparator)
}

// siblingSegments assigns each document symbol in one sibling group a raw
// path segment: the symbol's own name, disambiguated when a name repeats
// ("createUser", "createUser#2", "createUser#3", ...), or "#<index>" when
// the symbol has no name at all.
func siblingSegments(vs []protocol.DocumentSymbol) []string {
	segments := make([]string, len(vs))
	counts := map[string]int{}
	for i, v := range vs {
		if v.Name == "" {
			segments[i] = "#" + strconv.Itoa(i)
			continue
		}
		counts[v.Name]++
		if counts[v.Name] == 1 {
			segments[i] = v.Name
		} else {
			segments[i] = v.Name + "#" + strconv.Itoa(counts[v.Name])
		}
	}
	return segments
}

// walkDocument converts an LSP document symbol tree into nodes carrying
// resolved symbol paths. text is the file content already held by the
// document store, so no file is read here. parents holds the raw
// (unescaped, already disambiguated) path segments of every enclosing
// symbol; containerName is the immediate parent's raw name, or "" at the
// document root.
func walkDocument(text []byte, encoding string, vs []protocol.DocumentSymbol, parents []string, containerName string) []symbolNode {
	segs := siblingSegments(vs)
	out := make([]symbolNode, 0, len(vs))
	for i, v := range vs {
		rr, err := rangeFromText(text, v.Range, encoding)
		if err != nil {
			continue
		}
		sr, err := rangeFromText(text, v.SelectionRange, encoding)
		if err != nil {
			continue
		}
		segments := make([]string, len(parents)+1)
		copy(segments, parents)
		segments[len(parents)] = segs[i]
		node := symbolNode{
			Name:           v.Name,
			Detail:         v.Detail,
			Kind:           normalize.Kind(v.Kind),
			Segments:       segments,
			SymbolPath:     joinSymbolPath(segments),
			ContainerName:  containerName,
			Range:          rr,
			SelectionRange: sr,
		}
		if len(v.Children) > 0 {
			node.Children = walkDocument(text, encoding, v.Children, segments, v.Name)
		}
		out = append(out, node)
	}
	return out
}

// parseSymbolPath splits a user-supplied symbol path into its raw
// (unescaped) segments. A leading "/" anchors the match to the exact
// nesting depth given, disabling the trailing-segment fallback in
// matchNodes. An empty segment (as in "A//B", or the path itself) is
// rejected.
func parseSymbolPath(raw string) (segments []string, anchored bool, err error) {
	s := raw
	if strings.HasPrefix(s, symbolPathSeparator) {
		anchored = true
		s = s[len(symbolPathSeparator):]
	}
	for _, part := range strings.Split(s, symbolPathSeparator) {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false, core.NewError(core.InvalidArgument, "symbol_path segments must not be empty")
		}
		segments = append(segments, unescapeSegment(part))
	}
	return segments, anchored, nil
}

// matchNodes returns every node (searched at any depth) whose raw segments
// equal the requested segments exactly. When no exact match exists and the
// request is not anchored, it falls back to nodes whose trailing segments
// equal the requested ones, so a shorter path such as "createUser" can
// match a node nested arbitrarily deep.
func matchNodes(nodes []symbolNode, segments []string, anchored bool) []symbolNode {
	var exact, suffix []symbolNode
	var walk func(ns []symbolNode)
	walk = func(ns []symbolNode) {
		for _, n := range ns {
			switch {
			case segmentsEqual(n.Segments, segments) || receiverMethodMatch(n.Segments, segments) || dottedContainerMatch(n, segments):
				exact = append(exact, n)
			case !anchored && (suffixMatch(n.Segments, segments) || qualifiedLeafMatch(n.Segments, segments)):
				suffix = append(suffix, n)
			}
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(nodes)
	if len(exact) > 0 {
		return exact
	}
	return suffix
}

func segmentsEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// suffixMatch reports whether requested is a trailing subsequence of full.
// qualifiedLeafMatch accepts the human-facing method name when an LSP reports
// a flat receiver-qualified symbol such as "(*Engine).FindSymbol". Exact or
// anchored paths still use the server-provided name, and multiple receiver
// matches remain ambiguous rather than being guessed.
func qualifiedLeafMatch(full, requested []string) bool {
	if len(full) != 1 || len(requested) != 1 {
		return false
	}
	name := full[0]
	dot := strings.LastIndex(name, ".")
	return dot >= 0 && dot+1 < len(name) && name[dot+1:] == requested[0]
}

// dottedContainerMatch accepts the qualified name gopls shows for a nested
// field, such as "contentPlainPlainWords.wordCount", when the document
// symbol is the child "wordCount" of "contentPlainPlainWords".
func dottedContainerMatch(n symbolNode, requested []string) bool {
	if len(requested) != 1 || strings.Contains(requested[0], "(") {
		return false
	}
	dot := strings.LastIndex(requested[0], ".")
	if dot <= 0 || dot+1 >= len(requested[0]) {
		return false
	}
	container, leaf := requested[0][:dot], requested[0][dot+1:]
	if n.Name == leaf && (n.ContainerName == container || (len(n.Segments) >= 2 && n.Segments[len(n.Segments)-2] == container)) {
		return true
	}
	return false
}

// receiverMethodMatch accepts "T.M", "(T).M", "(*T).M", or "T/M" for a Go
// method that gopls reports as the single flat name "(*T).M" or "(T).M".
func receiverMethodMatch(full, requested []string) bool {
	if len(full) != 1 || !strings.HasPrefix(full[0], "(") {
		return false
	}
	var want string
	switch len(requested) {
	case 1:
		want = requested[0]
	case 2:
		want = requested[0] + "." + requested[1]
	default:
		return false
	}
	got := methodKey(full[0])
	return got != "" && got == methodKey(want)
}

// methodKey reduces a receiver-qualified method name to "T.M". Type
// parameters are dropped, since gopls reports "(*Partition[K, V]).Get" while
// callers and search_symbols name it "Partition.Get".
func methodKey(name string) string {
	if strings.HasPrefix(name, "(") {
		end := strings.Index(name, ").")
		if end < 0 {
			return ""
		}
		name = strings.TrimPrefix(name[1:end], "*") + name[end+1:]
	}
	if open := strings.Index(name, "["); open > 0 {
		if end := strings.Index(name[open:], "]."); end > 0 {
			name = name[:open] + name[open+end+1:]
		}
	}
	dot := strings.Index(name, ".")
	if dot <= 0 || dot+1 >= len(name) {
		return ""
	}
	return name
}

func suffixMatch(full, requested []string) bool {
	if len(requested) > len(full) || len(requested) == len(full) {
		return false
	}
	offset := len(full) - len(requested)
	for i, seg := range requested {
		if full[offset+i] != seg {
			return false
		}
	}
	return true
}
