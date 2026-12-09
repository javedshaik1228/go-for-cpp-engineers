// Package app coordinates startup and ordered graceful shutdown for payd:
// flip readiness off -> wait grace period -> shut down public HTTP -> stop
// internal gRPC -> flush outbox relay -> drain broker consumer and webhook
// dispatcher workers -> shut down admin HTTP -> close broker and pools.
package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/grpc"

	"example.com/payd/internal/broker"
	"example.com/payd/internal/lease"
	"example.com/payd/internal/outbox"
	"example.com/payd/internal/webhook"
)

const DefaultShutdownTimeout = 15 * time.Second

// Config wires payd's runtime listeners, workers, and closers into an ordered
// lifecycle runner. Zero fields for optional components are skipped.
type Config struct {
	Ready    *atomic.Bool
	API      *http.Server
	Admin    *http.Server
	GRPC     *grpc.Server
	GRPCAddr string
	Relay    *outbox.Relay
	// RelayLease, when set, runs Relay only while this replica holds the
	// "outbox-relay" lease, so one replica publishes and events leave in
	// commit order. ReplicaID names this replica to the lease store.
	RelayLease      lease.Store
	ReplicaID       string
	RelayLeaseTTL   time.Duration // default 10s
	Consumer        *broker.Consumer
	Enqueuer        *webhook.Enqueuer
	Dispatcher      *webhook.Dispatcher
	Broker          *broker.Broker
	Closers         []io.Closer
	ReadinessGrace  time.Duration
	ShutdownTimeout time.Duration // default 15s
	Logger          *slog.Logger
	OnStep          func(step string) // optional hook observing shutdown order
}

// App binds configured listeners synchronously in New so callers can inspect
// bound addresses before Serve starts serving.
type App struct {
	cfg      Config
	apiLis   net.Listener
	adminLis net.Listener
	grpcLis  net.Listener
}

// New binds any configured HTTP/gRPC listeners and returns an App ready for Serve.
func New(cfg Config) (*App, error) {
	if cfg.ShutdownTimeout <= 0 {
		cfg.ShutdownTimeout = DefaultShutdownTimeout
	}
	a := &App{cfg: cfg}
	var err error
	if cfg.API != nil {
		if a.apiLis, err = listen(cfg.API.Addr); err != nil {
			a.closeListeners()
			return nil, err
		}
	}
	if cfg.Admin != nil {
		if a.adminLis, err = listen(cfg.Admin.Addr); err != nil {
			a.closeListeners()
			return nil, err
		}
	}
	if cfg.GRPC != nil {
		if a.grpcLis, err = listen(cfg.GRPCAddr); err != nil {
			a.closeListeners()
			return nil, err
		}
	}
	return a, nil
}

func listen(addr string) (net.Listener, error) {
	var lc net.ListenConfig
	return lc.Listen(context.Background(), "tcp", addr)
}

func (a *App) closeListeners() {
	for _, l := range []net.Listener{a.apiLis, a.adminLis, a.grpcLis} {
		if l != nil {
			_ = l.Close()
		}
	}
}

// Addr accessors return the bound network addresses (useful with ":0" in tests).
func (a *App) APIAddr() net.Addr   { return listenerAddr(a.apiLis) }
func (a *App) AdminAddr() net.Addr { return listenerAddr(a.adminLis) }
func (a *App) GRPCAddr() net.Addr  { return listenerAddr(a.grpcLis) }

func listenerAddr(l net.Listener) net.Addr {
	if l == nil {
		return nil
	}
	return l.Addr()
}

