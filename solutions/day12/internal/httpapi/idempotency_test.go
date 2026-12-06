package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	acquirerv1 "example.com/payd/gen/acquirer/v1"
	"example.com/payd/internal/acquirer"
	"example.com/payd/internal/breaker"
	"example.com/payd/internal/httpapi"
	"example.com/payd/internal/idempotency"
	"example.com/payd/internal/ledger"
	"example.com/payd/internal/merchant"
	"example.com/payd/internal/money"
	"example.com/payd/internal/obs"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/ratelimit"
	"example.com/payd/internal/risk"
	"example.com/payd/internal/sim"
)

func TestIdempotencyRequiredReplayAndMismatch(t *testing.T) {
	e := newEnv(t, nil)

	missing := e.do(t, "POST", "/v1/payments", key42, `{"amount":10000,"currency":"JPY","source":"tok_ok"}`, "Idempotency-Key", "")
	if missing.code != http.StatusBadRequest {
		t.Fatalf("missing key = %d %s, want 400", missing.code, missing.raw)
	}

	body := `{"amount":10000,"currency":"JPY","source":"tok_ok"}`
	first := e.do(t, "POST", "/v1/payments", key42, body, "Idempotency-Key", "k-pay-1")
	if first.code != http.StatusCreated {
		t.Fatalf("first = %d %s", first.code, first.raw)
	}
	replay := e.do(t, "POST", "/v1/payments", key42, body, "Idempotency-Key", "k-pay-1")
	if replay.code != http.StatusCreated || replay.raw != first.raw || replay.header.Get("Location") != first.header.Get("Location") {
		t.Errorf("replay = (%d, %q, loc=%q), want (%d, %q, loc=%q)",
			replay.code, replay.raw, replay.header.Get("Location"),
			first.code, first.raw, first.header.Get("Location"))
	}
	if e.bank.Charges() != 1 {
		t.Errorf("bank charges = %d, want 1", e.bank.Charges())
	}

	mismatch := e.do(t, "POST", "/v1/payments", key42, `{"amount":20000,"currency":"JPY","source":"tok_ok"}`, "Idempotency-Key", "k-pay-1")
	if mismatch.code != http.StatusUnprocessableEntity || mismatch.str("type") != "https://payd.example/problems/idempotency-mismatch" {
		t.Errorf("mismatch = %d %s", mismatch.code, mismatch.raw)
	}
}

type blockingAcquirer struct {
	payment.Acquirer
	started chan struct{}
	release chan struct{}
}

func (b *blockingAcquirer) Authorize(ctx context.Context, r payment.AuthRequest) (payment.AuthResult, error) {
	close(b.started)
	<-b.release
	return b.Acquirer.Authorize(ctx, r)
}

func TestIdempotencyInFlightReturns409(t *testing.T) {
	bank := &blockingAcquirer{
		Acquirer: sim.NewAcquirer("a1"),
		started:  make(chan struct{}),
		release:  make(chan struct{}),
	}
	dir := merchant.NewDirectory(merchant.NewMemSource(
		merchant.Merchant{ID: "m42", Name: "Shop 42", APIKeyHash: merchant.HashKey(key42), FeeBPS: 300},
	), 100, time.Minute)
	svc := &payment.Service{
		Risk:     &risk.Engine{Checkers: []risk.Checker{sim.Rules("rules", 0)}, DeclineAt: 80, Timeout: time.Second},
		Acquirer: bank,
		Ledger:   ledger.NewMemStore(),
		Payments: payment.NewMemRepository(),
	}
	e := &env{
		h: httpapi.New(httpapi.Config{
			Payments: svc, Merchants: dir, Limiter: ratelimit.New(1000, 1000),
			Idempotency: idempotency.NewMemStore(), Metrics: obs.NewMetrics(),
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		}),
	}

	var wg sync.WaitGroup
	var first response
	wg.Go(func() {
		first = e.do(t, "POST", "/v1/payments", key42, `{"amount":500,"currency":"JPY","source":"tok_ok"}`, "Idempotency-Key", "k-fly")
	})

	<-bank.started
	dup := e.do(t, "POST", "/v1/payments", key42, `{"amount":500,"currency":"JPY","source":"tok_ok"}`, "Idempotency-Key", "k-fly")
	close(bank.release)
	wg.Wait()

	if dup.code != http.StatusConflict || dup.str("type") != "https://payd.example/problems/idempotency-in-flight" {
		t.Errorf("concurrent duplicate = %d %s, want 409 idempotency-in-flight", dup.code, dup.raw)
	}
	if first.code != http.StatusCreated {
		t.Errorf("first = %d %s", first.code, first.raw)
	}
}

