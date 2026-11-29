package acquirer_test

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	acquirerv1 "example.com/payd/gen/acquirer/v1"
	"example.com/payd/internal/acquirer"
	"example.com/payd/internal/breaker"
	"example.com/payd/internal/money"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/sim"
)

// startBank serves a simulated bank over an in-memory gRPC connection
// (bufconn): the real gRPC stack, no ports.
func startBank(t *testing.T, name string) (*sim.Acquirer, *acquirer.Bank) {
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
		Breaker: breaker.New(3, time.Minute, nil),
	}
}

func router(banks ...*acquirer.Bank) *acquirer.Router {
	return &acquirer.Router{
		Banks: banks, AttemptTimeout: 200 * time.Millisecond, MaxAttempts: 3,
		BaseBackoff: 5 * time.Millisecond, MaxBackoff: 50 * time.Millisecond,
	}
}

func auth(key string) payment.AuthRequest {
	return payment.AuthRequest{IdempotencyKey: key, PaymentID: "pay_" + key, MerchantID: "m42", Amount: money.New(10000, money.JPY), Source: sim.TokenOK}
}

func TestAuthorizeUsesFirstHealthyBank(t *testing.T) {
	a1, b1 := startBank(t, "a1")
	a2, b2 := startBank(t, "a2")
	res, err := router(b1, b2).Authorize(t.Context(), auth("k1"))
	if err != nil || !res.Approved || res.Acquirer != "a1" || res.Reference == "" {
		t.Fatalf("Authorize = %+v, %v", res, err)
	}
	if a1.Charges() != 1 || a2.Calls() != 0 {
		t.Errorf("a1 charges %d, a2 calls %d", a1.Charges(), a2.Calls())
	}
}

func TestFailoverAndBreaker(t *testing.T) {
	a1, b1 := startBank(t, "a1")
	a2, b2 := startBank(t, "a2")
	a1.SetFailureRate(1) // every call to a1 fails before doing anything
	r := router(b1, b2)

	for i := range 5 {
		res, err := r.Authorize(t.Context(), auth("k"+string(rune('a'+i))))
		if err != nil || res.Acquirer != "a2" {
			t.Fatalf("payment %d: %+v, %v; want failover to a2", i, res, err)
		}
	}
	// a1's breaker opened after 3 failures, so payments 4 and 5 never
	// called it.
	if b1.Breaker.State() != breaker.Open || a1.Calls() != 3 {
		t.Errorf("a1: breaker %v after %d calls; want open after 3", b1.Breaker.State(), a1.Calls())
	}
	if a1.Charges() != 0 || a2.Charges() != 5 {
		t.Errorf("charges a1=%d a2=%d", a1.Charges(), a2.Charges())
	}
}

func TestAllBanksDown(t *testing.T) {
	a1, b1 := startBank(t, "a1")
	a2, b2 := startBank(t, "a2")
	a1.SetFailureRate(1)
	a2.SetFailureRate(1)
	_, err := router(b1, b2).Authorize(t.Context(), auth("k1"))
	if !errors.Is(err, payment.ErrAcquirerUnavailable) {
		t.Errorf("error = %v, want ErrAcquirerUnavailable", err)
	}
}

// The case keyed retries exist for: a1 charges, then responds too late.
// The router must retry a1 with the same key (which returns the original
// answer) and must not fail over to a2, which would charge a second time.
func TestTimeoutAfterChargeRetriesSameBankSameKey(t *testing.T) {
	a1, b1 := startBank(t, "a1")
	a2, b2 := startBank(t, "a2")
	a1.SlowResponses(1, time.Second) // longer than the 200ms attempt timeout

	res, err := router(b1, b2).Authorize(t.Context(), auth("k1"))
	if err != nil || !res.Approved || res.Acquirer != "a1" {
		t.Fatalf("Authorize = %+v, %v", res, err)
	}
	if a1.Calls() != 2 || a1.Charges() != 1 {
		t.Errorf("a1: %d calls, %d charges; want 2 calls (original + retry) and exactly 1 charge", a1.Calls(), a1.Charges())
	}
	if a2.Calls() != 0 {
		t.Errorf("a2 was called %d times: failing over after an ambiguous timeout can double-charge", a2.Calls())
	}
}

func TestOutcomeUnknownAfterRetriesIsNotUnavailable(t *testing.T) {
	a1, b1 := startBank(t, "a1")
	_, b2 := startBank(t, "a2")
	a1.SlowResponses(10, time.Second)
	_, err := router(b1, b2).Authorize(t.Context(), auth("k1"))
	if !errors.Is(err, acquirer.ErrOutcomeUnknown) || errors.Is(err, payment.ErrAcquirerUnavailable) {
		t.Errorf("error = %v; want ErrOutcomeUnknown, not ErrAcquirerUnavailable (a1 did charge)", err)
	}
	if a1.Charges() != 1 {
		t.Errorf("a1 charges = %d", a1.Charges())
	}
}

func TestPinnedBank(t *testing.T) {
	a1, b1 := startBank(t, "a1")
	a2, b2 := startBank(t, "a2")
	req := auth("k1")
	req.Acquirer = "a2"
	res, err := router(b1, b2).Authorize(t.Context(), req)
	if err != nil || res.Acquirer != "a2" || a1.Calls() != 0 || a2.Charges() != 1 {
		t.Errorf("pinned: %+v, %v; a1 calls %d", res, err, a1.Calls())
	}
	req.Acquirer = "nope"
	if _, err := router(b1, b2).Authorize(t.Context(), req); err == nil {
		t.Error("an unknown pinned bank must be an error")
	}
}

func TestCaptureGoesToAuthorizingBank(t *testing.T) {
	a1, b1 := startBank(t, "a1")
	a2, b2 := startBank(t, "a2")
	r := router(b1, b2)
	err := r.Capture(t.Context(), payment.OpRequest{IdempotencyKey: "k1:capture", PaymentID: "pay_1", Acquirer: "a2", Reference: "a2-auth-1", Amount: money.New(10000, money.JPY)})
	if err != nil || a2.Calls() != 1 || a1.Calls() != 0 {
		t.Errorf("capture: %v; a1 %d calls, a2 %d calls", err, a1.Calls(), a2.Calls())
	}
}

func TestBadRequestDoesNotTripTheBreaker(t *testing.T) {
	_, b1 := startBank(t, "a1")
	r := router(b1)
	for range 5 {
		if _, err := r.Authorize(t.Context(), auth("")); err == nil { // missing key: InvalidArgument
			t.Fatal("expected an error for a request without an idempotency key")
		}
	}
	if b1.Breaker.State() != breaker.Closed {
		t.Errorf("breaker %v: our own bad requests must not open it", b1.Breaker.State())
	}
}

func TestBackoff(t *testing.T) {
	base, maxWait := 100*time.Millisecond, time.Second
	for attempt, want := range []time.Duration{100, 200, 400, 800, 1000, 1000} {
		want *= time.Millisecond
		if got := acquirer.Backoff(attempt, base, maxWait, func() float64 { return 0.999999 }); got > want || got < want*99/100 {
			t.Errorf("attempt %d: ceiling %v, want %v", attempt, got, want)
		}
		if got := acquirer.Backoff(attempt, base, maxWait, func() float64 { return 0 }); got != 0 {
			t.Errorf("attempt %d with rnd=0: %v, want 0 (full jitter starts at zero)", attempt, got)
		}
	}
	if got := acquirer.Backoff(200, base, maxWait, func() float64 { return 0.5 }); got != 500*time.Millisecond {
		t.Errorf("huge attempt numbers must not overflow: %v", got)
	}
}
