// Package storetest is the contract every ledger.Store and
// payment.Repository must keep, written as tests. MemStore and the
// Postgres stores both run it, so "passes in memory" and "passes in
// Postgres" mean the same thing.
//
// It's the Go version of a typed test suite in GoogleTest: one set of
// cases, instantiated per implementation.
package storetest

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
	"example.com/payd/internal/payment"
)

func usd(n int64) money.Amount { return money.New(n, money.USD) }

// Ledger runs the ledger.Store contract. newStore must return an empty
// store; it's called once per subtest.
func Ledger(t *testing.T, newStore func(t *testing.T) ledger.Store) {
	t.Run("CreateAccount", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		a := ledger.Account{ID: "cash", Type: ledger.Asset, Currency: money.USD}
		if err := s.CreateAccount(ctx, a); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateAccount(ctx, a); !errors.Is(err, ledger.ErrAccountExists) {
			t.Errorf("duplicate: error = %v, want ErrAccountExists", err)
		}
		for name, bad := range map[string]ledger.Account{
			"no ID":       {Type: ledger.Asset, Currency: money.USD},
			"bad type":    {ID: "x", Type: 99, Currency: money.USD},
			"no currency": {ID: "x", Type: ledger.Asset},
		} {
			if err := s.CreateAccount(ctx, bad); !errors.Is(err, ledger.ErrInvalidAccount) {
				t.Errorf("%s: error = %v, want ErrInvalidAccount", name, err)
			}
		}
		got, err := s.Account(ctx, "cash")
		if err != nil || got != a {
			t.Errorf("Account = %+v, %v; want %+v", got, err, a)
		}
		if _, err := s.Account(ctx, "nope"); !errors.Is(err, ledger.ErrAccountNotFound) {
			t.Errorf("unknown account: error = %v", err)
		}
		if _, err := s.Balance(ctx, "nope"); !errors.Is(err, ledger.ErrAccountNotFound) {
			t.Errorf("unknown balance: error = %v", err)
		}
	})

	t.Run("PostAndBalance", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		accounts(t, s, "cash", ledger.Asset, "revenue", ledger.Revenue)
		e, err := s.Post(ctx, entry("", "cash", 500, "revenue", -500))
		if err != nil {
			t.Fatal(err)
		}
		if e.ID == "" || e.CreatedAt.IsZero() {
			t.Errorf("Post returned ID %q, CreatedAt %v; want both set", e.ID, e.CreatedAt)
		}
		for _, p := range e.Postings {
			if p.EntryID != e.ID {
				t.Errorf("posting EntryID = %q, want %q", p.EntryID, e.ID)
			}
		}
		wantBalance(t, s, "cash", 500)
		wantBalance(t, s, "revenue", -500)
	})

	t.Run("DuplicateEntryID", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		accounts(t, s, "cash", ledger.Asset, "revenue", ledger.Revenue)
		if e, err := s.Post(ctx, entry("entry-1", "cash", 100, "revenue", -100)); err != nil || e.ID != "entry-1" {
			t.Fatalf("Post = %q, %v; want entry-1", e.ID, err)
		}
		if _, err := s.Post(ctx, entry("entry-1", "cash", 100, "revenue", -100)); !errors.Is(err, ledger.ErrEntryExists) {
			t.Errorf("second Post: error = %v, want ErrEntryExists", err)
		}
		wantBalance(t, s, "cash", 100) // the duplicate changed nothing
	})

	t.Run("RejectsBadEntriesAtomically", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		accounts(t, s, "cash", ledger.Asset, "revenue", ledger.Revenue)
		if err := s.CreateAccount(ctx, ledger.Account{ID: "yen", Type: ledger.Asset, Currency: money.JPY}); err != nil {
			t.Fatal(err)
		}
		jpy := money.New(100, money.JPY)
		jpyNeg := money.New(-100, money.JPY)
		for name, tt := range map[string]struct {
			e    ledger.Entry
			want error
		}{
			"one posting":       {entry("", "cash", 100), ledger.ErrInvalidEntry},
			"zero posting":      {entry("", "cash", 0, "revenue", 0), ledger.ErrInvalidEntry},
			"unbalanced":        {entry("", "cash", 100, "revenue", -99), ledger.ErrUnbalanced},
			"unknown account":   {entry("", "cash", 100, "nope", -100), ledger.ErrAccountNotFound},
			"currency mismatch": {ledger.Entry{Postings: []ledger.Posting{{Account: "cash", Amount: jpy}, {Account: "yen", Amount: jpyNeg}}}, ledger.ErrInvalidEntry},
		} {
			if _, err := s.Post(ctx, tt.e); !errors.Is(err, tt.want) {
				t.Errorf("%s: error = %v, want %v", name, err, tt.want)
			}
		}
		// Nothing above may have half-applied.
		wantBalance(t, s, "cash", 0)
		wantBalance(t, s, "revenue", 0)
		if h, err := s.History(ctx, "cash", 0); err != nil || len(h) != 0 {
			t.Errorf("History after rejected entries = %v, %v; want empty", h, err)
		}
	})

	t.Run("HistoryNewestFirst", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		accounts(t, s, "cash", ledger.Asset, "revenue", ledger.Revenue, "idle", ledger.Asset)
		for i, id := range []string{"e1", "e2", "e3"} {
			if _, err := s.Post(ctx, entry(id, "cash", int64(i+1), "revenue", -int64(i+1))); err != nil {
				t.Fatal(err)
			}
		}
		h, err := s.History(ctx, "cash", 0)
		if err != nil || len(h) != 3 || h[0].EntryID != "e3" || h[2].EntryID != "e1" || h[0].Amount != usd(3) {
			t.Fatalf("History(cash, 0) = %+v, %v; want e3, e2, e1", h, err)
		}
		if h, err := s.History(ctx, "cash", 2); err != nil || len(h) != 2 || h[1].EntryID != "e2" {
			t.Errorf("History(cash, 2) = %+v, %v; want e3, e2", h, err)
		}
		if h, err := s.History(ctx, "idle", 0); err != nil || len(h) != 0 {
			t.Errorf("History(idle) = %v, %v; want empty", h, err)
		}
		if _, err := s.History(ctx, "nope", 0); !errors.Is(err, ledger.ErrAccountNotFound) {
			t.Errorf("History(nope): error = %v", err)
		}
	})

	t.Run("NoOverdraft", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		// wallet is a liability: we owe its owner, so its balance is
		// negative and "overdrawn" means above zero.
		accounts(t, s, "cash", ledger.Asset, "wallet", ledger.Liability, "float", ledger.Asset)
		mustPost(t, s, entry("", "cash", 100, "wallet", -100))

		spend := func(n int64) error {
			e := entry("", "wallet", n, "cash", -n)
			e.NoOverdraft = []ledger.AccountID{"wallet"}
			_, err := s.Post(ctx, e)
			return err
		}
		if err := spend(60); err != nil {
			t.Fatalf("spend 60 of 100: %v", err)
		}
		if err := spend(60); !errors.Is(err, ledger.ErrInsufficientFunds) {
			t.Errorf("spend 60 of 40: error = %v, want ErrInsufficientFunds", err)
		}
		wantBalance(t, s, "wallet", -40)
		if err := spend(40); err != nil {
			t.Errorf("spend exactly the balance: %v", err)
		}

		// A debit-normal account overdraws below zero.
		e := entry("", "float", -1, "cash", 1)
		e.NoOverdraft = []ledger.AccountID{"float"}
		if _, err := s.Post(ctx, e); !errors.Is(err, ledger.ErrInsufficientFunds) {
			t.Errorf("asset below zero: error = %v, want ErrInsufficientFunds", err)
		}

		// Moving an overdrawn account back towards zero is always allowed.
		mustPost(t, s, entry("", "wallet", 50, "cash", -50)) // no guard: wallet at +50
		e = entry("", "cash", 20, "wallet", -20)
		e.NoOverdraft = []ledger.AccountID{"wallet"}
		if _, err := s.Post(ctx, e); err != nil {
			t.Errorf("deposit into an overdrawn account: %v", err)
		}
		wantBalance(t, s, "wallet", 30)
	})

	t.Run("ConcurrentDebitsNeverOverdraw", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		accounts(t, s, "cash", ledger.Asset, "wallet", ledger.Liability, "payouts", ledger.Liability)
		mustPost(t, s, entry("", "cash", 1000, "wallet", -1000))

		// 50 debits of 100 against a balance of 1000, all at once.
		var ok, refused atomic.Int64
		var wg sync.WaitGroup
		for range 50 {
			wg.Go(func() {
				e := entry("", "wallet", 100, "payouts", -100)
				e.NoOverdraft = []ledger.AccountID{"wallet"}
				_, err := s.Post(ctx, e)
				switch {
				case err == nil:
					ok.Add(1)
				case errors.Is(err, ledger.ErrInsufficientFunds):
					refused.Add(1)
				default:
					t.Errorf("Post: %v", err)
				}
			})
		}
		wg.Wait()
		if ok.Load() != 10 || refused.Load() != 40 {
			t.Errorf("%d debits succeeded and %d were refused; want 10 and 40", ok.Load(), refused.Load())
		}
		wantBalance(t, s, "wallet", 0)
		wantSumOfHistory(t, s, "wallet")
	})

	t.Run("OppositeOrderNoDeadlock", func(t *testing.T) {
		s, ctx := newStore(t), t.Context()
		accounts(t, s, "a", ledger.Asset, "b", ledger.Asset)
		// Half the goroutines move a->b and half b->a, listing the
		// postings in opposite orders. A store that locks accounts in
		// posting order deadlocks here.
		var wg sync.WaitGroup
		for g := range 16 {
			wg.Go(func() {
				for range 10 {
					e := entry("", "a", 1, "b", -1)
					if g%2 == 1 {
						e = entry("", "b", 1, "a", -1)
					}
					if _, err := s.Post(ctx, e); err != nil {
						t.Errorf("Post: %v", err)
						return
					}
				}
			})
		}
		wg.Wait()
		wantBalance(t, s, "a", 0)
		wantBalance(t, s, "b", 0)
		wantSumOfHistory(t, s, "a")
	})
}

