// Command payd runs the payments API.
//
// Day 8 wires everything in-process: an in-memory ledger and payment store,
// a simulated bank and a simulated rules checker. Later days swap these for
// gRPC simulators (Day 9), Postgres (Day 10) and Redis (Day 11).
//
//	go run ./cmd/payd
//	curl -s -H 'Authorization: Bearer payd_sk_test_dev_m42' \
//	  -d '{"amount":10000,"currency":"JPY","source":"tok_ok"}' localhost:8080/v1/payments
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"example.com/payd/internal/httpapi"
	"example.com/payd/internal/ledger"
	"example.com/payd/internal/merchant"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/ratelimit"
	"example.com/payd/internal/risk"
	"example.com/payd/internal/sim"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "payd:", err)
		os.Exit(1)
	}
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:8080", "public API listen address")
	adminAddr := flag.String("admin-addr", "127.0.0.1:9090", "admin listen address (metrics, probes, pprof); keep it on loopback")
	rate := flag.Float64("rate", 50, "per-merchant requests per second")
	burst := flag.Int("burst", 100, "per-merchant burst")
	devKey := flag.String("dev-api-key", "payd_sk_test_dev_m42", "API key for the built-in development merchant m42")
	flag.Parse()

	log := obs.NewLogger(os.Stderr, slog.LevelInfo)
	metrics := obs.NewMetrics()

	merchants := merchant.NewDirectory(merchant.NewMemSource(merchant.Merchant{
		ID: "m42", Name: "Development merchant", APIKeyHash: merchant.HashKey(*devKey),
		WebhookURL: "http://127.0.0.1:9900/webhooks/payd", WebhookSecret: []byte("whsec_dev"), FeeBPS: 300,
	}), 1000, time.Minute)

	svc := &payment.Service{
		Risk: &risk.Engine{
			Checkers:     []risk.Checker{sim.Rules("rules", 5*time.Millisecond)},
			DeclineAt:    80,
			Timeout:      300 * time.Millisecond,
			FailClosedAt: 1_000_000,
		},
		Acquirer: sim.NewAcquirer("a1"),
		Ledger:   ledger.NewMemStore(),
		Payments: payment.NewMemRepository(),
	}

	api := &http.Server{
		Addr: *addr,
		Handler: httpapi.New(httpapi.Config{
			Payments: svc, Merchants: merchants, Limiter: ratelimit.New(*rate, *burst), Metrics: metrics, Logger: log,
		}),
		// Every timeout set: the zero values mean "wait forever", which lets
		// slow clients (Slowloris) hold connections and goroutines open.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	var ready atomic.Bool
	admin := &http.Server{
		Addr:              *adminAddr,
		Handler:           httpapi.Admin(metrics, ready.Load),
		ReadHeaderTimeout: 5 * time.Second,
	}
	if host, _, err := net.SplitHostPort(*adminAddr); err == nil {
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			log.Warn("admin listener is not on loopback: pprof and metrics are exposed", "addr", *adminAddr)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 2)
	for _, srv := range []*http.Server{api, admin} {
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	ready.Store(true)
	log.Info("payd listening", "addr", *addr, "admin", *adminAddr)

	select {
	case <-ctx.Done():
	case err := <-errc:
		return err
	}

	// Day 13 turns this into an ordered shutdown with draining. For now:
	// stop taking traffic, give in-flight requests 10 seconds.
	log.Info("shutting down")
	ready.Store(false)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return errors.Join(api.Shutdown(shutdownCtx), admin.Shutdown(shutdownCtx))
}
