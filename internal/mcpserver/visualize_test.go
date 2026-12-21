package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

func TestVisualizationWritesOnlyNewHTML(t *testing.T) {
	root := t.TempDir()
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	engine := tools.New(ws, config.Runtime{})
	calls := 0
	def := visualizationDefinition([]definition{{
		name: "find_references",
		call: func(_ context.Context, _ *tools.Engine, in map[string]any) (map[string]any, error) {
			calls++
			if in["path"] != "a.go" || in["symbol_path"] != "Target" || len(in) != 2 {
				t.Fatalf("unexpected query: %v", in)
			}
			return map[string]any{"locations": []map[string]any{{"path": "b.go", "preview": "Target()"}}}, nil
		},
	}})
	for _, output := range []string{"../escape.html", filepath.Join(t.TempDir(), "absolute.html"), "file.go"} {
		if _, err := def.call(context.Background(), engine, map[string]any{"view": "references", "path": "a.go", "symbol_path": "Target", "output": output}); err == nil {
			t.Fatalf("accepted %q", output)
		}
	}
	if calls != 0 {
		t.Fatal("invalid output triggered a query")
	}
	args := map[string]any{"view": "references", "path": "a.go", "symbol_path": "Target", "output": "report.html"}
	if _, err := def.call(context.Background(), engine, args); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "report.html")
	before, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(before), "Target()") {
		t.Fatalf("report: %s %v", before, err)
	}
	if _, err := def.call(context.Background(), engine, args); err == nil {
		t.Fatal("overwrote existing report")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(before) != string(after) {
		t.Fatal("existing report changed")
	}
}

func TestSaveHTMLRejectsSymlinkEscape(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	if err := saveHTML(root, "link/report.html", []byte("test")); err == nil {
		t.Fatal("created report outside workspace")
	}
	if _, err := os.Stat(filepath.Join(outside, "report.html")); !os.IsNotExist(err) {
		t.Fatal("outside file exists")
	}
}

func TestRealVisualizeCode(t *testing.T) {
	live := newLiveMCP(t, "go", "gopls")
	live.write("go.mod", "module example.org/visual\n\ngo 1.23\n")
	live.write("api.go", "package visual\nfunc Target() {}\ntype Runner interface { Run() }\ntype Worker struct{}\nfunc (Worker) Run() {}\n")
	live.write("use.go", "package visual\nfunc Caller() { Target() }\n")
	cs := live.connect()
	for _, tc := range []struct{ view, want string }{
		{"callers", "Caller"}, {"references", "use.go"}, {"outline", "Target"}, {"implementations", "Worker"},
	} {
		output := tc.view + ".html"
		in := map[string]any{"view": tc.view, "path": "api.go", "output": output}
		if tc.view == "implementations" {
			in["symbol_path"] = "Runner"
		} else if tc.view != "outline" {
			in["symbol_path"] = "Target"
		}
		if message := live.call(cs, "visualize_code", in); !strings.Contains(message, output) {
			t.Fatalf("missing report path: %s", message)
		}
		b, err := os.ReadFile(filepath.Join(live.root, output))
		if err != nil || !strings.Contains(string(b), tc.want) {
			t.Fatalf("%s report: %v", tc.view, err)
		}
	}
}