// Serve runs listeners and background workers until ctx cancels or any server
// returns an unexpected error, then executes ordered graceful shutdown.
func (a *App) Serve(ctx context.Context) error {
	relayCtx, stopRelay := context.WithCancel(context.Background())
	enqCtx, stopEnq := context.WithCancel(context.Background())
	dispCtx, stopDisp := context.WithCancel(context.Background())
	defer stopRelay()
	defer stopEnq()
	defer stopDisp()

	var (
		relayWG sync.WaitGroup
		enqWG   sync.WaitGroup
		dispWG  sync.WaitGroup
	)
	var leading atomic.Bool // this replica holds the relay lease
	if a.cfg.Relay != nil {
		relayWG.Go(func() { a.runRelay(relayCtx, &leading) })
	}
	if a.cfg.Enqueuer != nil && a.cfg.Consumer != nil {
		enqWG.Go(func() {
			if err := a.cfg.Enqueuer.Consume(enqCtx, a.cfg.Consumer); err != nil && a.cfg.Logger != nil {
				a.cfg.Logger.Warn("webhook enqueuer stopped", "error", err)
			}
		})
	}
	if a.cfg.Dispatcher != nil {
		dispWG.Go(func() {
			if err := a.cfg.Dispatcher.Run(dispCtx); err != nil && a.cfg.Logger != nil {
				a.cfg.Logger.Warn("webhook dispatcher stopped", "error", err)
			}
		})
	}

	errc := make(chan error, 3)
	if a.cfg.API != nil {
		go func() {
			if err := a.cfg.API.Serve(a.apiLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	if a.cfg.Admin != nil {
		go func() {
			if err := a.cfg.Admin.Serve(a.adminLis); err != nil && !errors.Is(err, http.ErrServerClosed) {
				errc <- err
			}
		}()
	}
	if a.cfg.GRPC != nil {
		go func() {
			if err := a.cfg.GRPC.Serve(a.grpcLis); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
				errc <- err
			}
		}()
	}

	if a.cfg.Ready != nil {
		a.cfg.Ready.Store(true)
	}
	if a.cfg.Logger != nil {
		a.cfg.Logger.Info("payd listening", "addr", a.APIAddr(), "admin", a.AdminAddr())
	}

	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errc:
	}

	if a.cfg.Logger != nil {
		a.cfg.Logger.Info("shutting down")
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), a.cfg.ShutdownTimeout)
	defer cancel()

	// 1. Stop advertising readiness and wait the propagation grace window.
	a.step("readiness_false")
	if a.cfg.Ready != nil {
		a.cfg.Ready.Store(false)
	}
	if a.cfg.ReadinessGrace > 0 {
		sleepContext(shutdownCtx, a.cfg.ReadinessGrace)
	}

	// 2. Drain public HTTP intake so active requests commit before workers stop.
	var errs []error
	if runErr != nil {
		errs = append(errs, runErr)
	}
	if a.cfg.API != nil {
		a.step("http_shutdown")
		if err := a.cfg.API.Shutdown(shutdownCtx); err != nil {
			errs = append(errs, err)
		}
	}

	// 3. Gracefully stop internal gRPC server, falling back to hard Stop on deadline.
	if a.cfg.GRPC != nil {
		a.step("grpc_graceful_stop")
		stopGRPC(shutdownCtx, a.cfg.GRPC)
	}

	// 4. Flush any newly committed outbox rows, then wait for the enqueuer
	// to drain them from the broker before closing the consumer and dispatcher.
	a.step("drain_workers")
	if a.cfg.Relay != nil {
		if a.cfg.RelayLease == nil || leading.Load() {
			if _, err := a.cfg.Relay.DrainOnce(shutdownCtx); err != nil && shutdownCtx.Err() == nil {
				errs = append(errs, err)
			}
		}
		stopRelay()
		relayWG.Wait()
	}
	if a.cfg.Broker != nil && a.cfg.Consumer != nil {
		_ = a.cfg.Broker.WaitDrained(shutdownCtx, a.cfg.Consumer.Group(), a.cfg.Consumer.Topic())
	}
	if a.cfg.Consumer != nil {
		_ = a.cfg.Consumer.Close()
	}
	stopEnq()
	enqWG.Wait()
	if a.cfg.Dispatcher != nil {
		stopDisp()
		dispWG.Wait()
		if err := a.cfg.Dispatcher.Close(shutdownCtx); err != nil {
			errs = append(errs, err)
		}
	}

	// 5. Close admin HTTP, internal broker, and resource pools last.
	if a.cfg.Admin != nil {
		a.step("admin_shutdown")
		if err := a.cfg.Admin.Shutdown(shutdownCtx); err != nil {
			errs = append(errs, err)
		}
	}
	a.step("close_resources")
	if a.cfg.Broker != nil {
		if err := a.cfg.Broker.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	for _, c := range a.cfg.Closers {
		if c != nil {
			if err := c.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func (a *App) step(name string) {
	if a.cfg.OnStep != nil {
		a.cfg.OnStep(name)
	}
}

func stopGRPC(ctx context.Context, s *grpc.Server) {
	done := make(chan struct{})
	go func() {
		s.GracefulStop()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.Stop()
		<-done
	}
}

func sleepContext(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-ctx.Done():
	}
}

// runRelay runs the outbox relay until ctx is done: always, or with a
// RelayLease only while this replica holds the lease.
func (a *App) runRelay(ctx context.Context, leading *atomic.Bool) {
	if a.cfg.RelayLease == nil {
		if err := a.cfg.Relay.Run(ctx); err != nil && a.cfg.Logger != nil {
			a.cfg.Logger.Warn("outbox relay stopped", "error", err)
		}
		return
	}
	ttl := a.cfg.RelayLeaseTTL
	if ttl <= 0 {
		ttl = 10 * time.Second
	}
	_ = lease.Run(ctx, a.cfg.RelayLease, "outbox-relay", a.cfg.ReplicaID, ttl, func(ctx context.Context, token uint64) {
		leading.Store(true)
		defer leading.Store(false)
		if a.cfg.Logger != nil {
			a.cfg.Logger.Info("leading the outbox relay", "replica", a.cfg.ReplicaID, "token", token)
		}
		if err := a.cfg.Relay.Run(ctx); err != nil && a.cfg.Logger != nil {
			a.cfg.Logger.Warn("outbox relay stopped", "error", err)
		}
	})
}
