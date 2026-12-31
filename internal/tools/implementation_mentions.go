package tools

import (
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

// tsserver answers textDocument/implementation with two kinds of location.
// A class that implements the interface is reported on that class's name.
// A class without a name is reported on its first word: `const X = class
// extends Base`, `export default class implements Runner`.
// An object literal typed as the interface is reported on its opening brace.
// A type position such as `runners: Runner[] = []` is reported on the value,
// or on the interface name itself. Those are uses, and an agent that has to
// throw them out rereads the files.
var classOrEnumName = regexp.MustCompile(`\b(?:class|enum)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)

var unnamedClass = regexp.MustCompile(`^(?:@|(?:export\s+default\s+)?(?:abstract\s+)?class\b)`)

func (e *Engine) keepTypeScriptClassImplementations(locs []core.Location) []core.Location {
	linesOf := map[string][]string{}
	kept := make([]core.Location, 0, len(locs))
	for _, loc := range locs {
		lines, ok := linesOf[loc.Path]
		if !ok {
			full, err := e.WS.Resolve(loc.Path)
			var data []byte
			if err == nil {
				data, err = os.ReadFile(full)
			}
			if err != nil {
				kept = append(kept, loc)
				continue
			}
			lines = strings.Split(string(data), "\n")
			linesOf[loc.Path] = lines
		}
		idx := loc.Range.Start.Line - 1
		if idx < 0 || idx >= len(lines) {
			continue
		}
		line := strings.TrimSuffix(lines[idx], "\r")
		if !cursorOnClassOrEnum(line, loc.Range.Start.Column) && !cursorOnObjectLiteral(line, loc.Range.Start.Column) && !cursorOnUnnamedClass(line, loc.Range.Start.Column) {
			continue
		}
		kept = append(kept, loc)
	}
	return kept
}

// cursorOnObjectLiteral reports whether a one-based column opens an object
// literal with members; `{} as Runner` implements nothing.
func cursorOnObjectLiteral(line string, column int) bool {
	runes := []rune(line)
	if column < 1 || column > len(runes) || runes[column-1] != '{' {
		return false
	}
	return !strings.HasPrefix(string(runes[column-1:]), "{}")
}

// cursorOnUnnamedClass reports whether a one-based column starts a class.
func cursorOnUnnamedClass(line string, column int) bool {
	runes := []rune(line)
	return column >= 1 && column <= len(runes) && unnamedClass.MatchString(string(runes[column-1:]))
}

// cursorOnClassOrEnum reports whether a one-based column sits on a class or
// enum name declared on that line.
func cursorOnClassOrEnum(line string, column int) bool {
	ident := identifierAtColumn(line, column)
	if ident == "" {
		return false
	}
	for _, match := range classOrEnumName.FindAllStringSubmatchIndex(line, -1) {
		name := line[match[2]:match[3]]
		if name != ident {
			continue
		}
		start := utf8.RuneCountInString(line[:match[2]]) + 1
		if column >= start && column < start+utf8.RuneCountInString(name) {
			return true
		}
	}
	return false
}

func identifierAtColumn(line string, column int) string {
	if column < 1 {
		return ""
	}
	runes := []rune(line)
	i := column - 1
	if i >= len(runes) || !identifierRune(runes[i]) {
		return ""
	}
	start := i
	for start > 0 && identifierRune(runes[start-1]) {
		start--
	}
	end := i + 1
	for end < len(runes) && identifierRune(runes[end]) {
		end++
	}
	return string(runes[start:end])
}

func identifierRune(r rune) bool {
	return r == '_' || r == '$' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
