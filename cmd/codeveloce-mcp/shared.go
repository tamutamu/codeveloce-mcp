package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/daemon"
	"github.com/tamutamu/codeveloce-mcp/internal/mcpserver"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

// errBeforeHandshake marks failures that happened before any stdin byte was
// forwarded, so the caller can still serve in-process.
var errBeforeHandshake = errors.New("shared daemon unavailable")

func daemonKey(o serverOptions, ver string, idle time.Duration) string {
	return daemon.Key(ver, daemon.BinaryIdentity(), o.root, o.logLevel, o.resultFormat,
		o.timeout.String(), o.wait.String(), strconv.Itoa(o.max),
		strconv.FormatBool(o.prewarm), strconv.FormatBool(o.autoInstallLSP), idle.String())
}

// runSharedClient pipes this process's stdio MCP stream to the workspace
// daemon, starting the daemon when none answers.
func runSharedClient(ctx context.Context, o serverOptions, ver string, idle time.Duration) error {
	key := daemonKey(o, ver, idle)
	paths, err := daemon.PathsFor(key)
	if err != nil {
		return fmt.Errorf("%w: %v", errBeforeHandshake, err)
	}
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("%w: %v", errBeforeHandshake, err)
	}
	spawn := func(p daemon.Paths) error {
		args := append(o.args(), "--shared-idle", idle.String(), "--daemon-key", key)
		return daemon.Spawn(p, exe, args)
	}
	conn, err := daemon.Dial(ctx, paths, spawn, 10*time.Second)
	if err != nil {
		return fmt.Errorf("%w: %v", errBeforeHandshake, err)
	}
	slog.Debug("connected to shared daemon", "socket", paths.Socket)
	return daemon.Pipe(ctx, conn, os.Stdin, os.Stdout)
}

// runDaemon owns one engine and serves every connecting MCP client from it.
func runDaemon(ctx context.Context, ws *workspace.Workspace, o serverOptions, ver, key string, idle time.Duration) error {
	paths, err := daemon.PathsFor(key)
	if err != nil {
		return err
	}
	ln, release, err := daemon.Listen(paths)
	if errors.Is(err, daemon.ErrAlreadyRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer release()

	engine, err := newEngine(ws, o)
	if err != nil {
		ln.Close()
		return err
	}
	if o.prewarm {
		engine.Prewarm(ctx)
	}
	server := mcpserver.NewWithOptions(engine, ver, o.resultFormat)
	if err := daemon.WriteInfo(paths, daemon.Info{PID: os.Getpid(), Workspace: ws.Root(), Version: ver, Format: o.resultFormat, Binary: daemon.BinaryIdentity(), Started: time.Now(), Socket: paths.Socket, Log: paths.Log, AutoInstall: o.autoInstallLSP}); err != nil {
		slog.Warn("write daemon info", "error", err)
	}
	defer daemon.RemoveInfo(paths)
	slog.Info("shared daemon listening", "socket", paths.Socket, "workspace", ws.Root(), "idle", idle)
	err = daemon.Serve(ctx, ln, idle, func(ctx context.Context, conn net.Conn) {
		defer conn.Close()
		ss, err := server.Connect(ctx, &mcp.IOTransport{Reader: conn, Writer: conn}, nil)
		if err != nil {
			slog.Warn("client connect failed", "error", err)
			return
		}
		ss.Wait()
	})
	shutdownEngine(engine)
	slog.Info("shared daemon stopped")
	return err
}

// runSharedCommand implements `codeveloce-mcp shared status|stop`.
func runSharedCommand(args []string, out io.Writer) error {
	if len(args) != 1 || (args[0] != "status" && args[0] != "stop") {
		return fmt.Errorf("usage: codeveloce-mcp shared status|stop")
	}
	infos, err := daemon.List()
	if err != nil {
		return err
	}
	if len(infos) == 0 {
		fmt.Fprintln(out, "No shared daemons running.")
		return nil
	}
	for _, info := range infos {
		if args[0] == "stop" {
			if err := daemon.Stop(info); err != nil {
				return fmt.Errorf("stop pid %d: %w", info.PID, err)
			}
			fmt.Fprintf(out, "Stopped pid %d (%s)\n", info.PID, info.Workspace)
			continue
		}
		fmt.Fprintf(out, "pid %d  %s  %s  up %s  log %s\n", info.PID, info.Version, info.Workspace, time.Since(info.Started).Round(time.Second), info.Log)
	}
	return nil
}
