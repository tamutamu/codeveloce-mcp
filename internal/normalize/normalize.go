package normalize

import (
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
	"net/url"
	"path/filepath"
)

func URIPath(ws *workspace.Workspace, uri string) (string, error) {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" {
		return "", core.NewError(core.InvalidPath, "language server returned an invalid URI")
	}
	return ws.Relative(filepath.FromSlash(u.Path))
}
func Kind(k int) string {
	if n, ok := kinds[k]; ok {
		return n
	}
	return "unknown"
}

var kinds = map[int]string{1: "file", 2: "module", 3: "namespace", 4: "package", 5: "class", 6: "method", 7: "property", 8: "field", 9: "constructor", 10: "enum", 11: "interface", 12: "function", 13: "variable", 14: "constant", 15: "string", 16: "number", 17: "boolean", 18: "array", 19: "object", 20: "key", 21: "null", 22: "enum_member", 23: "struct", 24: "event", 25: "operator", 26: "type_parameter"}
