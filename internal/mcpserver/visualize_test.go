package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/core"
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

func TestRealVisualizeGraphs(t *testing.T) {
	live := newLiveMCP(t, "go", "gopls")
	live.write("go.mod", "module example.org/visual\n\ngo 1.26\n")
	live.write("api.go", "package visual\nfunc Bottom(x int) int { return x * 2 }\nfunc Middle(x int) int { return Bottom(x) }\nfunc Side(x int) int { return x }\nfunc Top(x int) int { return Side(Middle(x)) }\nfunc Start() int { return Top(5) }\n")
	cs := live.connect()
	for _, tc := range []struct {
		view, symbol string
		wants        []string
	}{
		{"overview", "Middle", []string{"Call graph", "Go data flow", "Direct change impact", "Go package architecture", "id=\"resize\""}},
		{"architecture", "", []string{"Go package architecture", "example.org/visual"}},
		{"call_graph", "Middle", []string{"Call graph", "Bottom", "Top", "Start"}},
		{"data_flow", "Bottom", []string{"Go data flow", "parameter", "return"}},
		{"impact", "Bottom", []string{"Direct change impact", "reference file", "api.go"}},
	} {
		path := "api.go"
		if tc.view == "architecture" {
			path = "."
		}
		output := tc.view + ".html"
		in := map[string]any{"view": tc.view, "path": path, "output": output}
		if tc.symbol != "" {
			in["symbol_path"] = tc.symbol
		}
		message := live.call(cs, "visualize_code", in)
		if !strings.Contains(message, output) {
			t.Fatal(message)
		}
		raw, err := os.ReadFile(filepath.Join(live.root, output))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range tc.wants {
			if !strings.Contains(string(raw), want) {
				t.Fatalf("%s did not contain %q", tc.view, want)
			}
		}
		if tc.view == "impact" {
			graph := decodeReportGraph(t, raw)
			if graph.Nodes[0].Line != 2 {
				t.Fatalf("impact report did not locate declaration: %+v", graph.Nodes[0])
			}
		}
		if tc.view == "call_graph" {
			graph := decodeReportGraph(t, raw)
			assertGraphEdge(t, graph, "Start", "Top")
			assertGraphEdge(t, graph, "Top", "Middle")
			assertGraphEdge(t, graph, "Top", "Side")
			assertGraphEdge(t, graph, "Middle", "Bottom")
			if !graph.Meta.Complete {
				t.Fatalf("partial Go graph: %+v", graph.Meta)
			}
		}
	}
}

func decodeReportGraph(t *testing.T, raw []byte) core.CodeGraph {
	t.Helper()
	_, rest, ok := strings.Cut(string(raw), "const graph = ")
	if !ok {
		t.Fatal("graph JSON absent")
	}
	payload, _, ok := strings.Cut(rest, ";\n")
	if !ok {
		t.Fatal("graph JSON end absent")
	}
	var graph core.CodeGraph
	if err := json.Unmarshal([]byte(payload), &graph); err != nil {
		t.Fatal(err)
	}
	return graph
}

func assertGraphEdge(t *testing.T, graph core.CodeGraph, from, to string) {
	t.Helper()
	names := map[string]string{}
	for _, node := range graph.Nodes {
		names[node.ID] = node.Label
	}
	for _, edge := range graph.Edges {
		if strings.HasSuffix(names[edge.From], from) && strings.HasSuffix(names[edge.To], to) {
			return
		}
	}
	t.Fatalf("missing call edge %s -> %s: %+v", from, to, graph)
}

func TestRealVisualizeOtherLanguageCallGraphs(t *testing.T) {
	for _, tc := range []struct{ profile, command, ext, api, caller, start string }{
		{"typescript-javascript", "typescript-language-server", "ts", "export function bottom() { return 2 }\nexport function middle() { return bottom() }\n", "import {middle} from './api';\nexport function top(){return middle()}\n", "import {top} from './caller';\nexport function start(){return top()}\n"},
		{"python", "pyright-langserver", "py", "def bottom():\n    return 2\ndef middle():\n    return bottom()\n", "from api import middle\ndef top():\n    return middle()\n", "from caller import top\ndef start():\n    return top()\n"},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			live := newLiveMCP(t, tc.profile, tc.command, "--stdio")
			if tc.ext == "ts" {
				live.write("tsconfig.json", `{"compilerOptions":{"module":"commonjs"},"include":["*.ts"]}`)
			}
			live.write("api."+tc.ext, tc.api)
			live.write("caller."+tc.ext, tc.caller)
			live.write("start."+tc.ext, tc.start)
			cs := live.connect()
			live.call(cs, "visualize_code", map[string]any{"view": "call_graph", "path": "api." + tc.ext, "symbol_path": "middle", "output": "calls.html"})
			raw, err := os.ReadFile(filepath.Join(live.root, "calls.html"))
			if err != nil {
				t.Fatal(err)
			}
			graph := decodeReportGraph(t, raw)
			assertGraphEdge(t, graph, "top", "middle")
			assertGraphEdge(t, graph, "start", "top")
			if graph.Meta.Complete {
				assertGraphEdge(t, graph, "middle", "bottom")
			}
		})
	}
}
