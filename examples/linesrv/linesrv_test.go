package linesrv_test

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"example.com/examples/linesrv"
)

func start(t *testing.T, idle time.Duration) (addr string, stop func()) {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- linesrv.Serve(ctx, ln, idle, strings.ToUpper) }()
	return ln.Addr().String(), func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}
}

func TestEcho(t *testing.T) {
	addr, stop := start(t, time.Second)
	defer stop()

	conns := make([]net.Conn, 3) // several clients at once, one goroutine each
	for i := range conns {
		c, err := dial(t, addr)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		conns[i] = c
	}
	for i, c := range conns {
		if _, err := c.Write([]byte("hello\r\nworld\n")); err != nil {
			t.Fatal(err)
		}
		r := bufio.NewReader(c)
		for _, want := range []string{"HELLO\n", "WORLD\n"} {
			got, err := r.ReadString('\n')
			if err != nil || got != want {
				t.Errorf("client %d: got %q, %v; want %q", i, got, err, want)
			}
		}
	}
}

func TestIdleConnectionsAreClosed(t *testing.T) {
	addr, stop := start(t, 50*time.Millisecond)
	defer stop()
	c, err := dial(t, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, err := c.Read(make([]byte, 1)); err == nil {
		t.Error("the server should have closed the idle connection")
	} else if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
		t.Error("timed out waiting: the server never closed the idle connection")
	}
}

func TestShutdownClosesOpenConnections(t *testing.T) {
	addr, stop := start(t, time.Hour)
	c, err := dial(t, addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	if _, err := c.Write([]byte("ping\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := bufio.NewReader(c).ReadString('\n'); got != "PING\n" {
		t.Fatalf("got %q", got)
	}
	finished := make(chan struct{})
	go func() { stop(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("Serve did not return: an open connection blocked shutdown")
	}
}

func dial(t *testing.T, addr string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(t.Context(), "tcp", addr)
}
