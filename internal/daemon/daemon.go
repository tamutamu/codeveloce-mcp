// Package daemon lets several MCP clients share one warm engine.
//
// Every coding-agent session (a new Codex or Claude Code process, a
// subagent, a second worktree window) normally starts its own MCP server and
// therefore its own gopls / tsserver / Pyright, paying the cold project load
// again. In shared mode the stdio process is a thin pipe to a per-workspace
// background daemon that owns the language servers, so only the first session
// waits for a cold start and the daemon exits after an idle period.
package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// ErrUnsupported reports a platform without the socket and lock primitives
// shared mode needs; callers fall back to an in-process server.
var ErrUnsupported = errors.New("shared daemon is not supported on this platform")

// ErrAlreadyRunning means another daemon already serves the socket.
var ErrAlreadyRunning = errors.New("shared daemon already running")

// Paths locates one daemon's socket, lock and log files.
type Paths struct {
	Socket string
	Lock   string
	Log    string
	Info   string
}

// Info describes a running daemon for `shared status` and `shared stop`.
type Info struct {
	PID       int       `json:"pid"`
	Workspace string    `json:"workspace"`
	Version   string    `json:"version"`
	Format    string    `json:"result_format"`
	Binary    string    `json:"binary"`
	Started   time.Time `json:"started"`
	Socket    string    `json:"socket"`
	Log       string    `json:"log"`
	// AutoInstall: the daemon may download pinned language servers.
	AutoInstall bool `json:"auto_install_lsp"`
}

// WriteInfo records the running daemon; RemoveInfo deletes the record.
func WriteInfo(p Paths, info Info) error {
	data, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p.Info, data, 0o600)
}

func RemoveInfo(p Paths) { _ = os.Remove(p.Info) }

// List returns the daemons whose socket still answers. Records of daemons
// that died without cleaning up are removed.
func List() ([]Info, error) {
	dir, err := runtimeDir()
	if err != nil {
		return nil, err
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		var info Info
		if json.Unmarshal(data, &info) != nil || info.Socket == "" {
			continue
		}
		if !alive(info.Socket) {
			_ = os.Remove(f)
			continue
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Workspace < out[j].Workspace })
	return out, nil
}

// Key hashes everything that must match for two clients to share a daemon:
// the binary identity and the server settings. A rebuilt binary or a
// different flag set gets its own daemon; stale ones exit when idle.
func Key(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:20]
}

// BinaryIdentity is the executable path plus size and mtime, so that a
// rebuilt binary at the same path does not reuse an old daemon.
func BinaryIdentity() string {
	exe, err := os.Executable()
	if err != nil {
		return "unknown"
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	fi, err := os.Stat(exe)
	if err != nil {
		return exe
	}
	return fmt.Sprintf("%s|%d|%d", exe, fi.Size(), fi.ModTime().UnixNano())
}

// PathsFor returns the files for key inside the per-user runtime directory.
func PathsFor(key string) (Paths, error) {
	dir, err := runtimeDir()
	if err != nil {
		return Paths{}, err
	}
	base := filepath.Join(dir, key)
	return Paths{Socket: base + ".sock", Lock: base + ".lock", Log: base + ".log", Info: base + ".json"}, nil
}

func runtimeDir() (string, error) {
	var dir string
	if d := os.Getenv("CODEVELOCE_RUNTIME_DIR"); d != "" {
		dir = d
	} else if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		dir = filepath.Join(d, "codeveloce-mcp")
	} else {
		dir = filepath.Join(os.TempDir(), fmt.Sprintf("codeveloce-mcp-%d", os.Getuid()))
	}
	// Unix socket paths are limited to ~104 bytes; a key is 20 characters.
	if len(dir) > 80 {
		// A long XDG_RUNTIME_DIR or TMPDIR made `call` fail and every
		// session run unshared; /tmp is short on every Unix.
		short := fmt.Sprintf("/tmp/codeveloce-mcp-%d", os.Getuid())
		if os.Getenv("CODEVELOCE_RUNTIME_DIR") != "" || len(short) > 80 {
			return "", fmt.Errorf("runtime directory path too long for a unix socket: %s", dir)
		}
		dir = short
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := checkPrivateDir(dir); err != nil {
		return "", err
	}
	return dir, nil
}
