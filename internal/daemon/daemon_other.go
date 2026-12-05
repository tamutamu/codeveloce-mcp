//go:build !unix

package daemon

import (
	"context"
	"io"
	"net"
	"time"
)

func checkPrivateDir(string) error { return ErrUnsupported }

func Dial(context.Context, Paths, func(Paths) error, time.Duration) (net.Conn, error) {
	return nil, ErrUnsupported
}

func Spawn(Paths, string, []string) error { return ErrUnsupported }

func Listen(Paths) (net.Listener, func(), error) { return nil, nil, ErrUnsupported }

func Serve(context.Context, net.Listener, time.Duration, func(context.Context, net.Conn)) error {
	return ErrUnsupported
}

func Pipe(context.Context, net.Conn, io.Reader, io.Writer) error { return ErrUnsupported }

func alive(string) bool { return false }

func Stop(Info) error { return ErrUnsupported }
