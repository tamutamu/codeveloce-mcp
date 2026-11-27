package tools

import (
	"regexp"
)

const (
	maxEditContextBytes    = 4 * 1024
	maxEditContextLookback = 24
)

// editContext contains only current-source evidence outside the LSP symbol
// range. Its import selection is lexical, not a full dependency graph.
type editContext struct {
	Prefix    string
	Imports   string
	Bindings  string
	Truncated bool
}

var moduleAssignment = regexp.MustCompile("^(?:export\\s+)?(?:(?:const|let|var)\\s+)?([A-Za-z_][A-Za-z0-9_]*)\\s*(?::[^=]+)?=\\s*")
