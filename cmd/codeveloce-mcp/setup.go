package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// setupCommand uses each client's own MCP CLI, not direct edits to JSON/TOML.
// The generated command is displayed first; --apply is an explicit opt-in.
func setupCommand(client, binary string) (string, []string, error) {
	return setupCommandOptions(client, []string{binary}, false)
}

// npm's launcher (npm/launcher.js) sets these when it runs the binary.
const (
	npmLauncherEnv = "CODEVELOCE_NPM_LAUNCHER"
	npmPackageEnv  = "CODEVELOCE_NPM_PACKAGE"
)

// serverCommand is the command the client should start, and the path the
// running binary must first be copied to ("" when nothing is copied). A binary
// run through `npx` lives in npx's cache, which npm may delete at any time, and
// starting the server through npx costs one to several seconds per session, so
// that case copies the binary to a stable per-user directory and registers the
// copy. A global npm install registers the package's shim on PATH. Anything
// else registers the running binary.
func serverCommand(executable, goos, home string, getenv func(string) string, lookPath func(string) (string, error)) ([]string, string) {
	launcher := getenv(npmLauncherEnv)
	pkg := getenv(npmPackageEnv)
	if launcher == "" || pkg == "" {
		return []string{executable}, ""
	}
	if !strings.Contains(strings.ReplaceAll(launcher, `\`, "/"), "/_npx/") {
		if shim, err := lookPath(pkg); err == nil {
			return []string{shim}, ""
		}
	}
	target := filepath.Join(stableBinDir(goos, home, getenv), filepath.Base(executable))
	return []string{target}, target
}

// stableBinDir is where setup keeps a copy of a binary that npx started.
func stableBinDir(goos, home string, getenv func(string) string) string {
	switch {
	case goos == "windows" && getenv("LOCALAPPDATA") != "":
		return filepath.Join(getenv("LOCALAPPDATA"), "codeveloce-mcp", "bin")
	case getenv("XDG_DATA_HOME") != "":
		return filepath.Join(getenv("XDG_DATA_HOME"), "codeveloce-mcp", "bin")
	default:
		return filepath.Join(home, ".local", "share", "codeveloce-mcp", "bin")
	}
}

// copyBinary installs src at dst atomically, replacing an older copy.
func copyBinary(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".codeveloce-mcp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

func setupCommandOptions(client string, server []string, autoInstall bool) (string, []string, error) {
	switch client {
	case "claude", "codex":
		args := []string{"mcp", "add"}
		if client == "claude" {
			// The in-agent setup is a one-time user-level registration, not
			// a surprising local-only entry tied to the current repository.
			args = append(args, "--scope", "user")
		}
		args = append(args, "codeveloce", "--")
		args = append(args, server...)
		// Both supported coding agents benefit from unescaped code and
		// compact, human-readable semantic relationships. Avoid changing
		// the client-wide defaults for structured MCP integrations.
		args = append(args, "--result-format", "readable")
		// Sessions on the same workspace share one warm set of language
		// servers instead of each paying the cold project load.
		args = append(args, "--shared")
		if autoInstall {
			args = append(args, "--auto-install-lsp")
		}
		return client, args, nil
	default:
		return "", nil, fmt.Errorf("unsupported client %q: use claude or codex", client)
	}
}

func runSetup(args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: codeveloce-mcp setup claude|codex [--apply] [--auto-install-lsp] [--no-guidance]")
	}
	flags := flag.NewFlagSet("setup", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	apply := flags.Bool("apply", false, "explicitly register the MCP server with the client")
	autoInstall := flags.Bool("auto-install-lsp", false, "allow pinned language server packages to be downloaded when first needed")
	noGuidance := flags.Bool("no-guidance", false, "do not add the codeveloce usage block to the client's global instruction file")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected setup arguments: %v", flags.Args())
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	var copyFrom, copyTo string
	binary, command, err := func() (string, []string, error) {
		bin, err := exec.LookPath(executable)
		if err != nil {
			return "", nil, err
		}
		home, _ := os.UserHomeDir()
		var server []string
		server, copyTo = serverCommand(bin, runtime.GOOS, home, os.Getenv, exec.LookPath)
		copyFrom = bin
		name, argv, err := setupCommandOptions(args[0], server, *autoInstall)
		return name, argv, err
	}()
	if err != nil {
		return err
	}
	fmt.Fprint(out, "Command: ", binary)
	for _, arg := range command {
		fmt.Fprint(out, " ", strconv.Quote(arg))
	}
	fmt.Fprintln(out)
	if copyTo != "" {
		fmt.Fprintf(out, "Binary: started through npx, so it is copied to %s and registered there (upgrade with: npx -y codeveloce-mcp@latest setup ... --apply).\n", copyTo)
	}
	if *autoInstall {
		fmt.Fprintln(out, "Managed LSP mode: the first LSP request may download pinned packages using npx or go; no packages are downloaded by setup itself.")
	}
	guidancePath := ""
	if !*noGuidance {
		if guidancePath, err = guidanceFile(args[0]); err != nil {
			return err
		}
		fmt.Fprintf(out, "Guidance: a marked codeveloce block is added to %s (--no-guidance skips it).\n", guidancePath)
	}
	if !*apply {
		fmt.Fprintln(out, "Preview only; use --apply to register the server.")
		return nil
	}
	if _, err := exec.LookPath(binary); err != nil {
		return fmt.Errorf("%s is not on PATH: %w", binary, err)
	}
	registered := exec.Command(binary, "mcp", "get", "codeveloce").Run() == nil
	// Never silently overwrite a previous registration. An npx-started setup
	// may still refresh its own copy: the registration points at that path,
	// so this is how such an install is upgraded.
	if registered && copyTo == "" {
		return fmt.Errorf("codeveloce is already registered with %s; refusing to overwrite", binary)
	}
	if copyTo != "" {
		if err := copyBinary(copyFrom, copyTo); err != nil {
			return fmt.Errorf("copying the binary to %s failed: %w", copyTo, err)
		}
	}
	if registered {
		fmt.Fprintf(out, "codeveloce is already registered with %s; left the registration unchanged and updated %s.\n", binary, copyTo)
	} else {
		action := exec.Command(binary, command...)
		action.Stdin, action.Stdout, action.Stderr = os.Stdin, out, os.Stderr
		if err := action.Run(); err != nil {
			return fmt.Errorf("%s setup failed: %w", binary, err)
		}
	}
	if guidancePath != "" {
		if err := writeGuidance(guidancePath); err != nil {
			return fmt.Errorf("server registered, but writing guidance to %s failed: %w", guidancePath, err)
		}
		fmt.Fprintf(out, "Guidance written to %s\n", guidancePath)
	}
	return nil
}
