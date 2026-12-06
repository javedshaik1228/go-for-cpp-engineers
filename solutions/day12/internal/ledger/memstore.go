package ledger

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"example.com/payd/internal/money"
)

// MemStore is an in-memory Store, safe for concurrent use.
//
// One RWMutex guards everything: reads (Account, Balance, History) share it,
// writes (CreateAccount, Post) take it exclusively. Post holds it across
// validation and application, which is what makes it atomic.
type MemStore struct {
	mu       sync.RWMutex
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
	if a.ID == "" || !a.Type.Valid() || a.Currency.IsZero() {
		return fmt.Errorf("%w: %+v", ErrInvalidAccount, a)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.accounts[a.ID]; ok {
		return fmt.Errorf("%w: %s", ErrAccountExists, a.ID)
	}
	s.accounts[a.ID] = &account{Account: a, balance: money.New(0, a.Currency)}
	return nil
}

func (s *MemStore) Account(_ context.Context, id AccountID) (Account, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.accounts[id]
	if !ok {
		return Account{}, fmt.Errorf("%w: %s", ErrAccountNotFound, id)
	}
	return a.Account, nil
}

func (s *MemStore) Balance(_ context.Context, id AccountID) (money.Amount, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a, ok := s.accounts[id]
	if !ok {
		return money.Amount{}, fmt.Errorf("%w: %s", ErrAccountNotFound, id)
	}
	return a.balance, nil
}

func (s *MemStore) History(_ context.Context, id AccountID, limit int) ([]Posting, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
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
	// The ID is generated outside the lock: it's the slowest step and needs
	// no shared state.
	generated := e.ID == ""
	if generated {
		id, err := uuid.NewV7()
		if err != nil {
			return Entry{}, fmt.Errorf("ledger: new entry ID: %w", err)
		}
		e.ID = id.String()
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if !generated {
		if _, ok := s.entryIDs[e.ID]; ok {
			return Entry{}, fmt.Errorf("%w: %s", ErrEntryExists, e.ID)
		}
	}
	// pend holds each touched account and its balance after this entry.
	// Entries touch a handful of accounts, so a fixed-size array on the stack
	// replaces the two maps the Day 3 version allocated on every call.
	var buf [8]pending
	pend, err := s.validate(e, buf[:0])
	if err != nil {
		return Entry{}, err
	}

	e.CreatedAt = s.now()

	// Allocation 2: one copy of the postings, returned to the caller. The
	// per-account history stores Posting values, so nothing in the store
	// shares this backing array (or the caller's).
	out := make([]Posting, len(e.Postings))
	for i, p := range e.Postings {
		p.EntryID = e.ID
		out[i] = p
		a := p.account(s)
		a.postings = append(a.postings, p) // amortized: grows by doubling
	}
	for _, pd := range pend {
		pd.acct.balance = pd.next
	}
	s.entryIDs[e.ID] = struct{}{}

	e.Postings = out
	return e, nil
}

// pending is an account touched by an entry and its balance afterwards.
type pending struct {
	acct *account
	next money.Amount
}

// currencySum is a running per-currency total during validation.
type currencySum struct {
	currency money.Currency
	sum      money.Amount
}

func (p Posting) account(s *MemStore) *account { return s.accounts[p.Account] }

// validate checks the entry and returns, appended to pend, every touched
// account with its balance after the entry. Nothing is modified.
func (s *MemStore) validate(e Entry, pend []pending) ([]pending, error) {
	if len(e.Postings) < 2 {
		return nil, fmt.Errorf("%w: need at least 2 postings, got %d", ErrInvalidEntry, len(e.Postings))
	}
	var sumsBuf [4]currencySum
	sums := sumsBuf[:0]

	for _, p := range e.Postings {
		a, ok := s.accounts[p.Account]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrAccountNotFound, p.Account)
		}
		if p.Amount.IsZero() {
			return nil, fmt.Errorf("%w: zero posting to %s", ErrInvalidEntry, p.Account)
		}
		c := p.Amount.Currency()
		if c != a.Currency {
			return nil, fmt.Errorf("%w: %s posting to %s account %s", ErrInvalidEntry, c, a.Currency, a.ID)
		}

		// Per-currency sum: a linear scan beats a map for one or two keys.
		i := 0
		for i < len(sums) && sums[i].currency != c {
			i++
		}
		if i == len(sums) {
			sums = append(sums, currencySum{currency: c, sum: money.New(0, c)})
		}
		sum, err := sums[i].sum.Add(p.Amount)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidEntry, err)
		}
		sums[i].sum = sum

		// The account's balance after this posting.
		j := 0
		for j < len(pend) && pend[j].acct != a {
			j++
		}
		if j == len(pend) {
			pend = append(pend, pending{acct: a, next: a.balance})
		}
		next, err := pend[j].next.Add(p.Amount)
		if err != nil {
			return nil, fmt.Errorf("ledger: balance of %s: %w", a.ID, err)
		}
		pend[j].next = next
	}
	for _, cs := range sums {
		if !cs.sum.IsZero() {
			return nil, fmt.Errorf("%w: %s postings sum to %v", ErrUnbalanced, cs.currency, cs.sum)
		}
	}
	// The overdraft check runs under the same write lock as the update, so
	// no other Post can spend the balance between the check and the write.
	for _, id := range e.NoOverdraft {
		for _, pd := range pend {
			if pd.acct.ID == id && pd.acct.Type.Overdraws(pd.acct.balance, pd.next) {
				return nil, fmt.Errorf("%w: %s would go to %v", ErrInsufficientFunds, id, pd.next)
			}
		}
	}
	return pend, nil
}

// WithPostings returns a copy of e with extra postings appended. The result
// never shares a backing array with e.Postings.
func WithPostings(e Entry, extra ...Posting) Entry {
	e.Postings = slices.Concat(e.Postings, extra)
	return e
}

type acctSnapshot struct {
	acct      *account
	balance   money.Amount
	postingsN int
}

// Snapshot captures the store's current state and returns a restore function
// that rolls back subsequent mutations.
func (s *MemStore) Snapshot() func() {
	s.mu.RLock()
	defer s.mu.RUnlock()
	accounts := make(map[AccountID]*account, len(s.accounts))
	saved := make([]acctSnapshot, 0, len(s.accounts))
	for id, a := range s.accounts {
		accounts[id] = a
		saved = append(saved, acctSnapshot{
			acct:      a,
			balance:   a.balance,
			postingsN: len(a.postings),
		})
	}
	entryIDs := maps.Clone(s.entryIDs)
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, sv := range saved {
			sv.acct.balance = sv.balance
			clear(sv.acct.postings[sv.postingsN:])
			sv.acct.postings = sv.acct.postings[:sv.postingsN]
		}
		s.accounts = accounts
		s.entryIDs = entryIDs
	}
}
