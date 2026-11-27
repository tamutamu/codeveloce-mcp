package tools

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"unicode/utf8"

	"github.com/tamutamu/simple-lsp-mcp/internal/core"
)

// definitionMaxCallees bounds the extra definition requests for one line.
const definitionMaxCallees = 3

// calleePattern matches an identifier followed by a call: `name(`, `name<T>(`,
// `obj.name(`. Keywords that take parentheses are filtered out afterwards.
var calleePattern = regexp.MustCompile(`([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:<[^()<>]*>)?\s*\(`)

var notCallees = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true, "function": true,
	"return": true, "typeof": true, "await": true, "async": true, "yield": true, "super": true,
	"def": true, "elif": true, "with": true, "not": true, "and": true, "or": true, "in": true,
	"func": true, "go": true, "defer": true, "range": true, "constructor": true,
}

// Definition answers get_definition. When `name` is on the given line but is
// not called there (for example the assigned field in `x.f = helper(a)`), the
// question "which declaration does this call run" is about the calls on that
// line, so their declarations are returned as calls_on_line next to the
// declaration of `name`. In the Hono A/B an agent passed the assigned field,
// got the field back as "the declaration the call runs", and answered wrong.
func (e *Engine) Definition(ctx context.Context, in map[string]any) (map[string]any, error) {
	name, path, line := stringVal(in, "name"), stringVal(in, "path"), intVal(in, "line")
	explicitColumn := intVal(in, "column") > 0
	out, err := e.Relationship(ctx, "get_definition", "textDocument/definition", "definition", in)
	if name == "" || path == "" || line < 1 || explicitColumn {
		return out, err
	}
	var app *core.AppError
	missing := err != nil && errors.As(err, &app) && app.Code == core.SymbolNotFound
	if err != nil && !missing {
		return out, err
	}
	text, readErr := readWorkspaceFile(e.WS, path)
	if readErr != nil {
		return out, err
	}
	lines := bytes.Split(text, []byte("\n"))
	if line > len(lines) {
		return out, err
	}
	src := lines[line-1]
	if !missing {
		if _, err := columnOfName(text, line, name); err != nil || nameIsCalled(src, name) {
			return out, nil
		}
	}
	calls := e.callsOnLine(ctx, in, path, line, src, name)
	if len(calls) == 0 {
		return out, err
	}
	if missing {
		// A guessed name (Hono A/B: "mergePath" where the line calls the
		// alias joinBase) still has an answer: what the line calls.
		out = map[string]any{"locations": []core.Location{}, "name_missing": true, "meta": core.Meta{Complete: true}}
	}
	out["not_called"] = name
	out["calls_on_line"] = calls
	return out, nil
}

func (e *Engine) callsOnLine(ctx context.Context, in map[string]any, path string, line int, src []byte, name string) []map[string]any {
	var calls []map[string]any
	for _, callee := range calleesOnLine(src, name) {
		sub := map[string]any{"path": path, "line": line, "name": callee.name, "column": callee.column, "relation_view": stringVal(in, "relation_view")}
		if language := stringVal(in, "language"); language != "" {
			sub["language"] = language
		}
		result, err := e.Relationship(ctx, "get_definition", "textDocument/definition", "definition", sub)
		if err != nil {
			continue
		}
		calls = append(calls, map[string]any{"name": callee.name, "locations": result["locations"]})
	}
	return calls
}

type callee struct {
	name   string
	column int // one-based, in runes
}

// nameIsCalled reports whether some whole-word occurrence of name on the line
// is the callee of a call.
func nameIsCalled(src []byte, name string) bool {
	for _, m := range calleePattern.FindAllSubmatchIndex(src, -1) {
		if string(src[m[2]:m[3]]) == name && (m[2] == 0 || !identifierByte(src[m[2]-1])) {
			return true
		}
	}
	return false
}

// calleesOnLine lists the distinct callees on the line, left to right, except
// name itself and keywords.
func calleesOnLine(src []byte, name string) []callee {
	var out []callee
	seen := map[string]bool{name: true}
	for _, m := range calleePattern.FindAllSubmatchIndex(src, -1) {
		word := string(src[m[2]:m[3]])
		if seen[word] || notCallees[word] || (m[2] > 0 && identifierByte(src[m[2]-1])) {
			continue
		}
		// `new Foo(` constructs Foo; its declaration is still the answer.
		seen[word] = true
		out = append(out, callee{name: word, column: utf8.RuneCount(src[:m[2]]) + 1})
		if len(out) == definitionMaxCallees {
			break
		}
	}
	return out
}
