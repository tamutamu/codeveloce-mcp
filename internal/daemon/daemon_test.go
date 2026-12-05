//go:build unix

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testPaths(t *testing.T) Paths {
	t.Helper()
	dir, err := os.MkdirTemp("", "sl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("CODEVELOCE_RUNTIME_DIR", dir)
	p, err := PathsFor(Key("test", t.Name()))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func echo(_ context.Context, conn net.Conn) {
	defer conn.Close()
	io.Copy(conn, conn)
}

func TestKeyChangesWithAnyPart(t *testing.T) {
	k := Key("a", "b")
	if k == Key("ab") || k == Key("a", "c") {
		t.Fatal("key collision")
	}
	if k != Key("a", "b") {
		t.Fatal("key not stable")
	}
}

func TestRuntimeDirIsPrivate(t *testing.T) {
	p := testPaths(t)
	fi, err := os.Stat(filepath.Dir(p.Socket))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("runtime dir mode %v", fi.Mode().Perm())
	}
}

func TestDialSpawnsOnceAndClientsShareTheDaemon(t *testing.T) {
	p := testPaths(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	spawns := 0
	served := make(chan error, 1)
	spawn := func(p Paths) error {
		spawns++
		ln, release, err := Listen(p)
		if err != nil {
			return err
		}
		go func() {
			defer release()
			served <- Serve(ctx, ln, time.Minute, echo)
		}()
		return nil
	}
	for range 3 {
		conn, err := Dial(ctx, p, spawn, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		if err := Pipe(ctx, conn, strings.NewReader("ping\n"), &out); err != nil {
			t.Fatal(err)
		}
		if out.String() != "ping\n" {
			t.Fatalf("echo = %q", out.String())
		}
	}
	if spawns != 1 {
		t.Fatalf("spawned %d daemons, want 1", spawns)
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

func TestSecondDaemonDefersToRunningOne(t *testing.T) {
	p := testPaths(t)
	ln, release, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	go Serve(t.Context(), ln, time.Minute, echo)
	if _, _, err := Listen(p); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("second Listen err = %v, want ErrAlreadyRunning", err)
	}
}

func TestStaleSocketIsReplaced(t *testing.T) {
	p := testPaths(t)
	if err := os.WriteFile(p.Socket, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ln, release, err := Listen(p)
	if err != nil {
		t.Fatalf("Listen over stale socket: %v", err)
	}
	ln.Close()
	release()
}

func TestServeStopsWhenIdle(t *testing.T) {
	p := testPaths(t)
	ln, release, err := Listen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	done := make(chan error, 1)
	go func() { done <- Serve(context.Background(), ln, 200*time.Millisecond, echo) }()

	// A connected client keeps the daemon alive past the idle period.
	conn, err := net.Dial("unix", p.Socket)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(400 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("daemon stopped while a client was connected")
	default:
	}
	conn.Write([]byte("x\n"))
	if line, _ := bufio.NewReader(conn).ReadString('\n'); line != "x\n" {
		t.Fatalf("echo = %q", line)
	}
	conn.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("daemon did not stop after the last client left")
	}
	if _, err := os.Stat(p.Socket); !os.IsNotExist(err) {
		t.Fatalf("socket left behind: %v", err)
	}
}
