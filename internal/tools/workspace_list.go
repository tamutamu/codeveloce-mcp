package tools

import ()

const (
	workspaceListPageSize  = 100
	workspaceListFileBatch = 32
)

// A cursor identifies the next symbol in an ordered file list. No persistent
// workspace index or source-code snapshot is maintained between requests.
type workspaceListCursor struct {
	Scope string `json:"scope"`
	File  int    `json:"file"`
	Index int    `json:"index"`
	Hash  string `json:"hash,omitempty"`
}

var workspaceListExcludedDirs = map[string]bool{
	".git": true, "node_modules": true, ".venv": true, "venv": true,
	"__pycache__": true, ".next": true, ".cache": true, ".scratch": true, ".local": true,
	"dist": true, "build": true, "target": true, "coverage": true,
}
