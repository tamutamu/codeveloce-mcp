package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func assistEngine(t *testing.T, files map[string]string, profile, binary string, args ...string) (*Engine, string) {
	t.Helper()
	if os.Getenv("CODEVELOCE_REAL_LSP") == "" {
		t.Skip("set CODEVELOCE_REAL_LSP=1")
	}
	if _, err := exec.LookPath(binary); err != nil {
		t.Fatalf("%s not installed: %v", binary, err)
	}
	root := t.TempDir()
	for name, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	server := config.Server{Command: binary, Args: args, Directory: "."}
	if profile == "typescript-javascript" && os.Getenv("CODEVELOCE_TSSERVER_PATH") != "" {
		server.InitializationOptions = map[string]any{"tsserver": map[string]any{"path": os.Getenv("CODEVELOCE_TSSERVER_PATH")}}
	}
	e := New(ws, config.Runtime{Workspace: root, RequestTimeout: 30 * time.Second, MaxResults: 100, DiagnosticsWait: 2 * time.Second,
		Servers: map[string][]config.Server{profile: {server}}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		e.Sessions.Shutdown(ctx)
	})
	return e, root
}

func TestRealAssistToolsTypeScript(t *testing.T) {
	e, root := assistEngine(t, map[string]string{
		"tsconfig.json": `{"compilerOptions":{"strict":true,"module":"commonjs"},"include":["*.ts"]}`,
		"shape.ts":      "export interface Shape {\n  area(): number\n}\n\nexport class Square implements Shape {\n  constructor(public side: number) {}\n  area() {\n    return this.side * this.side\n  }\n}\n",
		"use.ts":        "import { Square } from './shape'\nconst sq = new Square(2)\nexport const label: string = sq.area()\n",
		"circle.ts":     "import { Shape } from './shape'\n\nexport class Circle implements Shape {\n}\n",
		"missing.ts":    "export const made = new Square(3)\n",
	}, "typescript-javascript", "typescript-language-server", "--stdio")
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	start := time.Now()
	step := func(name string) {
		t.Logf("%s: %v", name, time.Since(start).Round(time.Millisecond))
		start = time.Now()
	}
	checked, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"use.ts", "shape.ts"}})
	step("check_errors")
	if err != nil {
		t.Fatalf("check_errors: %v", err)
	}
	ds := checked["diagnostics"].([]core.Diagnostic)
	if len(ds) != 1 || ds[0].Path != "use.ts" || ds[0].Range.Start.Line != 3 || ds[0].Severity != "error" {
		t.Fatalf("check_errors = %+v", checked)
	}

	described, err := e.DescribeSymbol(ctx, map[string]any{"path": "use.ts", "name": "sq", "line": 2})
	if err != nil {
		t.Fatalf("describe_symbol: %v", err)
	}
	step("describe_symbol")
	symbol := described["symbol"].(map[string]any)
	if !strings.Contains(symbol["hover"].(string), "Square") {
		t.Fatalf("hover = %#v", symbol)
	}
	names := map[string]bool{}
	for _, m := range symbol["members"].([]map[string]any) {
		names[m["name"].(string)] = true
	}
	if !names["area"] || !names["side"] {
		t.Fatalf("members = %#v", symbol["members"])
	}

	outline, err := e.FileOutline(ctx, map[string]any{"path": "shape.ts"})
	if err != nil {
		t.Fatalf("file_outline: %v", err)
	}
	step("file_outline")
	var outlined []string
	for _, row := range outline["outline"].([]map[string]any) {
		outlined = append(outlined, row["name"].(string))
	}
	if got := strings.Join(outlined, ","); !strings.Contains(got, "Shape") || !strings.Contains(got, "Square") || !strings.Contains(got, "area") {
		t.Fatalf("outline = %v", outlined)
	}

	listed, err := e.Refactor(ctx, map[string]any{"path": "circle.ts", "line": 3, "name": "Circle"})
	if err != nil {
		t.Fatalf("refactor list: %v", err)
	}
	step("refactor list")
	implement := ""
	for _, a := range listed["actions"].([]map[string]any) {
		if strings.Contains(a["title"].(string), "Implement interface") {
			implement = a["title"].(string)
		}
	}
	if implement == "" {
		t.Fatalf("no Implement interface action: %#v", listed["actions"])
	}
	if _, err := e.Refactor(ctx, map[string]any{"path": "circle.ts", "line": 3, "name": "Circle", "action": implement}); err != nil {
		t.Fatalf("refactor apply: %v", err)
	}
	step("refactor apply")
	if b, _ := os.ReadFile(filepath.Join(root, "circle.ts")); !strings.Contains(string(b), "area()") {
		t.Fatalf("circle.ts after implement:\n%s", b)
	}

	fileLevel, err := e.Refactor(ctx, map[string]any{"path": "missing.ts"})
	if err != nil {
		t.Fatalf("refactor file-level: %v", err)
	}
	step("refactor file-level list")
	addImports := ""
	for _, a := range fileLevel["actions"].([]map[string]any) {
		if strings.Contains(strings.ToLower(a["title"].(string)), "missing import") {
			addImports = a["title"].(string)
		}
	}
	if addImports == "" {
		t.Fatalf("no missing-imports action: %#v", fileLevel["actions"])
	}
	if _, err := e.Refactor(ctx, map[string]any{"path": "missing.ts", "action": addImports}); err != nil {
		t.Fatalf("add missing imports: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "missing.ts")); !strings.Contains(string(b), "import") || !strings.Contains(string(b), "Square") {
		t.Fatalf("missing.ts after imports:\n%s", b)
	}
	step("add missing imports")
	after, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"circle.ts", "missing.ts"}})
	step("check_errors after fixes")
	t.Logf("after = %+v", after["meta"])
	if err != nil {
		t.Fatalf("check_errors after fixes: %v", err)
	}
	for _, d := range after["diagnostics"].([]core.Diagnostic) {
		if d.Severity == "error" {
			t.Fatalf("errors remain after fixes: %+v", after["diagnostics"])
		}
	}
}