// Payments runs the payment.Repository contract. newRepo must return an
// empty repository; it's called once per subtest.
func Payments(t *testing.T, newRepo func(t *testing.T) payment.Repository) {
	t.Run("CreateGet", func(t *testing.T) {
		r, ctx := newRepo(t), t.Context()
		p := capturedPayment(t, "pay_1", "m1")
		if err := r.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
		if p.Version != 1 {
			t.Errorf("Version after Create = %d, want 1", p.Version)
		}
		want := *p
		p.FailureReason = "changed after Create" // the store must hold its own copy

		got, err := r.Get(ctx, "m1", "pay_1")
		if err != nil {
			t.Fatal(err)
		}
		samePayment(t, got, &want)

		if _, err := r.Get(ctx, "m2", "pay_1"); !errors.Is(err, payment.ErrNotFound) {
			t.Errorf("another merchant's payment: error = %v, want ErrNotFound", err)
		}
		if _, err := r.Get(ctx, "m1", "nope"); !errors.Is(err, payment.ErrNotFound) {
			t.Errorf("unknown payment: error = %v, want ErrNotFound", err)
		}
		if err := r.Create(ctx, capturedPayment(t, "pay_1", "m1")); !errors.Is(err, payment.ErrExists) {
			t.Errorf("duplicate Create: error = %v, want ErrExists", err)
		}
	})

	t.Run("UpdateBumpsVersion", func(t *testing.T) {
		r, ctx := newRepo(t), t.Context()
		if err := r.Create(ctx, capturedPayment(t, "pay_1", "m1")); err != nil {
			t.Fatal(err)
		}
		p, _ := r.Get(ctx, "m1", "pay_1")
		if err := p.Refund(usd(400), at(2)); err != nil {
			t.Fatal(err)
		}
		if err := r.Update(ctx, p); err != nil {
			t.Fatal(err)
		}
		if p.Version != 2 {
			t.Errorf("Version after Update = %d, want 2", p.Version)
		}
		got, _ := r.Get(ctx, "m1", "pay_1")
		samePayment(t, got, p)
	})

	t.Run("StaleUpdateConflicts", func(t *testing.T) {
		r, ctx := newRepo(t), t.Context()
		if err := r.Create(ctx, capturedPayment(t, "pay_1", "m1")); err != nil {
			t.Fatal(err)
		}
		a, _ := r.Get(ctx, "m1", "pay_1")
		b, _ := r.Get(ctx, "m1", "pay_1")
		if err := a.Refund(usd(100), at(2)); err != nil {
			t.Fatal(err)
		}
		if err := r.Update(ctx, a); err != nil {
			t.Fatal(err)
		}
		if err := b.Refund(usd(200), at(3)); err != nil {
			t.Fatal(err)
		}
		if err := r.Update(ctx, b); !errors.Is(err, payment.ErrConflict) {
			t.Fatalf("stale Update: error = %v, want ErrConflict", err)
		}
		if b.Version != 1 {
			t.Errorf("a failed Update changed Version to %d", b.Version)
		}
		got, _ := r.Get(ctx, "m1", "pay_1")
		if got.Refunded != usd(100) {
			t.Errorf("Refunded = %v, want the first writer's 100", got.Refunded)
		}
	})

	t.Run("UpdateMissing", func(t *testing.T) {
		r := newRepo(t)
		p := capturedPayment(t, "pay_404", "m1")
		p.Version = 1
		if err := r.Update(t.Context(), p); !errors.Is(err, payment.ErrNotFound) {
			t.Errorf("Update of a missing payment: error = %v, want ErrNotFound", err)
		}
	})

	t.Run("ConcurrentUpdatesOneWins", func(t *testing.T) {
		r, ctx := newRepo(t), t.Context()
		if err := r.Create(ctx, capturedPayment(t, "pay_1", "m1")); err != nil {
			t.Fatal(err)
		}
		base, _ := r.Get(ctx, "m1", "pay_1")
		var won, lost atomic.Int64
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				p := *base // every writer starts from the same version
				if err := p.Refund(usd(10), at(2)); err != nil {
					t.Error(err)
					return
				}
				switch err := r.Update(ctx, &p); {
				case err == nil:
					won.Add(1)
				case errors.Is(err, payment.ErrConflict):
					lost.Add(1)
				default:
					t.Errorf("Update: %v", err)
				}
			})
		}
		wg.Wait()
		if won.Load() != 1 || lost.Load() != 9 {
			t.Errorf("%d updates won and %d lost; want 1 and 9", won.Load(), lost.Load())
		}
	})
}

