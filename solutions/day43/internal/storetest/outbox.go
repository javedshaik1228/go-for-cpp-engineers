package storetest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
	"example.com/payd/internal/outbox"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/risk"
	"example.com/payd/internal/webhook"
)

// Outbox runs the outbox.Store contract. newStore must return an empty store;
// it is called once per subtest.
func Outbox(t *testing.T, newStore func(t *testing.T) outbox.Store) {
	t.Run("AppendAndDuplicate", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		msg := outbox.Message{
			ID:        "evt_1",
			Topic:     payment.EventsTopic,
			Key:       "m1",
			EventType: payment.EventCaptured,
			Payload:   []byte(`{"id":"evt_1"}`),
		}
		if err := s.Append(ctx, msg); err != nil {
			t.Fatal(err)
		}
		if err := s.Append(ctx, msg); !errors.Is(err, outbox.ErrExists) {
			t.Errorf("duplicate Append error = %v, want ErrExists", err)
		}
		if n, err := s.Pending(ctx); err != nil || n != 1 {
			t.Errorf("Pending = (%d, %v), want (1, nil)", n, err)
		}
	})

	t.Run("DrainMarksPublishedOnSuccessOnly", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		for i := 1; i <= 3; i++ {
			id := fmt.Sprintf("evt_%d", i)
			if err := s.Append(ctx, outbox.Message{
				ID: id, Topic: payment.EventsTopic, Key: "m1",
				EventType: payment.EventCaptured, Payload: fmt.Appendf(nil, `{"id":%q}`, id),
			}); err != nil {
				t.Fatal(err)
			}
		}

		boom := errors.New("broker down")
		if _, err := s.Drain(ctx, 2, func(context.Context, []outbox.Message) error {
			return boom
		}); !errors.Is(err, boom) {
			t.Fatalf("failed Drain error = %v, want boom", err)
		}
		if n, err := s.Pending(ctx); err != nil || n != 3 {
			t.Fatalf("Pending after failed Drain = (%d, %v), want (3, nil)", n, err)
		}

		var got []string
		n, err := s.Drain(ctx, 2, func(_ context.Context, msgs []outbox.Message) error {
			for _, m := range msgs {
				got = append(got, m.ID)
			}
			return nil
		})
		if err != nil || n != 2 {
			t.Fatalf("Drain(2) = (%d, %v), want (2, nil)", n, err)
		}
		n, err = s.Drain(ctx, 2, func(_ context.Context, msgs []outbox.Message) error {
			for _, m := range msgs {
				got = append(got, m.ID)
			}
			return nil
		})
		if err != nil || n != 1 {
			t.Fatalf("second Drain(2) = (%d, %v), want (1, nil)", n, err)
		}
		if len(got) != 3 || got[0] != "evt_1" || got[1] != "evt_2" || got[2] != "evt_3" {
			t.Errorf("drained IDs = %v, want [evt_1 evt_2 evt_3]", got)
		}
		if pend, err := s.Pending(ctx); err != nil || pend != 0 {
			t.Errorf("Pending after draining all = (%d, %v), want (0, nil)", pend, err)
		}
	})

	t.Run("ConcurrentDrainSkipLocked", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		const total = 20
		for i := range total {
			id := fmt.Sprintf("evt_%02d", i)
			if err := s.Append(ctx, outbox.Message{
				ID: id, Topic: payment.EventsTopic, Key: "m1",
				EventType: payment.EventCaptured, Payload: fmt.Appendf(nil, `{"i":%d}`, i),
			}); err != nil {
				t.Fatal(err)
			}
		}

		var mu sync.Mutex
		seen := make(map[string]int, total)
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for {
					n, err := s.Drain(ctx, 3, func(_ context.Context, msgs []outbox.Message) error {
						time.Sleep(2 * time.Millisecond)
						mu.Lock()
						for _, m := range msgs {
							seen[m.ID]++
						}
						mu.Unlock()
						return nil
					})
					if err != nil {
						t.Error(err)
						return
					}
					if n == 0 {
						return
					}
				}
			})
		}
		wg.Wait()

		if len(seen) != total {
			t.Fatalf("delivered %d unique events, want %d", len(seen), total)
		}
		for id, c := range seen {
			if c != 1 {
				t.Errorf("%s delivered %d times across concurrent relays, want 1", id, c)
			}
		}
		if pend, err := s.Pending(ctx); err != nil || pend != 0 {
			t.Errorf("Pending = (%d, %v), want (0, nil)", pend, err)
		}
	})
}

