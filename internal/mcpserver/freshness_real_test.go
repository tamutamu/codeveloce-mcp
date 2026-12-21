package mcpserver

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

type liveMCP struct {
	root    string
	write   func(string, string)
	connect func() *mcp.ClientSession
	call    func(*mcp.ClientSession, string, map[string]any) string
}

func newLiveMCP(t *testing.T, profile, command string, args ...string) liveMCP {
	t.Helper()
	if os.Getenv("CODEVELOCE_REAL_LSP") == "" {
		t.Skip("set CODEVELOCE_REAL_LSP=1")
	}
	root := t.TempDir()
	write := func(path, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, path), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	e := tools.New(ws, config.Runtime{Workspace: root, RequestTimeout: 15 * time.Second, MaxResults: 100, DiagnosticsWait: 2 * time.Second, Servers: map[string][]config.Server{profile: {{Command: command, Args: args, Directory: "."}}}})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		e.Sessions.Shutdown(ctx)
	})
	server := NewWithOptions(e, "test", "readable")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	connect := func() *mcp.ClientSession {
		ct, st := mcp.NewInMemoryTransports()
		ss, err := server.Connect(ctx, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "freshness-test", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close(); ss.Wait() })
		return cs
	}

	call := func(cs *mcp.ClientSession, name string, args map[string]any) string {
		t.Helper()
		start := time.Now()
		result, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		text := result.Content[0].(*mcp.TextContent).Text
		t.Logf("%s %v\n%s", name, time.Since(start).Round(time.Millisecond), text)
		if result.IsError {
			t.Fatal(text)
		}
		return text
	}
	return liveMCP{root, write, connect, call}
}

// Two MCP clients share one gopls, as they do with --shared.
func TestRealContextFreshness(t *testing.T) {
	live := newLiveMCP(t, "go", "gopls")
	write, call := live.write, live.call
	write("go.mod", "module example.org/fresh\n\ngo 1.23\n")
	write("api.go", "package fresh\nfunc Price() int { return 1 }\n")
	write("use.go", "package fresh\nvar First = Price()\n")

	a, b := live.connect(), live.connect()
	paths := map[string]any{"paths": []string{"api.go", "use.go"}}
	refs := map[string]any{"path": "api.go", "symbol_path": "Price"}
	if !strings.Contains(call(a, "find_references", refs), "use.go:2") {
		t.Fatal("initial reference missing")
	}
	write("use.go", "package fresh\nvar First = Price()\nvar Second = Price()\n")
	if strings.Contains(call(b, "check_errors", paths), "Context changed") {
		t.Fatal("other session saw history")
	}
	check := func(want string) {
		t.Helper()
		text := call(a, "check_errors", paths)
		if !strings.Contains(text, "0 error(s)") || strings.Contains(text, "Context unverified") || strings.Contains(text, "Context changed") != (want != "") || !strings.Contains(text, want) {
			t.Fatalf("expected change %q, got %s", want, text)
		}
	}
	if text := call(a, "check_errors", map[string]any{"paths": paths["paths"], "refresh_context": false}); strings.Contains(text, "Context ") {
		t.Fatal("opt-out ignored")
	}
	check("+use.go:3")
	check("")
	write("use.go", "package fresh\nvar First = Price()\nvar Second = Price()\nvar Other = 3\n")
	check("")
	write("use.go", "package fresh\nvar First = Price()\nvar Other = 3\n")
	check("-use.go:3")
	call(a, "get_definition", map[string]any{"path": "use.go", "name": "Price", "line": 2})
	write("api.go", "package fresh\nfunc Price() int64 { return 1 }\n")
	check("get_definition")
	check("")
	call(a, "describe_symbol", map[string]any{"path": "use.go", "name": "Price", "line": 2})
	write("api.go", "package fresh\nfunc Price() float64 { return 1 }\n")
	check("describe_symbol")
	check("")
	write("api.go", "package fresh\nfunc Cost() int { return 1 }\n")
	write("use.go", "package fresh\nvar First = Cost()\n")
	if text := call(a, "check_errors", paths); !strings.Contains(text, "Context unverified:") || !strings.Contains(text, "find_references") || strings.Contains(text, "-use.go:2") {
		t.Fatalf("deleted target reported as a complete empty set: %s", text)
	}
	if text := call(a, "check_errors", paths); strings.Contains(text, "find_references") {
		t.Fatalf("retired target was retried: %s", text)
	}
}

