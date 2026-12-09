// Command sim runs payd's simulated outside world over gRPC.
//
//	sim risk     -addr 127.0.0.1:7101 -latency 10ms
//	sim acquirer -name a1 -addr 127.0.0.1:7201 -control 127.0.0.1:7291
//
// The acquirer's control endpoint changes its behaviour while it runs:
//
//	curl -X POST 127.0.0.1:7291/failure-rate -d 1     # every call fails
//	curl -X POST 127.0.0.1:7291/latency -d 3s         # slow bank
//	curl 127.0.0.1:7291/stats                          # calls and charges
//
// The simulators are unauthenticated local test doubles: keep them on
// loopback.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	acquirerv1 "example.com/payd/gen/acquirer/v1"
	riskv1 "example.com/payd/gen/risk/v1"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/sim"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: sim risk|acquirer|webhook-sink [flags]")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "risk":
		err = runRisk(os.Args[2:])
	case "acquirer":
		err = runAcquirer(os.Args[2:])
	case "webhook-sink":
		err = runWebhookSink(os.Args[2:])
	default:
		err = fmt.Errorf("unknown simulator %q", os.Args[1])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "sim:", err)
		os.Exit(1)
	}
}

func runRisk(args []string) error {
	fs := flag.NewFlagSet("risk", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:7101", "gRPC listen address")
	latency := fs.Duration("latency", 10*time.Millisecond, "time per check")
	fail := fs.Float64("fail", 0, "fraction of checks that fail with Unavailable")
	_ = fs.Parse(args)

	s := &sim.RiskServer{}
	s.SetLatency(*latency)
	s.SetFailureRate(*fail)
	return serve(*addr, "risk", func(g *grpc.Server) { riskv1.RegisterRiskServiceServer(g, s) }, nil)
}

func runAcquirer(args []string) error {
	fs := flag.NewFlagSet("acquirer", flag.ExitOnError)
	name := fs.String("name", "a1", "bank name")
	addr := fs.String("addr", "127.0.0.1:7201", "gRPC listen address")
	control := fs.String("control", "", "HTTP control address, e.g. 127.0.0.1:7291 (empty disables)")
	latency := fs.Duration("latency", 20*time.Millisecond, "time per call")
	fail := fs.Float64("fail", 0, "fraction of calls that fail with Unavailable")
	_ = fs.Parse(args)

	bank := sim.NewAcquirer(*name)
	bank.SetLatency(*latency)
	bank.SetFailureRate(*fail)
	var ctl http.Handler
	if *control != "" {
		ctl = controlHandler(bank)
	}
	return serve(*addr, "acquirer "+*name, func(g *grpc.Server) {
		acquirerv1.RegisterAcquirerServiceServer(g, &sim.AcquirerServer{Bank: bank})
	}, &controlServer{addr: *control, h: ctl})
}

type controlServer struct {
	addr string
	h    http.Handler
}

func registerTuningRoutes(mux *http.ServeMux, setFail func(float64), setLatency func(time.Duration)) {
	mux.HandleFunc("POST /failure-rate", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 64))
		rate, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		if err != nil || rate < 0 || rate > 1 {
			http.Error(w, "body must be a number between 0 and 1", http.StatusBadRequest)
			return
		}
		setFail(rate)
	})
	mux.HandleFunc("POST /latency", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 64))
		d, err := time.ParseDuration(strings.TrimSpace(string(b)))
		if err != nil || d < 0 {
			http.Error(w, "body must be a duration like 250ms", http.StatusBadRequest)
			return
		}
		setLatency(d)
	})
}

func controlHandler(bank *sim.Acquirer) http.Handler {
	mux := http.NewServeMux()
	registerTuningRoutes(mux, bank.SetFailureRate, bank.SetLatency)
	mux.HandleFunc("GET /stats", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]int{"calls": bank.Calls(), "charges": bank.Charges()})
	})
	return mux
}

func runWebhookSink(args []string) error {
	fs := flag.NewFlagSet("webhook-sink", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:9900", "HTTP listen address")
	secret := fs.String("secret", "whsec_dev", "HMAC webhook secret")
	latency := fs.Duration("latency", 10*time.Millisecond, "simulated handler latency")
	fail := fs.Float64("fail", 0, "fraction of calls returning HTTP 500")
	_ = fs.Parse(args)

	sink := sim.NewWebhookSink([]byte(*secret))
	sink.SetLatency(*latency)
	sink.SetFailureRate(*fail)

	mux := http.NewServeMux()
	mux.Handle("/", sink.Handler())
	registerTuningRoutes(mux, sink.SetFailureRate, sink.SetLatency)

	log := obs.NewLogger(os.Stderr, slog.LevelInfo)
	srv := &http.Server{Addr: *addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	log.Info("sim listening", "sim", "webhook-sink", "addr", *addr)
	select {
	case <-ctx.Done():
	case err := <-errc:
		return err
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func serve(addr, what string, register func(*grpc.Server), ctl *controlServer) error {
	log := obs.NewLogger(os.Stderr, slog.LevelInfo)
	var lc net.ListenConfig
	lis, err := lc.Listen(context.Background(), "tcp", addr)
	if err != nil {
		return err
	}
	srv := grpc.NewServer(grpc.UnaryInterceptor(obs.ServerInterceptor(log)))
	register(srv)
	hs := health.NewServer() // the standard grpc.health.v1 service, for probes
	healthpb.RegisterHealthServer(srv, hs)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 2)
	go func() { errc <- srv.Serve(lis) }()
	var control *http.Server
	if ctl != nil && ctl.addr != "" {
		control = &http.Server{Addr: ctl.addr, Handler: ctl.h, ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := control.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	log.Info("sim listening", "sim", what, "addr", addr)

	select {
	case <-ctx.Done():
	case err := <-errc:
		return err
	}
	hs.Shutdown() // report NOT_SERVING first
	if control != nil {
		_ = control.Close()
	}
	// GracefulStop waits for in-flight RPCs; don't wait forever.
	done := make(chan struct{})
	go func() { srv.GracefulStop(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		srv.Stop()
	}
	return nil
}