// Webhooks runs the webhook.Store contract.
func Webhooks(t *testing.T, newStore func(t *testing.T) webhook.Store) {
	t.Run("EnqueueDeduplicates", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		d := webhook.Delivery{
			ID:         "whd_1",
			EventID:    "evt_1",
			MerchantID: "m1",
			EventType:  payment.EventCaptured,
			Payload:    []byte(`{"id":"evt_1"}`),
		}
		ok, err := s.Enqueue(ctx, d)
		if err != nil || !ok {
			t.Fatalf("first Enqueue = (%v, %v), want (true, nil)", ok, err)
		}
		d.ID = "whd_2_redelivery"
		ok, err = s.Enqueue(ctx, d)
		if err != nil || ok {
			t.Fatalf("duplicate Enqueue = (%v, %v), want (false, nil)", ok, err)
		}
		got, err := s.List(ctx, "m1")
		if err != nil || len(got) != 1 || got[0].ID != "whd_1" {
			t.Errorf("List = (%+v, %v), want single whd_1", got, err)
		}
	})

	t.Run("ListFiltersByMerchant", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		base := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
		for i, item := range []struct {
			id, evt, merchant string
		}{
			{"whd_1", "evt_1", "m1"},
			{"whd_2", "evt_2", "m2"},
			{"whd_3", "evt_3", "m1"},
		} {
			if ok, err := s.Enqueue(ctx, webhook.Delivery{
				ID:         item.id,
				EventID:    item.evt,
				MerchantID: item.merchant,
				EventType:  payment.EventCaptured,
				Payload:    []byte(`{}`),
				CreatedAt:  base.Add(time.Duration(i) * time.Second),
			}); err != nil || !ok {
				t.Fatalf("Enqueue %s = (%v, %v)", item.id, ok, err)
			}
		}
		m1, err := s.List(ctx, "m1")
		if err != nil || len(m1) != 2 || m1[0].EventID != "evt_1" || m1[1].EventID != "evt_3" {
			t.Errorf("List(m1) = (%+v, %v)", m1, err)
		}
		all, err := s.List(ctx, "")
		if err != nil || len(all) != 3 {
			t.Errorf("List(\"\") = (%d, %v), want 3", len(all), err)
		}
	})
}

