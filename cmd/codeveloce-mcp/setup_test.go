package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestSetupCommandUsesOfficialCLIAndRejectsUnknownClients(t *testing.T) {
	for _, tc := range []struct {
		client   string
		expected []string
	}{
		{"claude", []string{"mcp", "add", "--scope", "user", "codeveloce", "--", "/tmp/codeveloce-mcp", "--result-format", "readable", "--shared"}},
		{"codex", []string{"mcp", "add", "codeveloce", "--", "/tmp/codeveloce-mcp", "--result-format", "readable", "--shared"}},
	} {
		command, args, err := setupCommandOptions(tc.client, []string{"/tmp/codeveloce-mcp"}, false)
		if err != nil || command != tc.client || !reflect.DeepEqual(args, tc.expected) {
			t.Fatalf("%s: command=%s args=%#v err=%v", tc.client, command, args, err)
		}
	}
	if _, _, err := setupCommandOptions("unknown", []string{"/tmp/codeveloce-mcp"}, false); err == nil {
		t.Fatal("unsupported client accepted")
	}
}

func TestSetupCommandManagedModeUsesOneRegistration(t *testing.T) {
	for _, client := range []string{"claude", "codex"} {
		name, args, err := setupCommandOptions(client, []string{"/tmp/codeveloce-mcp"}, true)
		if err != nil || name != client || len(args) != map[string]int{"claude": 11, "codex": 9}[client] || args[len(args)-1] != "--auto-install-lsp" {
			t.Fatalf("client=%s command=%s args=%#v err=%v", client, name, args, err)
		}
	}
}

func TestServerCommandForNpmInstalls(t *testing.T) {
	env := func(launcher string, extra map[string]string) func(string) string {
		return func(key string) string {
			switch key {
			case npmLauncherEnv:
				return launcher
			case npmPackageEnv:
				if launcher != "" {
					return "codeveloce-mcp"
				}
			}
			return extra[key]
		}
	}
	shim := func(name string) (string, error) { return "/usr/local/bin/" + name, nil }
	missing := func(string) (string, error) { return "", errors.New("not found") }
	bin := "/home/u/.npm/_npx/abc/node_modules/codeveloce-mcp-linux-x64/bin/codeveloce-mcp"
	stable := filepath.Join("/home/u", ".local", "share", "codeveloce-mcp", "bin", "codeveloce-mcp")
	for _, tc := range []struct {
		name     string
		launcher string
		extra    map[string]string
		goos     string
		look     func(string) (string, error)
		want     string
		copied   bool
	}{
		{"plain binary", "", nil, "linux", shim, bin, false},
		{"npx cache", "/home/u/.npm/_npx/abc/node_modules/codeveloce-mcp/bin/codeveloce-mcp.js", nil, "linux", shim, stable, true},
		{"npx cache with XDG_DATA_HOME", "/home/u/.npm/_npx/abc/node_modules/codeveloce-mcp/bin/codeveloce-mcp.js", map[string]string{"XDG_DATA_HOME": "/data"}, "linux", shim, filepath.Join("/data", "codeveloce-mcp", "bin", "codeveloce-mcp"), true},
		{"npx cache on windows", `C:\Users\u\AppData\Local\npm-cache\_npx\abc\node_modules\codeveloce-mcp\bin\codeveloce-mcp.js`, map[string]string{"LOCALAPPDATA": "/appdata"}, "windows", shim, filepath.Join("/appdata", "codeveloce-mcp", "bin", "codeveloce-mcp"), true},
		{"global install", "/usr/local/lib/node_modules/codeveloce-mcp/bin/codeveloce-mcp.js", nil, "linux", shim, "/usr/local/bin/codeveloce-mcp", false},
		{"local install without shim", "/repo/node_modules/codeveloce-mcp/bin/codeveloce-mcp.js", nil, "linux", missing, stable, true},
	} {
		got, copyTo := serverCommand(bin, tc.goos, "/home/u", env(tc.launcher, tc.extra), tc.look)
		if !reflect.DeepEqual(got, []string{tc.want}) || (copyTo != "") != tc.copied || (tc.copied && copyTo != tc.want) {
			t.Fatalf("%s: got %v copyTo=%q, want %s copied=%v", tc.name, got, copyTo, tc.want, tc.copied)
		}
	}
}

func TestCopyBinaryReplacesOlderCopy(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	dst := filepath.Join(dir, "a", "b", "codeveloce-mcp")
	for _, body := range []string{"old", "new"} {
		if err := os.WriteFile(src, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := copyBinary(src, dst); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(dst)
	if err != nil || string(got) != "new" {
		t.Fatalf("dst = %q, %v", got, err)
	}
	// Windows has no execute bit.
	if info, _ := os.Stat(dst); runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("dst not executable: %v", info.Mode())
	}
	if entries, _ := os.ReadDir(filepath.Dir(dst)); len(entries) != 1 {
		t.Fatalf("temporary files left: %v", entries)
	}
}
