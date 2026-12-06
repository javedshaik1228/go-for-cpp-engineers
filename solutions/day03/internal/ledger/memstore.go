package ledger

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"example.com/payd/internal/money"
)

// MemStore is an in-memory Store.
//
// It is NOT safe for concurrent use yet: Day 5 adds the mutex. Until then,
// use it from one goroutine only.
type MemStore struct {
	accounts map[AccountID]*account
	entryIDs map[string]struct{}
	now      func() time.Time
}

type account struct {
	Account
	balance  money.Amount
	postings []Posting // oldest first
}

var _ Store = (*MemStore)(nil) // compile-time check that MemStore implements Store

// NewMemStore returns an empty in-memory ledger.
func NewMemStore() *MemStore {
	return &MemStore{
		accounts: make(map[AccountID]*account),
		entryIDs: make(map[string]struct{}),
		now:      time.Now,
	}
}

func (s *MemStore) CreateAccount(_ context.Context, a Account) error {
	if a.ID == "" || !a.Type.valid() || a.Currency.IsZero() {
		return fmt.Errorf("%w: %+v", ErrInvalidAccount, a)
	}
	if _, ok := s.accounts[a.ID]; ok {
		return fmt.Errorf("%w: %s", ErrAccountExists, a.ID)
	}
	s.accounts[a.ID] = &account{Account: a, balance: money.New(0, a.Currency)}
	return nil
}

func (s *MemStore) Account(_ context.Context, id AccountID) (Account, error) {
	a, ok := s.accounts[id]
	if !ok {
		return Account{}, fmt.Errorf("%w: %s", ErrAccountNotFound, id)
	}
	return a.Account, nil
}

func (s *MemStore) Balance(_ context.Context, id AccountID) (money.Amount, error) {
	a, ok := s.accounts[id]
	if !ok {
		return money.Amount{}, fmt.Errorf("%w: %s", ErrAccountNotFound, id)
	}
	return a.balance, nil
}

func (s *MemStore) History(_ context.Context, id AccountID, limit int) ([]Posting, error) {
	a, ok := s.accounts[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrAccountNotFound, id)
	}
	n := len(a.postings)
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]Posting, 0, n)
	for _, p := range slices.Backward(a.postings) {
		if len(out) == n {
			break
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *MemStore) Post(_ context.Context, e Entry) (Entry, error) {
	if e.ID != "" {
		if _, ok := s.entryIDs[e.ID]; ok {
			return Entry{}, fmt.Errorf("%w: %s", ErrEntryExists, e.ID)
		}
	}
	if err := s.validate(e); err != nil {
		return Entry{}, err
	}

	// Compute every new balance before changing anything, so that a balance
	// overflow on the last posting can't leave the first ones applied.
	deltas, err := Totals(e.Postings, func(p Posting) AccountID { return p.Account })
	if err != nil {
		return Entry{}, fmt.Errorf("%w: %w", ErrInvalidEntry, err)
	}
	next := make(map[AccountID]money.Amount, len(deltas))
	for id, d := range deltas {
		b, err := s.accounts[id].balance.Add(d)
		if err != nil {
			return Entry{}, fmt.Errorf("ledger: balance of %s: %w", id, err)
		}
		next[id] = b
	}

	if e.ID == "" {
		id, err := uuid.NewV7()
		if err != nil {
			return Entry{}, fmt.Errorf("ledger: new entry ID: %w", err)
		}
		e.ID = id.String()
	}
	e.CreatedAt = s.now()
	e.Postings = slices.Clone(e.Postings) // never share the caller's backing array
	for i := range e.Postings {
		e.Postings[i].EntryID = e.ID
	}

	for id, b := range next {
		s.accounts[id].balance = b
	}
	for _, p := range e.Postings {
		a := s.accounts[p.Account]
		a.postings = append(a.postings, p)
	}
	s.entryIDs[e.ID] = struct{}{}

	e.Postings = slices.Clone(e.Postings) // and don't hand out the stored one either
	return e, nil
}

func (s *MemStore) validate(e Entry) error {
	if len(e.Postings) < 2 {
		return fmt.Errorf("%w: need at least 2 postings, got %d", ErrInvalidEntry, len(e.Postings))
	}
	for _, p := range e.Postings {
		a, ok := s.accounts[p.Account]
		if !ok {
			return fmt.Errorf("%w: %s", ErrAccountNotFound, p.Account)
		}
		if p.Amount.IsZero() {
			return fmt.Errorf("%w: zero posting to %s", ErrInvalidEntry, p.Account)
		}
		if c := p.Amount.Currency(); c != a.Currency {
			return fmt.Errorf("%w: %s posting to %s account %s", ErrInvalidEntry, c, a.Currency, a.ID)
		}
	}
	sums, err := Totals(e.Postings, func(p Posting) money.Currency { return p.Amount.Currency() })
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidEntry, err)
	}
	for c, sum := range sums {
		if !sum.IsZero() {
			return fmt.Errorf("%w: %s postings sum to %v", ErrUnbalanced, c, sum)
		}
	}
	return nil
}

// WithPostings returns a copy of e with extra postings appended. The result
// never shares a backing array with e.Postings.
func WithPostings(e Entry, extra ...Posting) Entry {
	e.Postings = slices.Concat(e.Postings, extra)
	return e
}
