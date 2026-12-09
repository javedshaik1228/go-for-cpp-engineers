package webhook_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"example.com/payd/internal/merchant"
	"example.com/payd/internal/sim"
	"example.com/payd/internal/webhook"
)

func TestSignAndVerify(t *testing.T) {
	secret := []byte("whsec_test_123")
	payload := []byte(`{"id":"evt_1","type":"payment.captured"}`)
	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

	sig := webhook.Sign(secret, payload, now)
	if err := webhook.Verify(sig, secret, payload, now.Add(2*time.Minute), 5*time.Minute); err != nil {
		t.Fatalf("Verify valid sig = %v", err)
	}
	if err := webhook.Verify(sig, []byte("wrong"), payload, now, 5*time.Minute); !errors.Is(err, webhook.ErrInvalidSignature) {
		t.Errorf("wrong secret = %v, want ErrInvalidSignature", err)
	}
	if err := webhook.Verify(sig, secret, []byte(`{"id":"evt_2"}`), now, 5*time.Minute); !errors.Is(err, webhook.ErrInvalidSignature) {
		t.Errorf("tampered body = %v, want ErrInvalidSignature", err)
	}
	if err := webhook.Verify(sig, secret, payload, now.Add(6*time.Minute), 5*time.Minute); !errors.Is(err, webhook.ErrExpiredSignature) {
		t.Errorf("expired sig = %v, want ErrExpiredSignature", err)
	}
	if err := webhook.Verify("garbage", secret, payload, now, 5*time.Minute); !errors.Is(err, webhook.ErrInvalidSignature) {
		t.Errorf("malformed header = %v, want ErrInvalidSignature", err)
	}
}

func TestDispatcherRetriesDeadLettersAndReplays(t *testing.T) {
	secret := []byte("whsec_dev")
	sink := sim.NewWebhookSink(secret)
	srv := httptest.NewServer(sink.Handler())
	defer srv.Close()

	client := srv.Client()
	t.Cleanup(client.CloseIdleConnections)

	store := webhook.NewMemStore()
	if _, err := store.Enqueue(t.Context(), webhook.Delivery{
		ID: "whd_1", EventID: "evt_1", MerchantID: "m1", EventType: "payment.captured",
		Payload: []byte(`{"id":"evt_1","type":"payment.captured"}`),
	}); err != nil {
		t.Fatal(err)
	}

	sink.SetFailureRate(1) // fail all attempts -> DLQ after MaxAttempts=2
	var outcomes []string
	d := webhook.NewDispatcher(webhook.DispatcherConfig{
		Store: store,
		Merchants: func(context.Context, string) (merchant.Merchant, error) {
			return merchant.Merchant{ID: "m1", WebhookURL: srv.URL + "/webhooks/payd", WebhookSecret: secret}, nil
		},
		Client:       client,
		Workers:      2,
		MaxAttempts:  2,
		PollInterval: 5 * time.Millisecond,
		Backoff:      func(int) time.Duration { return time.Millisecond },
		OnOutcome:    func(o string) { outcomes = append(outcomes, o) },
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = d.Close(ctx)
	}()

	runCtx, cancelRun := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- d.Run(runCtx) }()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		list, _ := store.List(t.Context(), "m1")
		if len(list) == 1 && list[0].Status == webhook.StatusDeadLetter {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	list, _ := store.List(t.Context(), "m1")
	if len(list) != 1 || list[0].Status != webhook.StatusDeadLetter || list[0].Attempts != 2 {
		t.Fatalf("after retries: %+v, want dead_letter with 2 attempts", list)
	}
	if sink.Accepted() != 0 {
		t.Fatalf("sink accepted %d events while failing, want 0", sink.Accepted())
	}

	// Recover the endpoint and replay the dead-lettered event.
	sink.SetFailureRate(0)
	if err := store.Replay(t.Context(), "whd_1"); err != nil {
		t.Fatal(err)
	}
	d.Notify()

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		list, _ := store.List(t.Context(), "m1")
		if len(list) == 1 && list[0].Status == webhook.StatusDelivered {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancelRun()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}

	list, _ = store.List(t.Context(), "m1")
	if list[0].Status != webhook.StatusDelivered {
		t.Fatalf("status after Replay = %s, want delivered", list[0].Status)
	}
	if sink.Accepted() != 1 {
		t.Fatalf("sink accepted = %d, want 1", sink.Accepted())
	}
	events := sink.Events()
	if len(events) != 1 || events[0].EventID != "evt_1" || events[0].Type != "payment.captured" {
		t.Errorf("sink events = %+v", events)
	}
}

func TestDispatcherPerMerchantBulkhead(t *testing.T) {
	var slowInFlight, maxSlow atomic.Int32
	slowGate := make(chan struct{})
	slowReached := make(chan struct{})
	var fastDone atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			cur := slowInFlight.Add(1)
			for {
				prev := maxSlow.Load()
				if cur <= prev || maxSlow.CompareAndSwap(prev, cur) {
					break
				}
			}
			if cur == 2 {
				select {
				case slowReached <- struct{}{}:
				default:
				}
			}
			select {
			case <-slowGate:
			case <-r.Context().Done():
			}
			slowInFlight.Add(-1)
		case "/fast":
			fastDone.Add(1)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	client := srv.Client()
	t.Cleanup(client.CloseIdleConnections)

	store := webhook.NewMemStore()
	for i := range 6 {
		if _, err := store.Enqueue(t.Context(), webhook.Delivery{
			ID: "slow_" + string(rune('a'+i)), EventID: "es_" + string(rune('a'+i)),
			MerchantID: "m_slow", EventType: "payment.captured", Payload: []byte(`{}`),
		}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 {
		if _, err := store.Enqueue(t.Context(), webhook.Delivery{
			ID: "fast_" + string(rune('a'+i)), EventID: "ef_" + string(rune('a'+i)),
			MerchantID: "m_fast", EventType: "payment.captured", Payload: []byte(`{}`),
		}); err != nil {
			t.Fatal(err)
		}
	}

	d := webhook.NewDispatcher(webhook.DispatcherConfig{
		Store: store,
		Merchants: func(_ context.Context, id string) (merchant.Merchant, error) {
			path := "/fast"
			if id == "m_slow" {
				path = "/slow"
			}
			return merchant.Merchant{ID: merchant.ID(id), WebhookURL: srv.URL + path, WebhookSecret: []byte("s")}, nil
		},
		Client:         client,
		Workers:        4,
		MaxPerMerchant: 2,
		PollInterval:   5 * time.Millisecond,
	})

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()

	// Wait for m_slow to saturate its 2-slot bulkhead and verify m_fast completes
	// while m_slow is still blocked.
	select {
	case <-slowReached:
	case <-time.After(2 * time.Second):
		t.Fatal("slow deliveries never started")
	}
	deadline := time.Now().Add(2 * time.Second)
	for fastDone.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if fastDone.Load() != 2 {
		t.Errorf("fastDone = %d while slow stalled, want 2 (no head-of-line blocking)", fastDone.Load())
	}
	if maxSlow.Load() > 2 {
		t.Errorf("max simultaneous slow deliveries = %d, want <= 2", maxSlow.Load())
	}

	close(slowGate)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	closeCtx, cancelClose := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancelClose()
	if err := d.Close(closeCtx); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
