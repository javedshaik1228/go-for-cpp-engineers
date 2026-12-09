package app_test

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/goleak"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"example.com/payd/internal/app"
	"example.com/payd/internal/broker"
	"example.com/payd/internal/httpapi"
	"example.com/payd/internal/idempotency"
	"example.com/payd/internal/ledger"
	"example.com/payd/internal/merchant"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/outbox"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/ratelimit"
	"example.com/payd/internal/risk"
	"example.com/payd/internal/sim"
	"example.com/payd/internal/webhook"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type appAcquirer struct {
	entered chan struct{}
	release chan struct{}
}

func (a *appAcquirer) Authorize(_ context.Context, r payment.AuthRequest) (payment.AuthResult, error) {
	if a.entered != nil {
		close(a.entered)
		<-a.release
	}
	return payment.AuthResult{Approved: true, Acquirer: "a1", Reference: "ref_" + r.PaymentID}, nil
}
func (*appAcquirer) Capture(context.Context, payment.OpRequest) error { return nil }
func (*appAcquirer) Void(context.Context, payment.OpRequest) error    { return nil }
func (*appAcquirer) Refund(context.Context, payment.OpRequest) error  { return nil }

func getStatus(ctx context.Context, client *http.Client, url string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

type closeRecorder struct{ closed atomic.Bool }

func (c *closeRecorder) Close() error { c.closed.Store(true); return nil }

func TestOrderedShutdownDrainsInFlightPaymentAndWebhook(t *testing.T) {
	secret := []byte("whsec_shutdown")
	sink := sim.NewWebhookSink(secret)
	sink.SetLatency(30 * time.Millisecond)
	sinkSrv := httptest.NewServer(sink.Handler())
	defer sinkSrv.Close()
	whClient := sinkSrv.Client()
	t.Cleanup(whClient.CloseIdleConnections)

	devKey := "payd_sk_test_app"
	src := merchant.NewMemSource(merchant.Merchant{
		ID: "m42", Name: "Test", APIKeyHash: merchant.HashKey(devKey),
		WebhookURL: sinkSrv.URL + "/webhooks/payd", WebhookSecret: secret, FeeBPS: 300,
	})
	merchants := merchant.NewDirectory(src, 64, time.Minute)
	ob := outbox.NewMemStore()
	whStore := webhook.NewMemStore()
	led := ledger.NewMemStore()
	repo := payment.NewMemRepository()

	entered := make(chan struct{})
	release := make(chan struct{})
	svc := &payment.Service{
		Risk:     &risk.Engine{Checkers: []risk.Checker{sim.Rules("r", 0)}, DeclineAt: 80, Timeout: time.Second, FailClosedAt: 100},
		Acquirer: &appAcquirer{entered: entered, release: release},
		Ledger:   led,
		Payments: repo,
		Outbox:   ob,
		Tx:       payment.NewMemTransactor(led, repo, ob),
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	metrics := obs.NewMetrics()
	brk := broker.New(broker.Config{Partitions: 4, Capacity: 64, AckTimeout: -1})
	relay := outbox.NewRelay(ob, brk, log)
	svc.Notify = relay.Notify
	consumer := brk.Join("webhooks", payment.EventsTopic)
	dispatcher := webhook.NewDispatcher(webhook.DispatcherConfig{
		Store: whStore,
		Merchants: func(ctx context.Context, id string) (merchant.Merchant, error) {
			return merchants.Get(ctx, merchant.ID(id))
		},
		Client:       whClient,
		Workers:      2,
		PollInterval: 10 * time.Millisecond,
	})
	enqueuer := &webhook.Enqueuer{Store: whStore, OnEnqueued: dispatcher.Notify, Logger: log}

	var ready atomic.Bool
	grpcSrv := grpc.NewServer()
	healthpb.RegisterHealthServer(grpcSrv, health.NewServer())
	closer := &closeRecorder{}

	var mu sync.Mutex
	var steps []string
	var readyDuringHTTPDrain atomic.Bool

	a, err := app.New(app.Config{
		Ready: &ready,
		API: &http.Server{
			Addr: "127.0.0.1:0",
			Handler: httpapi.New(httpapi.Config{
				Payments: svc, Merchants: merchants, Limiter: ratelimit.New(100, 100),
				Idempotency: idempotency.NewMemStore(), Metrics: metrics, Logger: log,
			}),
			ReadHeaderTimeout: 5 * time.Second,
		},
		Admin: &http.Server{
			Addr:              "127.0.0.1:0",
			Handler:           httpapi.Admin(metrics, ready.Load),
			ReadHeaderTimeout: 5 * time.Second,
		},
		GRPC:            grpcSrv,
		GRPCAddr:        "127.0.0.1:0",
		Relay:           relay,
		Consumer:        consumer,
		Enqueuer:        enqueuer,
		Dispatcher:      dispatcher,
		Broker:          brk,
		Closers:         []io.Closer{closer},
		ShutdownTimeout: 5 * time.Second,
		Logger:          log,
		OnStep: func(s string) {
			mu.Lock()
			steps = append(steps, s)
			mu.Unlock()
			if s == "http_shutdown" {
				readyDuringHTTPDrain.Store(ready.Load())
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	serveErr := make(chan error, 1)
	go func() { serveErr <- a.Serve(ctx) }()

	httpClient := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(httpClient.CloseIdleConnections)

	// Wait until admin reports /readyz 200.
	adminBase := "http://" + a.AdminAddr().String()
	apiBase := "http://" + a.APIAddr().String()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if code, err := getStatus(t.Context(), httpClient, adminBase+"/readyz"); err == nil && code == http.StatusOK {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Smoke-check gRPC listener before shutdown.
	cc, err := grpc.NewClient(a.GRPCAddr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := healthpb.NewHealthClient(cc).Check(t.Context(), &healthpb.HealthCheckRequest{}); err != nil {
		_ = cc.Close()
		t.Fatal(err)
	}
	_ = cc.Close()

	// Start an in-flight payment request, pause inside Acquirer.Authorize,
	// trigger shutdown, verify /readyz flipped to 503, then release the request.
	payStatus := make(chan int, 1)
	payErr := make(chan error, 1)
	go func() {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, apiBase+"/v1/payments",
			bytes.NewReader([]byte(`{"amount":5000,"currency":"USD","source":"tok_ok"}`)))
		if err != nil {
			payErr <- err
			return
		}
		req.Header.Set("Authorization", "Bearer "+devKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", "k_shutdown")
		resp, err := httpClient.Do(req)
		if err != nil {
			payErr <- err
			return
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		payStatus <- resp.StatusCode
	}()

	<-entered
	cancel() // simulate SIGTERM while payment RPC is active

	// /readyz should turn 503 while HTTP shutdown is still draining.
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		if code, err := getStatus(t.Context(), httpClient, adminBase+"/readyz"); err == nil && code == http.StatusServiceUnavailable {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)

	select {
	case err := <-payErr:
		t.Fatalf("in-flight payment error: %v", err)
	case code := <-payStatus:
		if code != http.StatusCreated {
			t.Fatalf("in-flight payment status = %d, want 201", code)
		}
	}
	if err := <-serveErr; err != nil {
		t.Fatalf("Serve error = %v", err)
	}

	wantSteps := []string{
		"readiness_false",
		"http_shutdown",
		"grpc_graceful_stop",
		"drain_workers",
		"admin_shutdown",
		"close_resources",
	}
	mu.Lock()
	gotSteps := slices.Clone(steps)
	mu.Unlock()
	if !slices.Equal(gotSteps, wantSteps) {
		t.Errorf("shutdown order = %v, want %v", gotSteps, wantSteps)
	}
	if readyDuringHTTPDrain.Load() {
		t.Error("ready was still true when http_shutdown began")
	}
	if !closer.closed.Load() {
		t.Error("resource closer was not invoked during shutdown")
	}
	// Because ordered shutdown flushed relay -> broker -> enqueuer -> dispatcher
	// after HTTP finished, both payment.authorized and payment.captured arrived.
	if got := sink.Accepted(); got != 2 {
		t.Errorf("webhook sink received %d events before shutdown returned, want 2", got)
	}
	deliveries, err := whStore.List(context.Background(), "m42")
	if err != nil || len(deliveries) != 2 {
		t.Fatalf("stored deliveries = (%d, %v), want 2", len(deliveries), err)
	}
	for _, d := range deliveries {
		if d.Status != webhook.StatusDelivered {
			t.Errorf("delivery %s status = %s, want delivered", d.EventType, d.Status)
		}
	}
}

func TestShutdownHardDeadlineStopsHungDispatcher(t *testing.T) {
	started := make(chan struct{})
	stopSrv := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-stopSrv:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(stopSrv) // unblock hung handler so srv.Close() returns promptly
	whClient := srv.Client()
	t.Cleanup(whClient.CloseIdleConnections)

	whStore := webhook.NewMemStore()
	if _, err := whStore.Enqueue(t.Context(), webhook.Delivery{
		ID: "whd_stuck", EventID: "evt_stuck", MerchantID: "m1", EventType: "payment.captured", Payload: []byte(`{}`),
	}); err != nil {
		t.Fatal(err)
	}
	d := webhook.NewDispatcher(webhook.DispatcherConfig{
		Store: whStore,
		Merchants: func(context.Context, string) (merchant.Merchant, error) {
			return merchant.Merchant{ID: "m1", WebhookURL: srv.URL, WebhookSecret: []byte("s")}, nil
		},
		Client:         whClient,
		Workers:        1,
		RequestTimeout: 5 * time.Second,
		PollInterval:   5 * time.Millisecond,
	})

	a, err := app.New(app.Config{
		Admin:           &http.Server{Addr: "127.0.0.1:0", Handler: http.NewServeMux(), ReadHeaderTimeout: time.Second},
		Dispatcher:      d,
		ShutdownTimeout: 40 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Serve(ctx) }()

	<-started
	cancel()
	select {
	case err := <-done:
		_ = err
	case <-time.After(2 * time.Second):
		t.Fatal("App.Serve hung past ShutdownTimeout")
	}

	// Check dial fails now that admin listener stopped.
	_, dialErr := (&net.Dialer{Timeout: 50 * time.Millisecond}).DialContext(t.Context(), "tcp", a.AdminAddr().String())
	if dialErr == nil {
		t.Error("expected admin listener to be closed after Serve returned")
	}
}