func TestRealAssistToolsGoAndPython(t *testing.T) {
	t.Run("go", func(t *testing.T) {
		e, _ := assistEngine(t, map[string]string{
			"go.mod":  "module example.com/x\n\ngo 1.26.0\n",
			"shop.go": "package x\n\ntype Cart struct{ Items []string }\n\nfunc (c *Cart) Count() int { return len(c.Items) }\n",
			"use.go":  "package x\n\nfunc Total() string {\n\tc := &Cart{}\n\treturn c.Count()\n}\n",
		}, "go", "gopls")
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		checked, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"use.go"}})
		if err != nil {
			t.Fatal(err)
		}
		if ds := checked["diagnostics"].([]core.Diagnostic); len(ds) == 0 || ds[0].Range.Start.Line != 5 {
			t.Fatalf("go check_errors = %+v", checked)
		}
		described, err := e.DescribeSymbol(ctx, map[string]any{"path": "use.go", "name": "c", "line": 4})
		if err != nil {
			t.Fatal(err)
		}
		if s := described["symbol"].(map[string]any); !strings.Contains(s["hover"].(string), "Cart") {
			t.Fatalf("go hover = %#v", s)
		}
	})
	t.Run("python", func(t *testing.T) {
		if os.Getenv("CODEVELOCE_REAL_LSP") == "go" {
			t.Skip("Go only")
		}
		e, _ := assistEngine(t, map[string]string{
			"pyrightconfig.json": `{"include":["."]}`,
			"shop.py":            "class Cart:\n    def count(self) -> int:\n        return 0\n",
			"use.py":             "from shop import Cart\n\n\ndef total() -> str:\n    return Cart().count()\n",
		}, "python", "pyright-langserver", "--stdio")
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		checked, err := e.CheckErrors(ctx, map[string]any{"paths": []any{"use.py"}})
		if err != nil {
			t.Fatal(err)
		}
		if ds := checked["diagnostics"].([]core.Diagnostic); len(ds) == 0 || ds[0].Range.Start.Line != 5 {
			t.Fatalf("python check_errors = %+v", checked)
		}
		outline, err := e.FileOutline(ctx, map[string]any{"path": "shop.py"})
		if err != nil {
			t.Fatal(err)
		}
		if rows := outline["outline"].([]map[string]any); len(rows) < 2 || rows[0]["name"] != "Cart" {
			t.Fatalf("python outline = %#v", rows)
		}
	})
}

func writeWorkspaceFile(t *testing.T, root, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
