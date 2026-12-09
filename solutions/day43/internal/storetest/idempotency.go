package storetest

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/payd/internal/idempotency"
)

// Idempotency runs the idempotency.Store contract against in-memory and
// Postgres stores.
func Idempotency(t *testing.T, newStore func(t *testing.T, cfg idempotency.Config) idempotency.Store) {
	fp1 := idempotency.Fingerprint("POST", "/v1/payments", []byte(`{"amount":100}`))
	fp2 := idempotency.Fingerprint("POST", "/v1/payments", []byte(`{"amount":200}`))

	t.Run("ReplayAndMismatch", func(t *testing.T) {
		s, ctx := newStore(t, idempotency.Config{}), t.Context()

		rec, replayed, err := s.Acquire(ctx, "m42", "k1", fp1)
		if err != nil || replayed || rec.RecoveryPoint != idempotency.PointStarted || !rec.InFlight {
			t.Fatalf("first Acquire = (%+v, %v, %v)", rec, replayed, err)
		}
		if _, _, err := s.Acquire(ctx, "m42", "k1", fp1); !errors.Is(err, idempotency.ErrInFlight) {
			t.Errorf("concurrent Acquire: err = %v, want ErrInFlight", err)
		}
		if _, _, err := s.Acquire(ctx, "m42", "k1", fp2); !errors.Is(err, idempotency.ErrKeyMismatch) {
			t.Errorf("different body while in flight: err = %v, want ErrKeyMismatch", err)
		}

		// Keys are scoped by merchant.
		if _, replayed, err := s.Acquire(ctx, "m77", "k1", fp2); err != nil || replayed {
			t.Errorf("different merchant same key = (%v, %v)", replayed, err)
		}

		wantBody := []byte(`{"id":"pay_1","status":"captured"}`)
		if err := s.Complete(ctx, "m42", "k1", idempotency.Response{
			Status: 201, Location: "/v1/payments/pay_1", Body: wantBody,
		}); err != nil {
			t.Fatal(err)
		}

		rec, replayed, err = s.Acquire(ctx, "m42", "k1", fp1)
		if err != nil || !replayed || rec.Response == nil {
			t.Fatalf("replay Acquire = (%+v, %v, %v)", rec, replayed, err)
		}
		if rec.Response.Status != 201 || rec.Response.Location != "/v1/payments/pay_1" || string(rec.Response.Body) != string(wantBody) {
			t.Errorf("replayed response = %+v", rec.Response)
		}
		if _, _, err := s.Acquire(ctx, "m42", "k1", fp2); !errors.Is(err, idempotency.ErrKeyMismatch) {
			t.Errorf("different body after Complete: err = %v, want ErrKeyMismatch", err)
		}
	})

	t.Run("ReleaseAndResumeRecoveryPoint", func(t *testing.T) {
		s, ctx := newStore(t, idempotency.Config{}), t.Context()
		if _, _, err := s.Acquire(ctx, "m42", "k1", fp1); err != nil {
			t.Fatal(err)
		}
		if err := s.Checkpoint(ctx, "m42", "k1", idempotency.PointAuthorizing, "pay_1", "a1"); err != nil {
			t.Fatal(err)
		}
		if err := s.Release(ctx, "m42", "k1"); err != nil {
			t.Fatal(err)
		}
		rec, replayed, err := s.Acquire(ctx, "m42", "k1", fp1)
		if err != nil || replayed {
			t.Fatalf("resume Acquire = (%+v, %v, %v)", rec, replayed, err)
		}
		if rec.RecoveryPoint != idempotency.PointAuthorizing || rec.PaymentID != "pay_1" || rec.Acquirer != "a1" {
			t.Errorf("resumed state = %+v, want authorizing/pay_1/a1", rec)
		}
	})

	t.Run("StaleLockTakenOverAfterCrash", func(t *testing.T) {
		now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			mu.Lock()
			now = now.Add(d)
			mu.Unlock()
		}

		s := newStore(t, idempotency.Config{LockTimeout: 30 * time.Second, Now: clock})
		ctx := t.Context()
		if _, _, err := s.Acquire(ctx, "m42", "k1", fp1); err != nil {
			t.Fatal(err)
		}
		if err := s.Checkpoint(ctx, "m42", "k1", idempotency.PointAuthorizing, "pay_crash", "a1"); err != nil {
			t.Fatal(err)
		}

		advance(29 * time.Second)
		if _, _, err := s.Acquire(ctx, "m42", "k1", fp1); !errors.Is(err, idempotency.ErrInFlight) {
			t.Errorf("before lock timeout: err = %v, want ErrInFlight", err)
		}

		advance(2 * time.Second)
		rec, replayed, err := s.Acquire(ctx, "m42", "k1", fp1)
		if err != nil || replayed || rec.PaymentID != "pay_crash" || rec.Acquirer != "a1" {
			t.Errorf("after lock timeout: (%+v, %v, %v)", rec, replayed, err)
		}
	})

	t.Run("ConcurrentAcquireOneWins", func(t *testing.T) {
		s, ctx := newStore(t, idempotency.Config{}), t.Context()
		var won, inFlight atomic.Int64
		var wg sync.WaitGroup
		for range 20 {
			wg.Go(func() {
				_, replayed, err := s.Acquire(ctx, "m42", "race-k", fp1)
				switch {
				case err == nil && !replayed:
					won.Add(1)
				case errors.Is(err, idempotency.ErrInFlight):
					inFlight.Add(1)
				default:
					t.Errorf("Acquire: replayed=%v err=%v", replayed, err)
				}
			})
		}
		wg.Wait()
		if won.Load() != 1 || inFlight.Load() != 19 {
			t.Errorf("won=%d inFlight=%d, want 1 and 19", won.Load(), inFlight.Load())
		}
	})
}
