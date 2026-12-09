package payment_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"example.com/payd/internal/broker"
	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
	"example.com/payd/internal/outbox"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/risk"
	"example.com/payd/internal/storetest"
	"example.com/payd/internal/webhook"
)

type atomicRisk struct{ allow bool }

func usd(n int64) money.Amount { return money.New(n, money.USD) }

func (r atomicRisk) Evaluate(context.Context, risk.Request) (risk.Decision, error) {
	return risk.Decision{Allow: r.allow, Score: 10}, nil
}

type atomicAcquirer struct{}

func (atomicAcquirer) Authorize(_ context.Context, r payment.AuthRequest) (payment.AuthResult, error) {
	return payment.AuthResult{Approved: true, Acquirer: "a1", Reference: "ref_" + r.PaymentID}, nil
}
func (atomicAcquirer) Capture(context.Context, payment.OpRequest) error { return nil }
func (atomicAcquirer) Void(context.Context, payment.OpRequest) error    { return nil }
func (atomicAcquirer) Refund(context.Context, payment.OpRequest) error  { return nil }

func TestAtomicServiceConformance(t *testing.T) {
	storetest.AtomicService(t, func(*testing.T) storetest.AtomicEnv {
		led := ledger.NewMemStore()
		repo := payment.NewMemRepository()
		ob := outbox.NewMemStore()
		return storetest.AtomicEnv{
			Ledger:   led,
			Payments: repo,
			Outbox:   ob,
			Tx:       payment.NewMemTransactor(led, repo, ob),
		}
	})
}

type failingOutbox struct {
	*outbox.MemStore
	err error
}

func (f *failingOutbox) Append(context.Context, outbox.Message) error { return f.err }

func TestOutboxErrorRollsBackPaymentAndLedger(t *testing.T) {
	led := ledger.NewMemStore()
	repo := payment.NewMemRepository()
	baseOb := outbox.NewMemStore()
	boom := errors.New("outbox full")
	badOb := &failingOutbox{MemStore: baseOb, err: boom}

	svc := &payment.Service{
		Risk:     atomicRisk{allow: true},
		Acquirer: atomicAcquirer{},
		Ledger:   led,
		Payments: repo,
		Outbox:   baseOb,
		Tx:       payment.NewMemTransactor(led, repo, baseOb),
	}
	p, err := svc.Create(t.Context(), payment.CreateRequest{
		MerchantID: "m1", Amount: usd(2000), Source: "tok_ok", Capture: false, IdempotencyKey: "auth_rb",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Switch to failing outbox for capture and verify everything rolls back.
	svc.Outbox = badOb
	svc.Tx = payment.NewMemTransactor(led, repo, badOb)
	_, err = svc.Capture(t.Context(), "m1", p.ID, usd(2000), 300, "cap_rb")
	if !errors.Is(err, boom) {
		t.Fatalf("Capture err = %v, want boom", err)
	}
	got, err := repo.Get(t.Context(), "m1", p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != payment.StatusAuthorized {
		t.Errorf("status after rollback = %v, want authorized", got.Status)
	}
	if _, err := led.Balance(t.Context(), payment.PayableAccount("m1", money.USD)); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Errorf("payable balance after rollback = %v, want ErrAccountNotFound", err)
	}
}

func TestPaymentPipelineEndToEndToWebhookEnqueuer(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	led := ledger.NewMemStore()
	repo := payment.NewMemRepository()
	ob := outbox.NewMemStore()
	whStore := webhook.NewMemStore()
	brk := broker.New(broker.Config{Partitions: 4, AckTimeout: -1})
	defer func() { _ = brk.Close() }()

	relay := outbox.NewRelay(ob, brk, slog.New(slog.NewTextHandler(io.Discard, nil)))
	consumer := brk.Join("webhooks", payment.EventsTopic)
	defer func() { _ = consumer.Close() }()
	enqueuer := &webhook.Enqueuer{Store: whStore}

	pendingOnNotify := 0
	svc := &payment.Service{
		Risk:     atomicRisk{allow: true},
		Acquirer: atomicAcquirer{},
		Ledger:   led,
		Payments: repo,
		Outbox:   ob,
		Tx:       payment.NewMemTransactor(led, repo, ob),
		Notify: func() {
			if n, err := ob.Pending(ctx); err == nil {
				pendingOnNotify = n
			}
			relay.Notify()
		},
	}

	p, err := svc.Create(ctx, payment.CreateRequest{
		MerchantID: "m42", Amount: usd(5000), Source: "tok_ok", Capture: true, FeeBPS: 300, IdempotencyKey: "k_e2e",
	})
	if err != nil {
		t.Fatal(err)
	}
	if pendingOnNotify == 0 {
		t.Error("Notify observed 0 pending rows; Notify must run after commit")
	}
	if _, err := svc.Refund(ctx, "m42", p.ID, usd(1000), "ref_e2e"); err != nil {
		t.Fatal(err)
	}

	if _, err := relay.DrainOnce(ctx); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- enqueuer.Consume(ctx, consumer) }()

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		list, err := whStore.List(ctx, "m42")
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 3 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	_ = consumer.Close()
	if err := <-done; err != nil {
		t.Fatalf("Consume: %v", err)
	}

	deliveries, err := whStore.List(t.Context(), "m42")
	if err != nil {
		t.Fatal(err)
	}
	if len(deliveries) != 3 {
		t.Fatalf("queued %d webhook deliveries, want 3 (authorized, captured, refunded)", len(deliveries))
	}
	wantTypes := []string{payment.EventAuthorized, payment.EventCaptured, payment.EventRefunded}
	for i, d := range deliveries {
		if d.EventType != wantTypes[i] {
			t.Errorf("delivery[%d].EventType = %s, want %s", i, d.EventType, wantTypes[i])
		}
		var env webhook.EventEnvelope
		if err := json.Unmarshal(d.Payload, &env); err != nil {
			t.Errorf("unmarshal delivery[%d]: %v", i, err)
		}
		if env.ID != d.EventID || env.Type != d.EventType {
			t.Errorf("delivery[%d] envelope mismatch: %+v", i, env)
		}
	}
}
