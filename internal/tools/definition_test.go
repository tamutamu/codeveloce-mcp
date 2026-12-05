package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/core"
)

func TestCalleesOnLine(t *testing.T) {
	src := []byte(`    subApp._basePath = joinBase(this._basePath, path)`)
	if nameIsCalled(src, "_basePath") {
		t.Fatal("_basePath is assigned, not called")
	}
	if !nameIsCalled(src, "joinBase") {
		t.Fatal("joinBase is called")
	}
	got := fmt.Sprint(calleesOnLine(src, "_basePath"))
	if got != "[{joinBase 24}]" {
		t.Fatalf("callees = %s", got)
	}
	got = fmt.Sprint(calleesOnLine([]byte(`if (ok) return new Map<string, number>(build(x), other.make(y))`), "ok"))
	if got != "[{Map 20} {build 40} {make 56}]" {
		t.Fatalf("callees = %s", got)
	}
}

func TestRealDefinitionOfAssignedNameReturnsCallsOnLine(t *testing.T) {
	e, _ := assistEngine(t, map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"url.ts":        "export const mergePath = (a: string, b: string): string => a + b\n",
		"app.ts":        "import { mergePath as joinBase } from './url'\nexport class App {\n  basePath = '/'\n  sub(path: string) {\n    const child = new App()\n    child.basePath = joinBase(this.basePath, path)\n    return child\n  }\n}\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	out, err := e.Definition(ctx, map[string]any{"path": "app.ts", "line": 6, "name": "basePath", "relation_view": "lines"})
	if err != nil {
		t.Fatal(err)
	}
	if out["not_called"] != "basePath" {
		t.Fatalf("not_called missing: %+v", out)
	}
	calls := out["calls_on_line"].([]map[string]any)
	if len(calls) != 1 || calls[0]["name"] != "joinBase" {
		t.Fatalf("calls_on_line = %+v", calls)
	}
	locations := calls[0]["locations"].([]core.Location)
	if len(locations) != 1 || locations[0].Path != "url.ts" || locations[0].Range.Start.Line != 1 {
		t.Fatalf("joinBase should resolve through the alias to url.ts:1, got %+v", locations)
	}

	guessed, err := e.Definition(ctx, map[string]any{"path": "app.ts", "line": 6, "name": "joinPaths", "relation_view": "lines"})
	if err != nil {
		t.Fatalf("a name missing from the file should fall back to the calls on the line: %v", err)
	}
	if guessed["name_missing"] != true || len(guessed["calls_on_line"].([]map[string]any)) != 1 {
		t.Fatalf("guessed = %+v", guessed)
	}
	if _, err := e.Definition(ctx, map[string]any{"path": "app.ts", "line": 3, "name": "nothingHere", "relation_view": "lines"}); err == nil {
		t.Fatal("a missing name on a line without calls must stay an error")
	}

	outline, err := e.FileOutline(ctx, map[string]any{"path": "app.ts"})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, row := range outline["outline"].([]map[string]any) {
		order = append(order, row["name"].(string))
	}
	if got := strings.Join(order, ","); !strings.HasPrefix(got, "App,basePath,sub") {
		t.Fatalf("outline must follow the file, got %s", got)
	}

	called, err := e.Definition(ctx, map[string]any{"path": "app.ts", "line": 6, "name": "joinBase", "relation_view": "lines"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := called["calls_on_line"]; ok {
		t.Fatalf("a called name needs no calls_on_line: %+v", called)
	}
}