// ---- helpers ------------------------------------------------------------------

// at returns a fixed time with microsecond precision, the most Postgres
// keeps, so round trips compare equal.
func at(min int) time.Time {
	return time.Date(2026, 11, 29, 9, min, 0, 123456000, time.UTC)
}

func capturedPayment(t *testing.T, id, merchantID string) *payment.Payment {
	t.Helper()
	p, err := payment.New(id, merchantID, usd(1000), at(0))
	if err != nil {
		t.Fatal(err)
	}
	p.Source, p.RiskScore = "tok_ok", 7
	if err := p.Authorize(at(1)); err != nil {
		t.Fatal(err)
	}
	p.Acquirer, p.AcquirerRef = "a1", "ref_123"
	if err := p.Capture(usd(1000), at(1)); err != nil {
		t.Fatal(err)
	}
	return p
}

func samePayment(t *testing.T, got, want *payment.Payment) {
	t.Helper()
	g, w := *got, *want
	for _, p := range []*payment.Payment{&g, &w} { // compare instants, not locations
		p.CreatedAt, p.UpdatedAt = p.CreatedAt.UTC(), p.UpdatedAt.UTC()
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("payment round trip:\n got %+v\nwant %+v", g, w)
	}
}

// accounts creates USD accounts from (id, type) pairs.
func accounts(t *testing.T, s ledger.Store, pairs ...any) {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		a := ledger.Account{ID: ledger.AccountID(pairs[i].(string)), Type: pairs[i+1].(ledger.AccountType), Currency: money.USD}
		if err := s.CreateAccount(t.Context(), a); err != nil {
			t.Fatal(err)
		}
	}
}