func startGRPCBank(t *testing.T, name string) (*sim.Acquirer, *acquirer.Bank) {
	t.Helper()
	bank := sim.NewAcquirer(name)
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	acquirerv1.RegisterAcquirerServiceServer(srv, &sim.AcquirerServer{Bank: bank})
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///"+name,
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
		srv.Stop()
	})
	return bank, &acquirer.Bank{
		Name:    name,
		Client:  acquirer.NewClient(name, acquirerv1.NewAcquirerServiceClient(conn)),
		Breaker: breaker.New(5, time.Minute, nil),
	}
}

// A timeout after a1 charged returns 504, keeping a1 pinned in the recovery
// point. The retry uses the same key and pins AuthRequest.Acquirer = "a1",
// so even if a1 was slow once, the retry never fails over to a2.
func TestRetryAfterUnknownOutcomePinsAcquirer(t *testing.T) {
	a1, b1 := startGRPCBank(t, "a1")
	a2, b2 := startGRPCBank(t, "a2")
	a1.SlowResponses(1, 500*time.Millisecond) // longer than AttemptTimeout

	router := &acquirer.Router{
		Banks:          []*acquirer.Bank{b1, b2},
		AttemptTimeout: 50 * time.Millisecond,
		MaxAttempts:    1, // return 504 on first timeout so the client retries
	}
	dir := merchant.NewDirectory(merchant.NewMemSource(
		merchant.Merchant{ID: "m42", Name: "Shop 42", APIKeyHash: merchant.HashKey(key42), FeeBPS: 300},
	), 100, time.Minute)
	repo := payment.NewMemRepository()
	idem := idempotency.NewMemStore()
	svc := &payment.Service{
		Risk:     &risk.Engine{Checkers: []risk.Checker{sim.Rules("rules", 0)}, DeclineAt: 80, Timeout: time.Second},
		Acquirer: router,
		Ledger:   ledger.NewMemStore(),
		Payments: repo,
	}
	e := &env{
		h: httpapi.New(httpapi.Config{
			Payments: svc, Merchants: dir, Limiter: ratelimit.New(1000, 1000),
			Idempotency: idem, Metrics: obs.NewMetrics(),
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		}),
	}

	body := `{"amount":10000,"currency":"JPY","source":"tok_ok"}`
	first := e.do(t, "POST", "/v1/payments", key42, body, "Idempotency-Key", "k-pin")
	if first.code != http.StatusGatewayTimeout {
		t.Fatalf("first attempt = %d %s, want 504", first.code, first.raw)
	}

	// Simulate a1 turning unavailable to new traffic via a circuit breaker on
	// another path? Here a1 is healthy now, and a1's recovery point pins a1.
	retry := e.do(t, "POST", "/v1/payments", key42, body, "Idempotency-Key", "k-pin")
	if retry.code != http.StatusCreated || retry.str("acquirer") != "a1" {
		t.Fatalf("retry = %d %s, want 201 on a1", retry.code, retry.raw)
	}
	if a1.Charges() != 1 || a2.Calls() != 0 {
		t.Errorf("a1 charges=%d, a2 calls=%d; want 1 and 0", a1.Charges(), a2.Calls())
	}

	// Only one Payment row was created across both attempts.
	b := e.do(t, "GET", "/v1/balance", key42, "")
	if bs, _ := b.body["balances"].([]any); len(bs) != 1 || bs[0].(map[string]any)["amount"] != float64(9700) {
		t.Errorf("balance = %s, want JPY 9700", b.raw)
	}
}

