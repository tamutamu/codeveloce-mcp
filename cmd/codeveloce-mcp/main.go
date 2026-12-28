package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/config"
	"github.com/tamutamu/codeveloce-mcp/internal/mcpserver"
	"github.com/tamutamu/codeveloce-mcp/internal/tools"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

var version = "dev"

func getVersion() string {
	if version != "" && version != "dev" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok {
		if bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			return bi.Main.Version
		}
	}
	return version
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "setup" {
		if err := runSetup(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "guidance" {
		// The block setup --apply writes, for manual installs and benchmarks.
		fmt.Print(agentGuidance)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "shared" {
		if err := runSharedCommand(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "review" {
		if err := runReview(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "doctor" {
		if err := runDoctor(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	var o serverOptions
	var showVersion, shared bool
	var sharedIdle time.Duration
	var daemonKey string

	// Parse server settings before starting the stdio transport.
	flag.StringVar(&o.root, "workspace", "", "workspace root (default: current working directory)")
	flag.StringVar(&o.logLevel, "log-level", "info", "debug|info|warn|error")
	flag.StringVar(&o.resultFormat, "result-format", "both", "MCP response: both (JSON text + structured), text (JSON only), readable (human-readable source for source-enabled search/relation tools)")
	flag.DurationVar(&o.timeout, "request-timeout", 0, "LSP request timeout (default 15s, 180s with managed LSP)")
	flag.DurationVar(&o.wait, "diagnostics-wait", 2*time.Second, "push diagnostics wait")
	flag.IntVar(&o.max, "max-results", 500, "maximum result count")
	flag.BoolVar(&showVersion, "version", false, "print version and exit")
	flag.BoolVar(&o.prewarm, "prewarm", true, "start installed language servers and load the TypeScript project in the background at startup")
	flag.BoolVar(&o.autoInstallLSP, "auto-install-lsp", false, "allow downloading pinned language servers on first use when not installed (requires Go or npx)")
	flag.BoolVar(&shared, "shared", false, "share warm language servers with other sessions on the same workspace through a background daemon (unix only; falls back to in-process)")
	flag.DurationVar(&sharedIdle, "shared-idle", 15*time.Minute, "with --shared: stop the daemon after this long without clients")
	flag.StringVar(&daemonKey, "daemon-key", "", "internal: run as the shared daemon for this key")
	flag.Parse()
	if flag.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "unexpected arguments:", flag.Args())
		os.Exit(2)
	}

	ver := getVersion()
	if showVersion {
		fmt.Printf("codeveloce-mcp %s\n", ver)
		return
	}
	if o.resultFormat != "both" && o.resultFormat != "text" && o.resultFormat != "readable" {
		fmt.Fprintln(os.Stderr, "invalid --result-format: expected both, text or readable")
		os.Exit(2)
	}
	if o.root == "" {
		var err error
		o.root, err = os.Getwd()
		if err != nil {
			fmt.Fprintln(os.Stderr, "failed to get current working directory:", err)
			os.Exit(2)
		}
	}

	level := new(slog.LevelVar)
	if err := level.UnmarshalText([]byte(o.logLevel)); err != nil {
		fmt.Fprintln(os.Stderr, "invalid --log-level")
		os.Exit(2)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level})))

	ws, err := workspace.Open(o.root)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	o.root = ws.Root()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch {
	case daemonKey != "":
		if err := runDaemon(ctx, ws, o, ver, daemonKey, sharedIdle); err != nil {
			slog.Error("shared daemon stopped", "error", err)
			os.Exit(1)
		}
		return
	case shared:
		err := runSharedClient(ctx, o, ver, sharedIdle)
		if err == nil || ctx.Err() != nil {
			return
		}
		if !errors.Is(err, errBeforeHandshake) {
			slog.Error("shared session ended", "error", err)
			return
		}
		slog.Warn("shared daemon unavailable; serving in-process", "error", err)
	}
	if err := runInProcess(ctx, ws, o, ver); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

// serverOptions are the settings that decide engine behavior. Two clients
// share a daemon only when all of them match.
type serverOptions struct {
	root, logLevel, resultFormat string
	timeout, wait                time.Duration
	max                          int
	prewarm, autoInstallLSP      bool
}

func (o serverOptions) args() []string {
	return []string{
		"--workspace", o.root,
		"--log-level", o.logLevel,
		"--result-format", o.resultFormat,
		"--request-timeout", o.timeout.String(),
		"--diagnostics-wait", o.wait.String(),
		"--max-results", strconv.Itoa(o.max),
		"--prewarm=" + strconv.FormatBool(o.prewarm),
		"--auto-install-lsp=" + strconv.FormatBool(o.autoInstallLSP),
	}
}

func newEngine(ws *workspace.Workspace, o serverOptions) (*tools.Engine, error) {
	cfg, err := config.Load(config.Runtime{Workspace: ws.Root(), RequestTimeout: o.timeout, DiagnosticsWait: o.wait, MaxResults: o.max, AutoInstallLSP: o.autoInstallLSP})
	if err != nil {
		return nil, err
	}
	return tools.New(ws, cfg), nil
}

func shutdownEngine(engine *tools.Engine) {
	// Let active language servers exit cleanly before forcing termination.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	engine.Sessions.Shutdown(shutdownCtx)
}

func runInProcess(ctx context.Context, ws *workspace.Workspace, o serverOptions, ver string) error {
	engine, err := newEngine(ws, o)
	if err != nil {
		return err
	}
	if o.prewarm {
		// Background only: the MCP handshake must not wait for a server.
		engine.Prewarm(ctx)
	}
	server := mcpserver.NewWithOptions(engine, ver, o.resultFormat)
	if err := server.Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		slog.Error("mcp server stopped", "error", err)
	}
	shutdownEngine(engine)
	return nil
}
