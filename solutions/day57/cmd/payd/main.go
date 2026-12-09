// Command payd runs the payments API.
//
// With no flags it runs everything in-process (in-memory ledger and
// payment store, a simulated bank and rules checker), exactly as on Day 8.
// Day 9 adds gRPC: point payd at simulator processes instead.
//
//	go run ./cmd/sim risk -addr 127.0.0.1:7101 &
//	go run ./cmd/sim risk -addr 127.0.0.1:7102 &
//	go run ./cmd/sim acquirer -name a1 -addr 127.0.0.1:7201 -control 127.0.0.1:7291 &
//	go run ./cmd/sim acquirer -name a2 -addr 127.0.0.1:7202 -control 127.0.0.1:7292 &
//	go run ./cmd/payd -risk-addrs 127.0.0.1:7101,127.0.0.1:7102 \
//	  -acquirers a1=127.0.0.1:7201,a2=127.0.0.1:7202 -trace
//	curl -s -H 'Authorization: Bearer payd_sk_test_dev_m42' \
//	  -d '{"amount":10000,"currency":"JPY","source":"tok_ok"}' localhost:8080/v1/payments
//
// Day 10 adds Postgres for the ledger and payments (migrations run at
// startup). The URL comes from the environment, not a flag, so the
// password doesn't show up in ps:
//
//	make deps-up
//	PAYD_DATABASE_URL=postgres://payd:payd@127.0.0.1:55432/payd?sslmode=disable go run ./cmd/payd
//
// Day 11 adds Postgres-backed idempotency keys and optional Redis L2 caching
// for merchant lookups via PAYD_REDIS_URL:
//
//	PAYD_REDIS_URL=redis://127.0.0.1:56379/0
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	acquirerv1 "example.com/payd/gen/acquirer/v1"
	riskv1 "example.com/payd/gen/risk/v1"
	"example.com/payd/internal/acquirer"
	"example.com/payd/internal/app"
	"example.com/payd/internal/breaker"
	"example.com/payd/internal/broker"
	"example.com/payd/internal/chaos"
	"example.com/payd/internal/httpapi"
	"example.com/payd/internal/idempotency"
	"example.com/payd/internal/ledger"
	"example.com/payd/internal/memlimit"
	"example.com/payd/internal/merchant"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/outbox"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/pgstore"
	"example.com/payd/internal/ratelimit"
	"example.com/payd/internal/risk"
	"example.com/payd/internal/shed"
	"example.com/payd/internal/sim"
	"example.com/payd/internal/webhook"
	"example.com/payd/migrations"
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
	riskAddrs := flag.String("risk-addrs", "", "comma-separated gRPC risk replicas, hedged (empty: in-process rules)")
	acquirers := flag.String("acquirers", "", "comma-separated name=addr gRPC banks, in failover order (empty: in-process bank)")
	traceOn := flag.Bool("trace", false, "write OpenTelemetry spans to stderr")
	migrate := flag.Bool("migrate", true, "apply database migrations at startup")
	whWorkers := flag.Int("webhook-workers", webhook.DefaultWorkers, "concurrent webhook delivery workers")
	whPerMerchant := flag.Int("webhook-per-merchant", webhook.DefaultMaxPerMerchant, "max concurrent webhook deliveries per merchant")
	readinessGrace := flag.Duration("readiness-grace", 100*time.Millisecond, "wait after flipping /readyz before closing listeners")
	shutdownTimeout := flag.Duration("shutdown-timeout", app.DefaultShutdownTimeout, "graceful shutdown drain timeout")
	replicas := flag.Int("replicas", 1, "payd replicas sharing the rate limit; with Redis down each enforces 1/replicas of it")
	maxInFlight := flag.Int("max-in-flight", 256, "API requests served at once before queueing")
	maxQueue := flag.Int("max-queue", 256, "API requests that may wait for a slot before the rest get 503")
	flag.Parse()
	databaseURL := os.Getenv("PAYD_DATABASE_URL") // empty: in-memory stores
	redisURL := os.Getenv("PAYD_REDIS_URL")       // empty: in-process L1 cache only

	log := obs.NewLogger(os.Stderr, slog.LevelInfo)
	metrics := obs.NewMetrics()

	if limit, applied, err := memlimit.Apply(memlimit.DefaultFraction); err != nil {
		log.Warn("cgroup memory limit check failed", "error", err)
	} else if applied {
		log.Info("cgroup GOMEMLIMIT applied", "bytes", limit)
	}

	if *traceOn {
		shutdownTracing, err := obs.SetupTracing(os.Stderr, "payd")
		if err != nil {
			return err
		}
		defer func() { _ = shutdownTracing(context.Background()) }() // flush spans
	}

	// Every gRPC connection is closed on the way out, after the HTTP
	// servers have stopped using them.
	var conns []io.Closer
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()
	dial := func(target string) (*grpc.ClientConn, error) {
		// grpc.NewClient doesn't connect yet: the first call does, and a
		// dead target shows up as Unavailable on that call. Plaintext is
		// for the loopback simulators only; production uses TLS.
		cc, err := grpc.NewClient(target,
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithUnaryInterceptor(obs.ClientInterceptor(log, 2*time.Second)),
		)
		if err != nil {
			return nil, fmt.Errorf("dial %s: %w", target, err)
		}
		conns = append(conns, cc)
		return cc, nil
	}

	checker, err := riskChecker(*riskAddrs, dial)
	if err != nil {
		return err
	}
	bank, err := acquirerFor(*acquirers, dial, log)
	if err != nil {
		return err
	}
	inj := chaos.New()
	if chaos.Enabled {
		bank = &chaosAcquirer{next: bank, inj: inj}
		log.Warn("chaos injector compiled in and enabled on admin listener")
	}

	var merchantSrc merchant.Source = merchant.NewMemSource(merchant.Merchant{
		ID: "m42", Name: "Development merchant", APIKeyHash: merchant.HashKey(*devKey),
		WebhookURL: "http://127.0.0.1:9900/webhooks/payd", WebhookSecret: []byte("whsec_dev"), FeeBPS: 300,
	})
	var rdb *redis.Client
	if redisURL != "" {
		var err error
		rdb, err = openRedis(redisURL)
		if err != nil {
			return err
		}
		defer func() { _ = rdb.Close() }()
		merchantSrc = merchant.NewRedisSource(rdb, merchantSrc, merchant.RedisConfig{
			TTL:    5 * time.Minute,
			Jitter: time.Minute,
			Logger: log,
		})
		log.Info("redis merchant cache ready")
	}
	merchants := merchant.NewDirectory(merchantSrc, 1000, time.Minute)

	// The rate limit is per merchant across every replica: shared in Redis
	// when there is one, with this replica's share as the fallback.
	var limiter httpapi.RateLimiter = ratelimit.New(*rate, *burst)
	if rdb != nil {
		limiter = &ratelimit.Distributed{
			Remote: ratelimit.NewRedis(rdb, "payd:ratelimit:", *rate, *burst),
			Local:  ratelimit.New(*rate/float64(max(*replicas, 1)), max(*burst/max(*replicas, 1), 1)),
		}
	}

	var (
		ob      outbox.Store      = outbox.NewMemStore()
		whStore webhook.Store     = webhook.NewMemStore()
		idem    idempotency.Store = idempotency.NewMemStore()
	)
	svc := &payment.Service{
		Risk: &risk.Engine{
			Checkers:     []risk.Checker{checker},
			DeclineAt:    80,
			Timeout:      300 * time.Millisecond,
			FailClosedAt: 1_000_000,
		},
		Acquirer: bank,
		Ledger:   ledger.NewMemStore(),
		Payments: payment.NewMemRepository(),
		Outbox:   ob,
	}
	if databaseURL != "" {
		pool, err := openDB(databaseURL, *migrate, log)
		if err != nil {
			return err
		}
		defer pool.Close() // last: after the HTTP servers and workers have drained
		svc.Ledger, svc.Payments = pgstore.NewLedger(pool), pgstore.NewPayments(pool)
		ob = pgstore.NewOutbox(pool)
		svc.Outbox = ob
		svc.Tx = pgstore.NewTransactor(pool)
		whStore = pgstore.NewWebhooks(pool)
		idem = pgstore.NewIdempotency(pool)
	} else {
		svc.Tx = payment.NewMemTransactor(svc.Ledger, svc.Payments, ob)
	}

	brk := broker.New(broker.Config{Partitions: 4, Capacity: 1024})
	relay := outbox.NewRelay(ob, brk, log)
	svc.Notify = relay.Notify
	consumer := brk.Join("webhooks", payment.EventsTopic)
	dispatcher := webhook.NewDispatcher(webhook.DispatcherConfig{
		Store: whStore,
		Merchants: func(ctx context.Context, merchantID string) (merchant.Merchant, error) {
			return merchants.Get(ctx, merchant.ID(merchantID))
		},
		Workers:        *whWorkers,
		MaxPerMerchant: *whPerMerchant,
		Logger:         log,
		OnOutcome: func(outcome string) {
			metrics.Webhooks.WithLabelValues(outcome).Inc()
		},
	})
	enqueuer := &webhook.Enqueuer{Store: whStore, OnEnqueued: dispatcher.Notify, Logger: log}

	api := &http.Server{
		Addr: *addr,
		Handler: httpapi.New(httpapi.Config{
			Payments: svc, Merchants: merchants, Limiter: limiter,
			Shed:        shed.New(*maxInFlight, *maxQueue, 100*time.Millisecond),
			Idempotency: idem, Metrics: metrics, Logger: log,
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
	adminHandler := httpapi.Admin(metrics, ready.Load)
	if chaos.Enabled {
		adminMux := http.NewServeMux()
		adminMux.Handle("/", adminHandler)
		inj.RegisterRoutes(adminMux)
		adminHandler = adminMux
	}
	admin := &http.Server{
		Addr:              *adminAddr,
		Handler:           adminHandler,
		ReadHeaderTimeout: 5 * time.Second,
	}
	if host, _, err := net.SplitHostPort(*adminAddr); err == nil {
		if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
			log.Warn("admin listener is not on loopback: pprof and metrics are exposed", "addr", *adminAddr)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.New(app.Config{
		Ready:           &ready,
		API:             api,
		Admin:           admin,
		Relay:           relay,
		Consumer:        consumer,
		Enqueuer:        enqueuer,
		Dispatcher:      dispatcher,
		Broker:          brk,
		ReadinessGrace:  *readinessGrace,
		ShutdownTimeout: *shutdownTimeout,
		Logger:          log,
	})
	if err != nil {
		return err
	}
	return a.Serve(ctx)
}

// openDB connects the pool and brings the schema up to date. Pool sizing:
// 20 connections per replica, times the replica count, must stay under the
// server's max_connections (100 by default).
func openDB(url string, migrate bool, log *slog.Logger) (*pgxpool.Pool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgstore.Open(ctx, url, pgstore.Config{
		MaxConns:         20,
		MaxConnLifetime:  30 * time.Minute,
		MaxConnIdleTime:  5 * time.Minute,
		StatementTimeout: 5 * time.Second,
		IdleInTxTimeout:  10 * time.Second,
	})
	if err != nil {
		return nil, err
	}
	if migrate {
		applied, err := migrations.Up(ctx, pool)
		if err != nil {
			pool.Close()
			return nil, fmt.Errorf("migrate: %w", err)
		}
		log.Info("database ready", "migrations_applied", applied)
	}
	return pool, nil
}

func openRedis(rawURL string) (*redis.Client, error) {
	opts, err := redis.ParseURL(rawURL)
	if err != nil {
		return nil, errors.New("redis: invalid URL")
	}
	rdb := redis.NewClient(opts)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := rdb.Ping(ctx).Err(); err != nil {
		_ = rdb.Close()
		return nil, fmt.Errorf("redis: ping: %w", err)
	}
	return rdb, nil
}

// riskChecker hedges across the gRPC risk replicas: if the first hasn't
// answered in 50ms, ask the next one too and take whichever answers first.
// Hedging is fine here because a risk check has no side effects.
func riskChecker(addrs string, dial func(string) (*grpc.ClientConn, error)) (risk.Checker, error) {
	if addrs == "" {
		return sim.Rules("rules", 5*time.Millisecond), nil
	}
	var replicas []risk.Checker
	for _, a := range strings.Split(addrs, ",") {
		a = strings.TrimSpace(a)
		if a == "" {
			continue
		}
		cc, err := dial(a)
		if err != nil {
			return nil, err
		}
		replicas = append(replicas, risk.GRPC("risk@"+a, riskv1.NewRiskServiceClient(cc)))
	}
	if len(replicas) == 0 {
		return nil, fmt.Errorf("-risk-addrs %q: no addresses", addrs)
	}
	return risk.Hedged("risk", 50*time.Millisecond, replicas...), nil
}

// acquirerFor builds the bank Router: one breaker per bank (open after 5
// consecutive failures, probe again after 10s), failover in flag order.
// Authorize is never hedged; see acquirer.Router.
func acquirerFor(spec string, dial func(string) (*grpc.ClientConn, error), log *slog.Logger) (payment.Acquirer, error) {
	if spec == "" {
		return sim.NewAcquirer("a1"), nil
	}
	r := &acquirer.Router{
		AttemptTimeout: 800 * time.Millisecond,
		MaxAttempts:    3,
		BaseBackoff:    50 * time.Millisecond,
		MaxBackoff:     500 * time.Millisecond,
	}
	for _, kv := range strings.Split(spec, ",") {
		name, target, ok := strings.Cut(strings.TrimSpace(kv), "=")
		if !ok || name == "" || target == "" {
			return nil, fmt.Errorf("-acquirers: %q is not name=addr", kv)
		}
		cc, err := dial(target)
		if err != nil {
			return nil, err
		}
		br := breaker.New(5, 10*time.Second, func(from, to breaker.State) {
			log.Warn("acquirer breaker", "bank", name, "from", from.String(), "to", to.String())
		})
		r.Banks = append(r.Banks, &acquirer.Bank{
			Name: name, Client: acquirer.NewClient(name, acquirerv1.NewAcquirerServiceClient(cc)), Breaker: br,
		})
	}
	return r, nil
}

type chaosAcquirer struct {
	next payment.Acquirer
	inj  *chaos.Injector
}

func (c *chaosAcquirer) Authorize(ctx context.Context, r payment.AuthRequest) (payment.AuthResult, error) {
	if err := c.inj.Inject(ctx, "acquirer.authorize"); err != nil {
		return payment.AuthResult{}, fmt.Errorf("%w: %w", payment.ErrAcquirerUnavailable, err)
	}
	return c.next.Authorize(ctx, r)
}

func (c *chaosAcquirer) Capture(ctx context.Context, r payment.OpRequest) error {
	if err := c.inj.Inject(ctx, "acquirer.capture"); err != nil {
		return fmt.Errorf("%w: %w", payment.ErrOutcomeUnknown, err)
	}
	return c.next.Capture(ctx, r)
}

func (c *chaosAcquirer) Void(ctx context.Context, r payment.OpRequest) error {
	if err := c.inj.Inject(ctx, "acquirer.void"); err != nil {
		return fmt.Errorf("%w: %w", payment.ErrOutcomeUnknown, err)
	}
	return c.next.Void(ctx, r)
}

func (c *chaosAcquirer) Refund(ctx context.Context, r payment.OpRequest) error {
	if err := c.inj.Inject(ctx, "acquirer.refund"); err != nil {
		return fmt.Errorf("%w: %w", payment.ErrOutcomeUnknown, err)
	}
	return c.next.Refund(ctx, r)
}
