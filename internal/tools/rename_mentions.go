package tools

import (
	"bytes"
	"strings"
)

// renameMention is a comment or string-literal spelling of the old name that
// was rewritten together with the language server's rename.
type renameMention struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
	hits int
}

// renameMentions rewrites whole-identifier spellings of oldName that sit in
// comments or string literals of a file the language server already edited.
// LSP renames skip doc comments (`* mergePath('/api')`) and test titles
// (`describe('mergePath')`); agents then grepped and sed-edited every renamed
// file and reran the tests (Claude Code on Hono, 2026-12-04). Files the server
// did not edit are left alone: a same-named declaration elsewhere has its own
// comments. Code positions are never touched, so another symbol that shares
// the name on an edited file stays.
//
// Only identifier-shaped names are rewritten (mergePath, SecurityBase,
// create_model_field). A plain lowercase word such as path or name is English
// in comments and data in strings: renaming FastAPI's Dependant.path rewrote
// 228 lines of routing.py, the key endpoint_ctx["path"] among them, and broke
// its tests.
func renameMentions(sessionKey, path string, content []byte, oldName, newName string) ([]byte, []renameMention) {
	if !identifierShaped(oldName) || oldName == newName || !bytes.Contains(content, []byte(oldName)) {
		return content, nil
	}
	mask := commentStringMask(sessionKey, content)
	if mask == nil {
		return content, nil
	}
	needle := []byte(oldName)
	var out bytes.Buffer
	var mentions []renameMention
	lastLine := -1
	prev := 0
	for offset := 0; ; {
		i := bytes.Index(content[offset:], needle)
		if i < 0 {
			break
		}
		start := offset + i
		end := start + len(needle)
		offset = end
		if (start > 0 && identifierByte(content[start-1])) || (end < len(content) && identifierByte(content[end])) {
			continue
		}
		if !mask[start] {
			continue
		}
		out.Write(content[prev:start])
		out.WriteString(newName)
		prev = end
		line := bytes.Count(content[:start], []byte("\n")) + 1
		if line != lastLine {
			lastLine = line
			mentions = append(mentions, renameMention{Path: path, Line: line})
		}
		mentions[len(mentions)-1].hits++
	}
	if len(mentions) == 0 {
		return content, nil
	}
	out.Write(content[prev:])
	updated := out.Bytes()
	lines := bytes.Split(updated, []byte("\n"))
	for i := range mentions {
		if n := mentions[i].Line - 1; n < len(lines) {
			text := strings.TrimSpace(string(lines[n]))
			if len(text) > renameLeftoverLineText {
				text = text[:renameLeftoverLineText]
			}
			mentions[i].Text = text
		}
	}
	return updated, mentions
}

// commentStringMask marks the bytes inside comments and string literals. It
// is a lexer, not a parser: TypeScript regex literals are read as code, which
// can only make it skip a mention, never rewrite code. Template literal
// interpolations (`${...}`) are code. Unknown languages return nil.
func commentStringMask(sessionKey string, src []byte) []bool {
	switch sessionKey {
	case "typescript-javascript":
		return lexMask(src, true, true, false)
	case "go":
		return lexMask(src, true, false, false)
	case "python":
		return lexMask(src, false, false, true)
	}
	return nil
}

func lexMask(src []byte, cComments, templates, python bool) []bool {
	mask := make([]bool, len(src))
	n := len(src)
	// Stack of open template literals; each entry counts braces opened inside
	// its current ${...} interpolation.
	var templateDepth []int
	i := 0
	mark := func(from, to int) {
		for k := from; k < to && k < n; k++ {
			mask[k] = true
		}
	}
	// scanQuoted marks a quoted literal starting at i and returns its end.
	scanQuoted := func(i int, quote byte, multiline bool) int {
		j := i + 1
		for j < n {
			c := src[j]
			// Go raw strings (`...`) have no escapes.
			if c == '\\' && quote != '`' {
				j += 2
				continue
			}
			if c == quote {
				j++
				break
			}
			if c == '\n' && !multiline {
				break
			}
			j++
		}
		mark(i, j)
		return j
	}
	// scanTemplate marks template text from i (just after ` or }) until the
	// closing backtick or an interpolation, scanning from j, and returns where
	// code resumes.
	scanTemplate := func(i, j int) (int, bool) {
		for j < n {
			c := src[j]
			if c == '\\' {
				j += 2
				continue
			}
			if c == '`' {
				mark(i, j+1)
				return j + 1, true
			}
			if c == '$' && j+1 < n && src[j+1] == '{' {
				mark(i, j)
				return j + 2, false
			}
			j++
		}
		mark(i, n)
		return n, true
	}
	for i < n {
		c := src[i]
		switch {
		case cComments && c == '/' && i+1 < n && src[i+1] == '/':
			j := bytes.IndexByte(src[i:], '\n')
			if j < 0 {
				j = n - i
			}
			mark(i, i+j)
			i += j
		case cComments && c == '/' && i+1 < n && src[i+1] == '*':
			j := bytes.Index(src[i+2:], []byte("*/"))
			end := n
			if j >= 0 {
				end = i + 2 + j + 2
			}
			mark(i, end)
			i = end
		case python && c == '#':
			j := bytes.IndexByte(src[i:], '\n')
			if j < 0 {
				j = n - i
			}
			mark(i, i+j)
			i += j
		case python && (c == '"' || c == '\'') && i+2 < n && src[i+1] == c && src[i+2] == c:
			closing := []byte{c, c, c}
			j := bytes.Index(src[i+3:], closing)
			end := n
			if j >= 0 {
				end = i + 3 + j + 3
			}
			mark(i, end)
			i = end
		case c == '"' || c == '\'':
			i = scanQuoted(i, c, false)
		case c == '`' && templates:
			next, closed := scanTemplate(i, i+1)
			if !closed {
				templateDepth = append(templateDepth, 0)
			}
			i = next
		case c == '`':
			i = scanQuoted(i, c, true)
		case templates && len(templateDepth) > 0 && c == '{':
			templateDepth[len(templateDepth)-1]++
			i++
		case templates && len(templateDepth) > 0 && c == '}':
			top := len(templateDepth) - 1
			if templateDepth[top] > 0 {
				templateDepth[top]--
				i++
				continue
			}
			templateDepth = templateDepth[:top]
			next, closed := scanTemplate(i+1, i+1)
			if !closed {
				templateDepth = append(templateDepth, 0)
			}
			i = next
		default:
			i++
		}
	}
	return mask
}

// identifierShaped reports whether name reads as an identifier rather than a
// lower-case word: it has an upper-case letter, an underscore
// between letters, or a digit.
func identifierShaped(name string) bool {
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= '0' && c <= '9':
			return true
		case c >= 'A' && c <= 'Z':
			return true
		case c == '_' && i > 0 && i < len(name)-1:
			return true
		}
	}
	return false
}