// WebhooksDispatch runs the lease, retry, dead-letter, and replay contract for
// webhook.Store. newStore takes the store's clock so tests control lease expiry
// and retry schedules without sleeping.
func WebhooksDispatch(t *testing.T, newStore func(t *testing.T, now func() time.Time) webhook.Store) {
	t.Run("ClaimLeaseExpiryAndRelease", func(t *testing.T) {
		clk := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		now := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return clk
		}
		advance := func(d time.Duration) {
			mu.Lock()
			clk = clk.Add(d)
			mu.Unlock()
		}

		s, ctx := newStore(t, now), t.Context()
		if ok, err := s.Enqueue(ctx, webhook.Delivery{
			ID: "whd_1", EventID: "evt_1", MerchantID: "m1", EventType: payment.EventCaptured, Payload: []byte(`{"id":"evt_1"}`),
		}); err != nil || !ok {
			t.Fatalf("Enqueue = (%v, %v)", ok, err)
		}

		got, err := s.Claim(ctx, 10, 30*time.Second)
		if err != nil || len(got) != 1 || got[0].ID != "whd_1" {
			t.Fatalf("first Claim = (%+v, %v)", got, err)
		}
		if again, err := s.Claim(ctx, 10, 30*time.Second); err != nil || len(again) != 0 {
			t.Fatalf("Claim while lease valid = (%d, %v), want 0", len(again), err)
		}

		// Advancing past lease_until simulates worker crash recovery.
		advance(31 * time.Second)
		reclaimed, err := s.Claim(ctx, 10, 30*time.Second)
		if err != nil || len(reclaimed) != 1 {
			t.Fatalf("Claim after lease expiry = (%d, %v), want 1", len(reclaimed), err)
		}

		if err := s.ReleaseLease(ctx, "whd_1"); err != nil {
			t.Fatal(err)
		}
		released, err := s.Claim(ctx, 10, 30*time.Second)
		if err != nil || len(released) != 1 || released[0].Attempts != 0 {
			t.Fatalf("Claim after ReleaseLease = (%+v, %v), want Attempts 0", released, err)
		}
	})

	t.Run("RetryDeadLetterReplayAndDeliver", func(t *testing.T) {
		clk := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		now := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return clk
		}
		advance := func(d time.Duration) {
			mu.Lock()
			clk = clk.Add(d)
			mu.Unlock()
		}

		s, ctx := newStore(t, now), t.Context()
		if _, err := s.Enqueue(ctx, webhook.Delivery{
			ID: "whd_1", EventID: "evt_1", MerchantID: "m1", EventType: payment.EventCaptured, Payload: []byte(`{"id":"evt_1"}`),
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.Claim(ctx, 10, 30*time.Second); err != nil {
			t.Fatal(err)
		}
		if err := s.ScheduleRetry(ctx, "whd_1", now().Add(10*time.Second), "HTTP 502"); err != nil {
			t.Fatal(err)
		}
		if due, err := s.Claim(ctx, 10, 30*time.Second); err != nil || len(due) != 0 {
			t.Fatalf("Claim before next_attempt_at = (%d, %v), want 0", len(due), err)
		}

		advance(11 * time.Second)
		if due, err := s.Claim(ctx, 10, 30*time.Second); err != nil || len(due) != 1 || due[0].Attempts != 1 || due[0].LastError != "HTTP 502" {
			t.Fatalf("Claim at retry = (%+v, %v)", due, err)
		}
		if err := s.DeadLetter(ctx, "whd_1", "HTTP 500"); err != nil {
			t.Fatal(err)
		}
		if due, err := s.Claim(ctx, 10, 30*time.Second); err != nil || len(due) != 0 {
			t.Fatalf("Claim dead_letter = (%d, %v), want 0", len(due), err)
		}

		if err := s.Replay(ctx, "whd_1"); err != nil {
			t.Fatal(err)
		}
		if err := s.Replay(ctx, "missing"); !errors.Is(err, webhook.ErrNotFound) {
			t.Errorf("Replay missing = %v, want ErrNotFound", err)
		}
		due, err := s.Claim(ctx, 10, 30*time.Second)
		if err != nil || len(due) != 1 || due[0].Attempts != 0 {
			t.Fatalf("Claim after Replay = (%+v, %v), want Attempts 0", due, err)
		}
		if err := s.MarkDelivered(ctx, "whd_1"); err != nil {
			t.Fatal(err)
		}
		list, err := s.List(ctx, "m1")
		if err != nil || len(list) != 1 || list[0].Status != webhook.StatusDelivered || list[0].DeliveredAt == nil {
			t.Errorf("List after MarkDelivered = (%+v, %v)", list, err)
		}
	})

	t.Run("ConcurrentClaimSkipLocked", func(t *testing.T) {
		s, ctx := newStore(t, time.Now), t.Context()
		const total = 12
		for i := range total {
			if _, err := s.Enqueue(ctx, webhook.Delivery{
				ID: fmt.Sprintf("whd_%02d", i), EventID: fmt.Sprintf("evt_%02d", i),
				MerchantID: "m1", EventType: payment.EventCaptured, Payload: []byte(`{}`),
			}); err != nil {
				t.Fatal(err)
			}
		}

		var mu sync.Mutex
		claimed := map[string]int{}
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				for {
					batch, err := s.Claim(ctx, 3, 30*time.Second)
					if err != nil {
						t.Error(err)
						return
					}
					if len(batch) == 0 {
						return
					}
					mu.Lock()
					for _, d := range batch {
						claimed[d.ID]++
					}
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if len(claimed) != total {
			t.Fatalf("claimed %d unique deliveries, want %d", len(claimed), total)
		}
		for id, n := range claimed {
			if n != 1 {
				t.Errorf("%s claimed %d times concurrently, want 1", id, n)
			}
		}
	})
}

// AtomicEnv provides the stores and Transactor needed to verify transactional
// atomicity across payments, ledger, and outbox.
type AtomicEnv struct {
	Ledger   ledger.Store
	Payments payment.Repository
	Outbox   outbox.Store
	Tx       payment.Transactor
}

type stubRisk struct{}

func (stubRisk) Evaluate(context.Context, risk.Request) (risk.Decision, error) {
	return risk.Decision{Allow: true, Score: 10}, nil
}

type stubAcquirer struct {
	onCapture func(context.Context)
}

func (stubAcquirer) Authorize(_ context.Context, r payment.AuthRequest) (payment.AuthResult, error) {
	return payment.AuthResult{Approved: true, Acquirer: "a1", Reference: "ref_" + r.PaymentID}, nil
}

func (a stubAcquirer) Capture(ctx context.Context, _ payment.OpRequest) error {
	if a.onCapture != nil {
		a.onCapture(ctx)
	}
	return nil
}
func (stubAcquirer) Void(context.Context, payment.OpRequest) error   { return nil }
func (stubAcquirer) Refund(context.Context, payment.OpRequest) error { return nil }

// AtomicService verifies that concurrent captures and transaction rollbacks
// keep payments, ledger postings, and outbox events consistent.
func AtomicService(t *testing.T, newEnv func(t *testing.T) AtomicEnv) {
	t.Run("ConcurrentCapturePostsOnceAndQueuesOneEvent", func(t *testing.T) {
		env := newEnv(t)
		ctx := t.Context()

		const workers = 8
		var reached atomic.Int32
		allAtBank := make(chan struct{})
		release := make(chan struct{})
		acq := stubAcquirer{
			onCapture: func(ctx context.Context) {
				if reached.Add(1) == workers {
					close(allAtBank)
				}
				select {
				case <-release:
				case <-ctx.Done():
				}
			},
		}

		svc := &payment.Service{
			Risk:     stubRisk{},
			Acquirer: acq,
			Ledger:   env.Ledger,
			Payments: env.Payments,
			Outbox:   env.Outbox,
			Tx:       env.Tx,
		}
		p, err := svc.Create(ctx, payment.CreateRequest{
			MerchantID: "m1", Amount: usd(1000), Source: "tok_ok", Capture: false, IdempotencyKey: "auth1",
		})
		if err != nil {
			t.Fatal(err)
		}
		// Clear the initial payment.authorized event so we observe only captures.
		if n, err := env.Outbox.Drain(ctx, 10, func(context.Context, []outbox.Message) error { return nil }); err != nil || n != 1 {
			t.Fatalf("Drain initial = (%d, %v), want (1, nil)", n, err)
		}

		var okCount, conflictCount atomic.Int32
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				_, err := svc.Capture(ctx, "m1", p.ID, usd(1000), 300, "cap1")
				switch {
				case err == nil:
					okCount.Add(1)
				case errors.Is(err, payment.ErrConflict):
					conflictCount.Add(1)
				default:
					t.Errorf("unexpected Capture error: %v", err)
				}
			})
		}
		// All workers passed Transition before any commit and now race on commit.
		select {
		case <-allAtBank:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for concurrent captures to reach bank")
		}
		close(release)
		wg.Wait()

		if okCount.Load() != 1 || conflictCount.Load() != workers-1 {
			t.Fatalf("ok=%d conflicts=%d, want 1 ok and %d ErrConflict", okCount.Load(), conflictCount.Load(), workers-1)
		}

		got, err := env.Payments.Get(ctx, "m1", p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != payment.StatusCaptured || got.Captured != usd(1000) {
			t.Errorf("payment = (%v, %v), want captured 1000", got.Status, got.Captured)
		}
		// 1000 captured - 3% fee (30) = 970 owed (negative liability).
		bal, err := env.Ledger.Balance(ctx, payment.PayableAccount("m1", money.USD))
		if err != nil {
			t.Fatal(err)
		}
		if bal != usd(-970) {
			t.Errorf("payable balance = %v, want -$9.70 (exactly one ledger post)", bal)
		}

		var drained []outbox.Message
		if _, err := env.Outbox.Drain(ctx, 10, func(_ context.Context, msgs []outbox.Message) error {
			drained = append(drained, msgs...)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(drained) != 1 {
			t.Fatalf("outbox events = %d, want 1", len(drained))
		}
		if drained[0].EventType != payment.EventCaptured || drained[0].Key != "m1" {
			t.Errorf("outbox msg = (%s, %s), want (%s, m1)", drained[0].EventType, drained[0].Key, payment.EventCaptured)
		}
		var envJSON webhook.EventEnvelope
		if err := json.Unmarshal(drained[0].Payload, &envJSON); err != nil {
			t.Fatalf("unmarshal outbox payload: %v", err)
		}
		if envJSON.ID != drained[0].ID || envJSON.Type != payment.EventCaptured {
			t.Errorf("envelope = %+v", envJSON)
		}
	})

	t.Run("RollbackRevertsPaymentLedgerAndOutbox", func(t *testing.T) {
		env := newEnv(t)
		ctx := t.Context()
		svc := &payment.Service{
			Risk:     stubRisk{},
			Acquirer: stubAcquirer{},
			Ledger:   env.Ledger,
			Payments: env.Payments,
			Outbox:   env.Outbox,
			Tx:       env.Tx,
		}
		p, err := svc.Create(ctx, payment.CreateRequest{
			MerchantID: "m1", Amount: usd(1000), Source: "tok_ok", Capture: false, IdempotencyKey: "auth2",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := env.Outbox.Drain(ctx, 10, func(context.Context, []outbox.Message) error { return nil }); err != nil {
			t.Fatal(err)
		}

		abort := errors.New("abort transaction")
		err = env.Tx.Run(ctx, func(led ledger.Store, repo payment.Repository, ob outbox.Store) error {
			cp := *p
			if err := cp.Capture(usd(1000), time.Now()); err != nil {
				return err
			}
			if err := repo.Update(ctx, &cp); err != nil {
				return err
			}
			for _, a := range []ledger.Account{
				{ID: payment.ReceivableAccount(cp.Acquirer, money.USD), Type: ledger.Asset, Currency: money.USD},
				{ID: payment.PayableAccount(cp.MerchantID, money.USD), Type: ledger.Liability, Currency: money.USD},
			} {
				if err := led.CreateAccount(ctx, a); err != nil && !errors.Is(err, ledger.ErrAccountExists) {
					return err
				}
			}
			if _, err := led.Post(ctx, ledger.Entry{
				Description: "rolled back capture",
				Postings: []ledger.Posting{
					{Account: payment.ReceivableAccount(cp.Acquirer, money.USD), Amount: usd(1000)},
					{Account: payment.PayableAccount(cp.MerchantID, money.USD), Amount: usd(-1000)},
				},
			}); err != nil {
				return err
			}
			if err := ob.Append(ctx, outbox.Message{
				ID: "evt_aborted", Topic: payment.EventsTopic, Key: "m1",
				EventType: payment.EventCaptured, Payload: []byte(`{"id":"evt_aborted"}`),
			}); err != nil {
				return err
			}
			return abort
		})
		if !errors.Is(err, abort) {
			t.Fatalf("Tx.Run err = %v, want abort", err)
		}

		got, err := env.Payments.Get(ctx, "m1", p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != payment.StatusAuthorized || got.Version != p.Version {
			t.Errorf("payment after rollback = (%v v%d), want (authorized v%d)", got.Status, got.Version, p.Version)
		}
		if _, err := env.Ledger.Balance(ctx, payment.PayableAccount("m1", money.USD)); !errors.Is(err, ledger.ErrAccountNotFound) {
			t.Errorf("payable balance after rollback = %v, want ErrAccountNotFound", err)
		}
		if pend, err := env.Outbox.Pending(ctx); err != nil || pend != 0 {
			t.Errorf("outbox Pending after rollback = (%d, %v), want (0, nil)", pend, err)
		}
	})
}
