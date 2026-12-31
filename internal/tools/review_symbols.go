package tools

import (
	"bufio"
	"bytes"
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/tamutamu/codeveloce-mcp/internal/lsp/protocol"
)

// lineRange is a 1-based, inclusive range of lines on one side of a diff.
type lineRange struct{ start, end int }

func (r lineRange) overlaps(start, end int) bool { return r.start <= end && start <= r.end }

// diffRanges returns the changed line ranges against HEAD by path relative to
// root, which may be a folder inside the repository. The options undo what a
// user's Git configuration changes in the paths of a diff.
func diffRanges(ctx context.Context, root string, rels ...string) (old, cur map[string][]lineRange, err error) {
	args := []string{"-c", "core.quotePath=false", "--literal-pathspecs", "diff", "-U0", "--no-color", "--no-ext-diff", "--no-textconv",
		"--src-prefix=a/", "--dst-prefix=b/", "--relative", "--no-renames", "HEAD", "--"}
	out, err := gitOutput(ctx, root, append(args, rels...)...)
	if err != nil {
		return nil, nil, err
	}
	old, cur = parseDiffHunks(out)
	return old, cur, nil
}

// parseDiffHunks reads `git diff -U0` and returns, per path, the lines the
// change removed from HEAD (old) and the lines it wrote now (cur). A hunk that
// only deletes marks the current line before the gap: the declaration that
// lost lines is usually the one around it.
func parseDiffHunks(diff []byte) (old, cur map[string][]lineRange) {
	old, cur = map[string][]lineRange{}, map[string][]lineRange{}
	var oldPath, curPath string
	left := 0 // content lines of the current hunk still to read
	sc := bufio.NewScanner(bytes.NewReader(diff))
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	for sc.Scan() {
		line := sc.Text()
		if left > 0 && strings.HasPrefix(line, "\\") {
			continue // "\ No newline at end of file"
		}
		if left > 0 && (strings.HasPrefix(line, "-") || strings.HasPrefix(line, "+") || strings.HasPrefix(line, " ")) {
			left-- // removed "-- x" or added "++ x" text, not a header
			continue
		}
		left = 0
		switch {
		case strings.HasPrefix(line, "diff --git "):
			oldPath, curPath = "", ""
		case strings.HasPrefix(line, "--- "):
			oldPath = diffPath(line[4:], "a/")
		case strings.HasPrefix(line, "+++ "):
			curPath = diffPath(line[4:], "b/")
		case strings.HasPrefix(line, "@@ "):
			fields := strings.Fields(line)
			if len(fields) < 3 {
				continue
			}
			os, oc := hunkSide(fields[1])
			ns, nc := hunkSide(fields[2])
			left = oc + nc
			if oldPath != "" && oc > 0 {
				old[oldPath] = append(old[oldPath], lineRange{os, os + oc - 1})
			}
			if curPath != "" {
				switch {
				case nc > 0:
					cur[curPath] = append(cur[curPath], lineRange{ns, ns + nc - 1})
				case ns > 0:
					cur[curPath] = append(cur[curPath], lineRange{ns, ns})
				}
			}
		}
	}
	return old, cur
}

func diffPath(s, prefix string) string {
	s = strings.TrimSuffix(s, "\t")
	if s == "/dev/null" || !strings.HasPrefix(s, prefix) {
		return ""
	}
	return s[len(prefix):]
}

// hunkSide parses "-12,3" or "+7" into start and count (count defaults to 1).
func hunkSide(s string) (start, count int) {
	s = s[1:]
	count = 1
	if i := strings.IndexByte(s, ','); i >= 0 {
		count, _ = strconv.Atoi(s[i+1:])
		s = s[:i]
	}
	start, _ = strconv.Atoi(s)
	return start, count
}

// reviewSymbol is one declaration a review can ask the server about.
type reviewSymbol struct {
	key, name, path string
	enc             string // the server's position encoding
	kind            int
	sel             protocol.Position // where the name starts, for LSP requests
	line, endLine   int               // 1-based extent of the whole declaration
}

const (
	symbolModule    = 2
	symbolNamespace = 3
	symbolPackage   = 4
	symbolClass     = 5
	symbolEnum      = 10
	symbolInterface = 11
	symbolStruct    = 23
)

// flattenReviewSymbols keeps top-level declarations and the members of
// classes, interfaces, structs, enums and modules. Locals inside functions
// are not declarations anyone outside the function can miss.
func flattenReviewSymbols(path string, tree []protocol.DocumentSymbol) []reviewSymbol {
	var out []reviewSymbol
	var walk func(container string, syms []protocol.DocumentSymbol)
	walk = func(container string, syms []protocol.DocumentSymbol) {
		for _, s := range syms {
			key := s.Name
			if container != "" {
				key = container + "." + s.Name
			}
			out = append(out, reviewSymbol{key: key, name: s.Name, path: path, kind: s.Kind, sel: s.SelectionRange.Start,
				line: s.Range.Start.Line + 1, endLine: s.Range.End.Line + 1})
			switch s.Kind {
			case symbolModule, symbolNamespace, symbolPackage, symbolClass, symbolEnum, symbolInterface, symbolStruct:
				walk(key, s.Children)
			}
		}
	}
	walk("", tree)
	return out
}

// touchedSymbols returns, for each changed range, the innermost declarations
// it overlaps: a changed method, not the class around it.
func touchedSymbols(syms []reviewSymbol, ranges []lineRange) []reviewSymbol {
	picked := map[string]bool{}
	var out []reviewSymbol
	for _, r := range ranges {
		var hits []reviewSymbol
		for _, s := range syms {
			if r.overlaps(s.line, s.endLine) {
				hits = append(hits, s)
			}
		}
		for _, s := range hits {
			inner := slices.ContainsFunc(hits, func(o reviewSymbol) bool {
				return o.key != s.key && o.line >= s.line && o.endLine <= s.endLine && (o.line > s.line || o.endLine < s.endLine || len(o.key) > len(s.key))
			})
			if !inner && !picked[s.key] {
				picked[s.key] = true
				out = append(out, s)
			}
		}
	}
	slices.SortFunc(out, func(a, b reviewSymbol) int { return a.line - b.line })
	return out
}

func isInterfaceKind(kind int) bool { return kind == symbolInterface }
