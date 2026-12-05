//go:build unix

package daemon

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

func checkPrivateDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("runtime directory is not a directory: %s", dir)
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Getuid() {
		return fmt.Errorf("runtime directory %s is owned by another user", dir)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("runtime directory %s is not private: %w", dir, err)
		}
	}
	return nil
}

// Dial connects to the daemon at p, starting it with spawn when no daemon
// answers. It waits up to wait for a freshly spawned daemon to listen.
func Dial(ctx context.Context, p Paths, spawn func(Paths) error, wait time.Duration) (net.Conn, error) {
	var d net.Dialer
	if conn, err := d.DialContext(ctx, "unix", p.Socket); err == nil {
		return conn, nil
	}
	if err := spawn(p); err != nil {
		return nil, fmt.Errorf("start shared daemon: %w", err)
	}
	deadline := time.Now().Add(wait)
	delay := 10 * time.Millisecond
	for {
		conn, err := d.DialContext(ctx, "unix", p.Socket)
		if err == nil {
			return conn, nil
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("shared daemon did not listen on %s within %s (log: %s): %w", p.Socket, wait, p.Log, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
		if delay < 200*time.Millisecond {
			delay *= 2
		}
	}
}

// Spawn starts exe with args as a detached daemon whose stderr goes to p.Log.
func Spawn(p Paths, exe string, args []string) error {
	logFile, err := os.OpenFile(p.Log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(exe, args...)
	cmd.Stdin = nil
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	// A new session so the daemon outlives the agent's process group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// Listen takes the daemon lock and listens on p.Socket. It returns
// ErrAlreadyRunning when another daemon owns the lock and answers on the
// socket. The returned release must be called after the listener is closed.
func Listen(p Paths) (net.Listener, func(), error) {
	lock, err := os.OpenFile(p.Lock, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, nil, err
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if conn, derr := net.Dial("unix", p.Socket); derr == nil {
			conn.Close()
			lock.Close()
			return nil, nil, ErrAlreadyRunning
		}
		// The owner is starting up or shutting down; wait for it.
		if time.Now().After(deadline) {
			lock.Close()
			return nil, nil, fmt.Errorf("daemon lock %s held but nothing listens", p.Lock)
		}
		time.Sleep(50 * time.Millisecond)
	}
	release := func() {
		syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
		lock.Close()
	}
	// We hold the lock, so any socket file left behind is stale.
	_ = os.Remove(p.Socket)
	ln, err := net.Listen("unix", p.Socket)
	if err != nil {
		release()
		return nil, nil, err
	}
	return ln, release, nil
}

// Serve accepts connections until ctx ends or no client has been connected
// for idle. handle runs once per connection and owns closing it.
func Serve(ctx context.Context, ln net.Listener, idle time.Duration, handle func(context.Context, net.Conn)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		mu     sync.Mutex
		active int
		timer  = time.AfterFunc(idle, cancel)
		wg     sync.WaitGroup
	)
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			timer.Stop()
			if ctx.Err() != nil {
				// Idle or cancelled: give live clients a moment to finish.
				waitTimeout(&wg, 2*time.Second)
				return nil
			}
			return err
		}
		mu.Lock()
		active++
		timer.Stop()
		mu.Unlock()
		wg.Go(func() {
			handle(ctx, conn)
			mu.Lock()
			active--
			if active == 0 {
				timer.Reset(idle)
			}
			mu.Unlock()
		})
	}
}

func waitTimeout(wg *sync.WaitGroup, d time.Duration) {
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
	}
}

// Pipe copies stdin to conn and conn to stdout until the daemon closes the
// connection. EOF on stdin half-closes the socket so the daemon sees the
// client leave.
func Pipe(ctx context.Context, conn net.Conn, stdin io.Reader, stdout io.Writer) error {
	done := make(chan error, 1)
	go func() {
		io.Copy(conn, stdin)
		if uc, ok := conn.(*net.UnixConn); ok {
			uc.CloseWrite()
		}
	}()
	go func() {
		_, err := io.Copy(stdout, conn)
		done <- err
	}()
	select {
	case err := <-done:
		conn.Close()
		return err
	case <-ctx.Done():
		conn.Close()
		return nil
	}
}

func alive(socket string) bool {
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// Stop asks a listed daemon to shut down.
func Stop(info Info) error {
	if info.PID <= 0 || !alive(info.Socket) {
		return nil
	}
	return syscall.Kill(info.PID, syscall.SIGTERM)
}
