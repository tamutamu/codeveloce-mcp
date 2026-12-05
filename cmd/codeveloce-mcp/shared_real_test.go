//go:build unix

package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestRealSharedDaemonServesSecondSessionWarm builds the binary, opens two
// MCP sessions one after another with --shared on a small Go module, and
// checks that the second session reuses the daemon's warm gopls.
func TestRealSharedDaemonServesSecondSessionWarm(t *testing.T) {
	if v := os.Getenv("CODEVELOCE_REAL_LSP"); v != "1" && v != "go" {
		t.Skip("set CODEVELOCE_REAL_LSP=1 or go")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not on PATH")
	}
	bin := filepath.Join(t.TempDir(), "codeveloce-mcp")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	ws := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.mod", "module example.com/m\n\ngo 1.22\n")
	write("a.go", "package m\n\nfunc Target() int { return 1 }\n")
	write("b.go", "package m\n\nfunc Caller() int { return Target() }\n")

	runtimeDir, err := os.MkdirTemp("", "slr")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(runtimeDir)

	session := func() (time.Duration, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		cmd := exec.Command(bin, "--shared", "--shared-idle", "30s", "--workspace", ws, "--result-format", "readable")
		cmd.Env = append(os.Environ(), "CODEVELOCE_RUNTIME_DIR="+runtimeDir)
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
		start := time.Now()
		cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer cs.Close()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_incoming_calls", Arguments: map[string]any{"path": "a.go", "symbol_path": "Target"}})
		if err != nil {
			t.Fatal(err)
		}
		elapsed := time.Since(start)
		var text strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				text.WriteString(tc.Text)
			}
		}
		return elapsed, text.String()
	}

	cold, out1 := session()
	warm, out2 := session()
	t.Logf("first session: %s, second session: %s", cold, warm)
	for _, out := range []string{out1, out2} {
		if !strings.Contains(out, "Caller") {
			t.Fatalf("incoming calls missing Caller:\n%s", out)
		}
	}
	socks, _ := filepath.Glob(filepath.Join(runtimeDir, "*.sock"))
	if len(socks) != 1 {
		t.Fatalf("want one shared daemon socket, got %v", socks)
	}
	if warm >= cold {
		t.Errorf("second session (%s) was not faster than the first (%s)", warm, cold)
	}
}