func TestRealFreshnessAcrossFiles(t *testing.T) {
	for _, tc := range []struct{ profile, command, ext, api, use, added string }{
		{"typescript-javascript", "typescript-language-server", "ts", "export function price() { return 1 }", "import {price} from './api'\nconst x = price()", "const y = price()"},
		{"python", "pyright-langserver", "py", "def price() -> int:\n    return 1", "from api import price\nx = price()", "y = price()"},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			live := newLiveMCP(t, tc.profile, tc.command, "--stdio")
			api, use := "api."+tc.ext, "use."+tc.ext
			if tc.ext == "ts" {
				live.write("tsconfig.json", `{"compilerOptions":{"module":"commonjs"},"include":["*.ts"]}`)
			}
			live.write(api, tc.api+"\n")
			live.write(use, tc.use+"\n")
			cs := live.connect()
			if !strings.Contains(live.call(cs, "find_references", map[string]any{"path": api, "symbol_path": "price"}), use+":2") {
				t.Fatal("original use not found")
			}
			live.write(use, tc.use+"\n"+tc.added+"\n")
			args := map[string]any{"paths": []string{use}}
			if text := live.call(cs, "check_errors", args); !strings.Contains(text, "+"+use+":3") || !strings.Contains(text, "0 error(s)") {
				t.Fatal(text)
			}
			if text := live.call(cs, "check_errors", args); strings.Contains(text, "Context ") {
				t.Fatal(text)
			}
		})
	}
}

func TestRealFreshnessCost(t *testing.T) {
	live := newLiveMCP(t, "go", "gopls")
	live.write("go.mod", "module example.org/cost\n\ngo 1.23\n")
	live.write("api.go", "package cost\nfunc Price() int { return 1 }\n")
	live.write("use.go", "package cost\nfunc Start() int { return Price() }\n")
	cs := live.connect()
	symbol := map[string]any{"path": "api.go", "symbol_path": "Price"}
	at := map[string]any{"path": "use.go", "name": "Price", "line": 2}
	live.call(cs, "find_references", symbol)
	live.call(cs, "get_incoming_calls", symbol)
	live.call(cs, "get_definition", at)
	live.call(cs, "describe_symbol", at)
	args := map[string]any{"paths": []string{"api.go", "use.go"}}
	baseline := live.call(cs, "check_errors", args)
	if strings.Contains(baseline, "Context ") {
		t.Fatal(baseline)
	}
	var samples [2][]time.Duration
	for round := range 20 {
		for pos := range 2 {
			arm := (round + pos) % 2
			args["refresh_context"] = arm == 1
			start := time.Now()
			result := live.call(cs, "check_errors", args)
			samples[arm] = append(samples[arm], time.Since(start))
			if result != baseline {
				t.Fatalf("response changed without an edit: %s", result)
			}
		}
	}
	for arm, series := range samples {
		slices.Sort(series)
		t.Logf("refresh_context=%t median=%v range=%v..%v", arm == 1, (series[9]+series[10])/2, series[0], series[19])
	}
	live.write("use.go", "package cost\nfunc Start() int { return Price() }\nfunc Extra() int { return Price() }\n")
	result := live.call(cs, "check_errors", map[string]any{"paths": []string{"use.go"}})
	if !strings.Contains(result, "get_incoming_calls") || !strings.Contains(result, "find_references") {
		t.Fatal(result)
	}
}

func TestRealFreshnessBehaviorAndImplementations(t *testing.T) {
	live := newLiveMCP(t, "go", "gopls")
	live.write("go.mod", "module example.org/shop\n\ngo 1.23\n")
	live.write("api.go", "package shop\ntype Store interface { Price() int }\n")
	live.write("use.go", "package shop\nfunc Total() int { return tax(10) }\n")
	fn := "package shop\nfunc tax(n int) int {\n return n + 1\n}\n"
	live.write("tax.go", fn)
	cs := live.connect()
	live.call(cs, "find_implementations", map[string]any{"path": "api.go", "symbol_path": "Store"})
	live.call(cs, "follow_definition", map[string]any{"path": "use.go", "name": "tax", "line": 2})
	live.write("tax.go", strings.Replace(fn, "+ 1", "+ 2", 1))
	live.write("shop.go", "package shop\ntype Shop struct{}\nfunc (Shop) Price() int { return 1 }\n")
	paths := map[string]any{"paths": []string{"tax.go", "shop.go"}}
	text := live.call(cs, "check_errors", paths)
	for _, want := range []string{"0 error(s)", "follow_definition", "find_implementations", "+shop.go:2"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %s", want, text)
		}
	}
	if text := live.call(cs, "check_errors", paths); strings.Contains(text, "Context ") {
		t.Fatal(text)
	}
}