// entry builds a USD entry from (account, amount) pairs.
func entry(id string, pairs ...any) ledger.Entry {
	e := ledger.Entry{ID: id, Description: "test"}
	for i := 0; i+1 < len(pairs); i += 2 {
		e.Postings = append(e.Postings, ledger.Posting{
			Account: ledger.AccountID(pairs[i].(string)), Amount: usd(toInt(pairs[i+1])),
		})
	}
	return e
}

func toInt(v any) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int64:
		return n
	}
	panic("storetest: amount must be int or int64")
}

func mustPost(t *testing.T, s ledger.Store, e ledger.Entry) {
	t.Helper()
	if _, err := s.Post(t.Context(), e); err != nil {
		t.Fatal(err)
	}
}

func wantBalance(t *testing.T, s ledger.Store, id ledger.AccountID, want int64) {
	t.Helper()
	got, err := s.Balance(t.Context(), id)
	if err != nil || got != usd(want) {
		t.Errorf("Balance(%s) = %v, %v; want %d", id, got, err, want)
	}
}

// wantSumOfHistory checks the invariant behind every balance: it's the
// sum of the account's postings.
func wantSumOfHistory(t *testing.T, s ledger.Store, id ledger.AccountID) {
	t.Helper()
	h, err := s.History(t.Context(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	sum := usd(0)
	for _, p := range h {
		if sum, err = sum.Add(p.Amount); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := s.Balance(t.Context(), id); b != sum {
		t.Errorf("Balance(%s) = %v but its postings sum to %v", id, b, sum)
	}
}
