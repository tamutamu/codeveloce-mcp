package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/tamutamu/codeveloce-mcp/internal/daemon"
	"github.com/tamutamu/codeveloce-mcp/internal/workspace"
)

const callUsage = `usage: codeveloce-mcp call [--workspace DIR] [--auto-install-lsp] [--json | --html] <tool> [key=value ...]

Runs one tool against the workspace's shared daemon, starting it when needed,
so repeated calls from a shell, script or git hook reuse warm language servers.

  codeveloce-mcp call                                   list tools
  codeveloce-mcp call get_incoming_calls path=src/a.ts symbol_path=parse
  codeveloce-mcp call check_errors                      type errors in changed files
  codeveloce-mcp call resolve_imports path=x.ts names=A,B apply=true

Values are coerced to the parameter's schema type; for arrays repeat the key or separate values with commas.
Exit status: 0 success, 1 tool error, 2 usage or connection error.`

// errToolFailed is a tool-level error already printed to stdout.
var errToolFailed = errors.New("tool returned an error")

func runCall(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("call", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	root := flags.String("workspace", "", "workspace root (default: current directory)")
	autoInstall := flags.Bool("auto-install-lsp", false, "allow downloading pinned language servers")
	asJSON := flags.Bool("json", false, "print the structured JSON result")
	asHTML := flags.Bool("html", false, "print a standalone HTML report")
	timeout := flags.Duration("timeout", 5*time.Minute, "overall timeout")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%v\n\n%s", err, callUsage)
	}
	if *asJSON && *asHTML {
		return fmt.Errorf("--json and --html are mutually exclusive")
	}
	if *asHTML && flags.NArg() == 0 {
		return fmt.Errorf("--html requires a tool name")
	}
	if *root == "" {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}
		*root = wd
	}
	ws, err := workspace.Open(*root)
	if err != nil {
		return err
	}
	format := "readable"
	if *asJSON || *asHTML {
		format = "both"
	}
	o := serverOptions{root: ws.Root(), logLevel: "info", resultFormat: format, wait: 2 * time.Second, max: 500, prewarm: true, autoInstallLSP: *autoInstall}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	conn, err := dialForCall(ctx, o)
	if err != nil {
		return err
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "codeveloce-mcp-cli", Version: getVersion()}, nil)
	cs, err := client.Connect(ctx, &mcp.IOTransport{Reader: conn, Writer: conn}, nil)
	if err != nil {
		return fmt.Errorf("connect to shared daemon: %w", err)
	}
	defer cs.Close()

	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	rest := flags.Args()
	if len(rest) == 0 {
		printToolList(stdout, list.Tools)
		return nil
	}
	var tool *mcp.Tool
	for _, t := range list.Tools {
		if t.Name == rest[0] {
			tool = t
		}
	}
	if tool == nil {
		return fmt.Errorf("unknown tool %q; run `codeveloce-mcp call` to list tools", rest[0])
	}
	arguments, err := parseCallArgs(tool, rest[1:])
	if err != nil {
		return err
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: arguments})
	if err != nil {
		return err
	}
	if *asHTML {
		if err := renderHTML(stdout, tool.Name, arguments, res); err != nil {
			return err
		}
	} else if *asJSON && res.StructuredContent != nil {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(res.StructuredContent); err != nil {
			return err
		}
	} else {
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				fmt.Fprint(stdout, tc.Text)
				if !strings.HasSuffix(tc.Text, "\n") {
					fmt.Fprintln(stdout)
				}
			}
		}
	}
	if res.IsError {
		return errToolFailed
	}
	return nil
}

// dialForCall prefers any running daemon for this workspace and output
// format (for example one an agent session started with other flags), then
// falls back to the CLI's own daemon.
func dialForCall(ctx context.Context, o serverOptions) (net.Conn, error) {
	if infos, err := daemon.List(); err == nil {
		bin := daemon.BinaryIdentity()
		for _, info := range infos {
			// A daemon started without --auto-install-lsp cannot serve a
			// call that asks for it; any daemon serves a call that does not.
			if info.Workspace == o.root && info.Format == o.resultFormat && info.Binary == bin && (info.AutoInstall || !o.autoInstallLSP) {
				var d net.Dialer
				if conn, err := d.DialContext(ctx, "unix", info.Socket); err == nil {
					return conn, nil
				}
			}
		}
	}
	idle := 15 * time.Minute
	key := daemonKey(o, getVersion(), idle)
	paths, err := daemon.PathsFor(key)
	if err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	spawn := func(p daemon.Paths) error {
		return daemon.Spawn(p, exe, append(o.args(), "--shared-idle", idle.String(), "--daemon-key", key))
	}
	return daemon.Dial(ctx, paths, spawn, 10*time.Second)
}

func printToolList(w io.Writer, tools []*mcp.Tool) {
	sort.Slice(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	for _, t := range tools {
		props, required := schemaProps(t)
		names := make([]string, 0, len(props))
		for name := range props {
			names = append(names, name)
		}
		sort.Strings(names)
		for i, name := range names {
			if !required[name] {
				names[i] = "[" + name + "]"
			}
		}
		fmt.Fprintf(w, "%s %s\n    %s\n", t.Name, strings.Join(names, " "), t.Description)
	}
}

func schemaProps(t *mcp.Tool) (map[string]map[string]any, map[string]bool) {
	props := map[string]map[string]any{}
	required := map[string]bool{}
	schema, ok := t.InputSchema.(map[string]any)
	if !ok {
		data, err := json.Marshal(t.InputSchema)
		if err != nil || json.Unmarshal(data, &schema) != nil {
			return props, required
		}
	}
	if p, ok := schema["properties"].(map[string]any); ok {
		for name, v := range p {
			if m, ok := v.(map[string]any); ok {
				props[name] = m
			}
		}
	}
	if r, ok := schema["required"].([]any); ok {
		for _, v := range r {
			if s, ok := v.(string); ok {
				required[s] = true
			}
		}
	}
	return props, required
}

// parseCallArgs turns key=value pairs into arguments typed by the schema.
func parseCallArgs(t *mcp.Tool, pairs []string) (map[string]any, error) {
	props, _ := schemaProps(t)
	out := map[string]any{}
	for _, pair := range pairs {
		key, value, ok := strings.Cut(pair, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("argument %q is not key=value", pair)
		}
		prop, known := props[key]
		if !known {
			return nil, fmt.Errorf("%s has no parameter %q", t.Name, key)
		}
		typ, _ := prop["type"].(string)
		switch typ {
		case "integer", "number":
			n, err := strconv.Atoi(value)
			if err != nil {
				return nil, fmt.Errorf("%s must be a number: %q", key, value)
			}
			out[key] = n
		case "boolean":
			b, err := strconv.ParseBool(value)
			if err != nil {
				return nil, fmt.Errorf("%s must be true or false: %q", key, value)
			}
			out[key] = b
		case "array":
			list, _ := out[key].([]any)
			for _, item := range strings.Split(value, ",") {
				if item = strings.TrimSpace(item); item != "" {
					list = append(list, item)
				}
			}
			out[key] = list
		default:
			out[key] = value
		}
	}
	return out, nil
}
