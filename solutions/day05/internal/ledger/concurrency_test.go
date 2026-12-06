package ledger_test

import (
	"context"
	"sync"
	"testing"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
)

// Run with -race. Without the mutex this fails with "fatal error:
// concurrent map writes" or a DATA RACE report, depending on timing.
func TestMemStoreConcurrentPosts(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	const writers, perWriter = 32, 25

	var wg sync.WaitGroup
	for range writers {
		wg.Go(func() { // Go 1.25: Add(1), go, defer Done() in one call
			for range perWriter {
				if _, err := s.Post(ctx, capture()); err != nil {
					t.Error(err) // t.Error is safe from any goroutine; t.Fatal is not
					return
				}
			}
		})
	}
	// Readers run at the same time as the writers.
	for range 8 {
		wg.Go(func() {
			for range perWriter {
				if _, err := s.Balance(ctx, fees); err != nil {
					t.Error(err)
					return
				}
				if _, err := s.History(ctx, receivable, 10); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()

	n := int64(writers * perWriter)
	for id, want := range map[ledger.AccountID]money.Amount{
		receivable: jpy(10000 * n),
		payable:    jpy(-9700 * n),
		fees:       jpy(-300 * n),
	} {
		got, err := s.Balance(ctx, id)
		if err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v (lost updates?)", id, got, err, want)
		}
	}
	h, err := s.History(ctx, fees, 0)
	if err != nil || int64(len(h)) != n {
		t.Errorf("history has %d postings, %v; want %d", len(h), err, n)
	}
}