// Crash recovery: a worker creates the payment and records "authorizing" on
// a1, then dies before responding. After the lock expires, a retry resumes the
// same payment ID on a1 with zero duplicate charges.
func TestCrashRecoveryResumesAfterLockExpiry(t *testing.T) {
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	a1, b1 := startGRPCBank(t, "a1")
	a2, b2 := startGRPCBank(t, "a2")
	router := &acquirer.Router{Banks: []*acquirer.Bank{b1, b2}, AttemptTimeout: time.Second, MaxAttempts: 1}
	dir := merchant.NewDirectory(merchant.NewMemSource(
		merchant.Merchant{ID: "m42", Name: "Shop 42", APIKeyHash: merchant.HashKey(key42), FeeBPS: 300},
	), 100, time.Minute)
	repo := payment.NewMemRepository()
	idem := idempotency.NewMemStore(idempotency.Config{LockTimeout: 30 * time.Second, Now: clock})
	svc := &payment.Service{
		Risk:     &risk.Engine{Checkers: []risk.Checker{sim.Rules("rules", 0)}, DeclineAt: 80, Timeout: time.Second},
		Acquirer: router,
		Ledger:   ledger.NewMemStore(),
		Payments: repo,
	}
	e := &env{
		h: httpapi.New(httpapi.Config{
			Payments: svc, Merchants: dir, Limiter: ratelimit.New(1000, 1000),
			Idempotency: idem, Metrics: obs.NewMetrics(),
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		}),
	}

	body := `{"amount":5000,"currency":"JPY","source":"tok_ok"}`
	ctx := t.Context()
	// Simulate an interrupted worker that crashed right after a1 charged,
	// leaving the payment "created" and the idempotency record locked at "authorizing".
	p, err := payment.New("pay_crashed_1", "m42", money.New(5000, money.JPY), now)
	if err != nil {
		t.Fatal(err)
	}
	p.Source = sim.TokenOK
	if err := repo.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	if _, err := a1.Authorize(ctx, payment.AuthRequest{
		IdempotencyKey: "k-crash:authorize", PaymentID: p.ID, MerchantID: "m42", Amount: p.Amount, Source: sim.TokenOK,
	}); err != nil {
		t.Fatal(err)
	}
	fp := idempotency.Fingerprint("POST", "/v1/payments", []byte(body))
	if _, _, err := idem.Acquire(ctx, "m42", "k-crash", fp); err != nil {
		t.Fatal(err)
	}
	if err := idem.Checkpoint(ctx, "m42", "k-crash", idempotency.PointAuthorizing, p.ID, "a1"); err != nil {
		t.Fatal(err)
	}

	// Before lock expiry: 409 in-flight.
	early := e.do(t, "POST", "/v1/payments", key42, body, "Idempotency-Key", "k-crash")
	if early.code != http.StatusConflict {
		t.Fatalf("before lock expiry = %d %s, want 409", early.code, early.raw)
	}

	// After lock expiry: resumes pay_crashed_1 on a1 and finishes capture.
	now = now.Add(31 * time.Second)
	resumed := e.do(t, "POST", "/v1/payments", key42, body, "Idempotency-Key", "k-crash")
	if resumed.code != http.StatusCreated || resumed.str("id") != "pay_crashed_1" || resumed.str("status") != "captured" {
		t.Fatalf("resumed = %d %s, want 201 captured pay_crashed_1", resumed.code, resumed.raw)
	}
	if a1.Charges() != 1 || a2.Calls() != 0 {
		t.Errorf("a1 charges=%d, a2 calls=%d; want 1 and 0", a1.Charges(), a2.Calls())
	}
}
