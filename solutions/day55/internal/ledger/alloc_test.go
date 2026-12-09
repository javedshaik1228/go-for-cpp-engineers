package ledger_test

import (
	"context"
	"testing"
)

// TestPostAllocationBudget pins Post's allocation count. Day 3's version
// made 8 allocations per call; today's budget is 3:
//
//  1. the returned copy of the postings (make in Post),
//  2. the entry ID string (uuid.UUID.String),
//  3. one inside github.com/google/uuid: NewRandomFromReader passes uuid[:]
//     to an io.Reader interface, so the 16-byte array escapes. A heap
//     profile (-memprofile, then pprof -sample_index=alloc_objects) shows it.
//
// Per-account history slices grow by doubling, so after warm-up their
// growth averages out below one allocation per call.
//
// If this fails after a change, run
//
//	go test -run '^$' -bench Post -benchmem ./internal/ledger
//	go build -gcflags=-m ./internal/ledger 2>&1 | grep memstore.go
//
// to find what started escaping.
func TestPostAllocationBudget(t *testing.T) {
	if testing.Short() {
		t.Skip("allocation counts are noisy under -short runs on loaded machines")
	}
	s := newStore(t)
	ctx := context.Background()
	e := capture()
	for range 1000 { // warm up the per-account slices
		if _, err := s.Post(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	const budget = 3
	allocs := testing.AllocsPerRun(200, func() {
		if _, err := s.Post(ctx, e); err != nil {
			t.Fatal(err)
		}
	})
	if allocs > budget {
		t.Errorf("Post made %v allocations per call, budget is %d", allocs, budget)
	}
}

// Balance is a map lookup and a copy of a small value: zero allocations.
func TestBalanceAllocationBudget(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	allocs := testing.AllocsPerRun(200, func() {
		if _, err := s.Balance(ctx, fees); err != nil {
			t.Fatal(err)
		}
	})
	if allocs != 0 {
		t.Errorf("Balance made %v allocations per call, want 0", allocs)
	}
}
