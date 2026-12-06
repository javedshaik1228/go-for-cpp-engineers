// Package linesrv is the smallest useful TCP server: one goroutine per
// connection, a line protocol, and deadlines so idle or slow clients can't
// hold resources forever. The netpoller makes the goroutine-per-connection
// style cheap: a blocked Read parks the goroutine, not an OS thread.
package linesrv

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"
)

// Serve accepts connections on ln until ctx is cancelled, then closes the
// listener and waits for open connections to finish. Each line a client
// sends gets handle(line) back. A connection idle for longer than idle is
// closed.
func Serve(ctx context.Context, ln net.Listener, idle time.Duration, handle func(string) string) error {
	var wg sync.WaitGroup
	defer wg.Wait()

	// Closing the listener is the only way to unblock Accept.
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()

	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil // shut down on purpose
			}
			if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
				continue
			}
			return err
		}
		wg.Go(func() { serveConn(ctx, conn, idle, handle) })
	}
}

func serveConn(ctx context.Context, conn net.Conn, idle time.Duration, handle func(string) string) {
	defer func() { _ = conn.Close() }()
	// Unblock a pending Read when the server shuts down.
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	r := bufio.NewScanner(conn) // io.Reader composition, like wrapping an istream
	r.Buffer(make([]byte, 0, 4096), 64<<10)
	w := bufio.NewWriter(conn)
	for {
		// A deadline is absolute, so it's re-armed before every read.
		if err := conn.SetReadDeadline(time.Now().Add(idle)); err != nil {
			return
		}
		if !r.Scan() {
			return // EOF, idle timeout, line too long, or shutdown
		}
		line := strings.TrimRight(r.Text(), "\r")
		if _, err := w.WriteString(handle(line) + "\n"); err != nil {
			return
		}
		if err := w.Flush(); err != nil {
			return
		}
	}
}
