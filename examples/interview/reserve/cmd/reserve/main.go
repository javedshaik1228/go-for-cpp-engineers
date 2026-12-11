// Command reserve serves the reservation API with the production basics a
// take-home reviewer looks for: flags with defaults, structured logs,
// server timeouts, a sweeper, and graceful shutdown on SIGINT or SIGTERM.
package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"example.com/examples/interview/reserve"
)

func main() {
	if err := run(); err != nil {
		slog.Error("reserve stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	ttl := flag.Duration("ttl", 10*time.Minute, "how long a reservation holds stock")
	flag.Parse()

	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	svc := reserve.New(map[string]int{"tee": 100, "hoodie": 20}, *ttl)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() { // forget ended reservations once they're an hour old
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if n := svc.Sweep(time.Hour); n > 0 {
					log.Info("swept reservations", "count", n)
				}
			}
		}
	}()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           svc.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Info("listening", "addr", *addr)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
