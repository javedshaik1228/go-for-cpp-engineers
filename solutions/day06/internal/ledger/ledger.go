// Package ledger is payd's double-entry ledger: every money movement is an
// Entry whose Postings sum to zero in each currency, and an account's
// balance is the sum of its postings.
package ledger

import (
	"errors"
	"fmt"
	"iter"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"example.com/payd/internal/money"
)

// AccountID names an account, e.g. "merchant:m42:payable:JPY".
type AccountID string

// AccountType is the accounting classification of an account.
type AccountType uint8

// Account types. The zero value is deliberately invalid.
const (
	Asset AccountType = iota + 1
	Liability
	Equity
	Revenue
	Expense
)

var accountTypeNames = [...]string{
	Asset:     "asset",
	Liability: "liability",
	Equity:    "equity",
	Revenue:   "revenue",
	Expense:   "expense",
}

func (t AccountType) String() string {
	if t >= Asset && t <= Expense {
		return accountTypeNames[t]
	}
	return "AccountType(" + strconv.Itoa(int(t)) + ")"
}

// Account is a ledger account. Each account holds a single currency.
type Account struct {
	ID       AccountID
	Type     AccountType
	Currency money.Currency
}

// Posting moves Amount into (positive, a debit) or out of (negative, a
// credit) one account. EntryID is set by Post.
type Posting struct {
	EntryID string
	Account AccountID
	Amount  money.Amount
}

// Entry is one balanced money movement. Post assigns ID (a UUIDv7) when it's
// empty, and CreatedAt.
type Entry struct {
	ID          string
	Description string
	Postings    []Posting
	CreatedAt   time.Time
}

var (
	ErrAccountExists   = errors.New("ledger: account already exists")
	ErrAccountNotFound = errors.New("ledger: account not found")
	ErrInvalidAccount  = errors.New("ledger: invalid account")
	ErrEntryExists     = errors.New("ledger: entry already exists")
	ErrInvalidEntry    = errors.New("ledger: invalid entry")
	ErrUnbalanced      = errors.New("ledger: entry does not balance")
)

// Ledger is an in-memory ledger. It is not safe for concurrent use.
type Ledger struct {
	accounts map[AccountID]*account
	entryIDs map[string]struct{}
	now      func() time.Time
}

type account struct {
	Account
	balance  money.Amount
	postings []Posting // oldest first
}

// New returns an empty ledger.
func New() *Ledger {
	return &Ledger{
		accounts: make(map[AccountID]*account),
		entryIDs: make(map[string]struct{}),
		now:      time.Now,
	}
}

// CreateAccount adds an account with a zero balance.
func (l *Ledger) CreateAccount(a Account) error {
	if a.ID == "" || a.Type < Asset || a.Type > Expense || a.Currency.IsZero() {
		return fmt.Errorf("%w: %+v", ErrInvalidAccount, a)
	}
	if _, ok := l.accounts[a.ID]; ok {
		return fmt.Errorf("%w: %s", ErrAccountExists, a.ID)
	}
	l.accounts[a.ID] = &account{Account: a, balance: money.New(0, a.Currency)}
	return nil
}

// Account returns the account with the given ID.
func (l *Ledger) Account(id AccountID) (Account, error) {
	a, ok := l.accounts[id]
	if !ok {
		return Account{}, fmt.Errorf("%w: %s", ErrAccountNotFound, id)
	}
	return a.Account, nil
}

// Balance returns the sum of the account's postings.
func (l *Ledger) Balance(id AccountID) (money.Amount, error) {
	a, ok := l.accounts[id]
	if !ok {
		return money.Amount{}, fmt.Errorf("%w: %s", ErrAccountNotFound, id)
	}
	return a.balance, nil
}

// History yields the account's postings, oldest first. Unknown accounts
// have an empty history.
func (l *Ledger) History(id AccountID) iter.Seq[Posting] {
	return func(yield func(Posting) bool) {
		a, ok := l.accounts[id]
		if !ok {
			return
		}
		for _, p := range a.postings {
			if !yield(p) {
				return
			}
		}
	}
}

// Post validates and records an entry, and returns the stored entry. Either
// every posting is applied or, on error, none is.
func (l *Ledger) Post(e Entry) (Entry, error) {
	if e.ID != "" {
		if _, ok := l.entryIDs[e.ID]; ok {
			return Entry{}, fmt.Errorf("%w: %s", ErrEntryExists, e.ID)
		}
	}
	if err := l.validate(e); err != nil {
		return Entry{}, err
	}

	// Compute every new balance before changing anything, so that a balance
	// overflow on the last posting can't leave the first ones applied.
	next := make(map[AccountID]money.Amount, len(e.Postings))
	for _, p := range e.Postings {
		cur, ok := next[p.Account]
		if !ok {
			cur = l.accounts[p.Account].balance
		}
		sum, err := cur.Add(p.Amount)
		if err != nil {
			return Entry{}, fmt.Errorf("ledger: balance of %s: %w", p.Account, err)
		}
		next[p.Account] = sum
	}

	if e.ID == "" {
		id, err := uuid.NewV7()
		if err != nil {
			return Entry{}, fmt.Errorf("ledger: new entry ID: %w", err)
		}
		e.ID = id.String()
	}
	e.CreatedAt = l.now()
	// Clone: the ledger must never share a backing array with the caller.
	e.Postings = slices.Clone(e.Postings)
	for i := range e.Postings {
		e.Postings[i].EntryID = e.ID
	}

	for id, b := range next {
		l.accounts[id].balance = b
	}
	for _, p := range e.Postings {
		a := l.accounts[p.Account]
		a.postings = append(a.postings, p)
	}
	l.entryIDs[e.ID] = struct{}{}

	// Return another copy so the caller can't reach the stored postings.
	e.Postings = slices.Clone(e.Postings)
	return e, nil
}

// validate checks the entry's shape and that it balances per currency.
func (l *Ledger) validate(e Entry) error {
	if len(e.Postings) < 2 {
		return fmt.Errorf("%w: need at least 2 postings, got %d", ErrInvalidEntry, len(e.Postings))
	}
	sums := make(map[money.Currency]money.Amount, 1)
	for _, p := range e.Postings {
		a, ok := l.accounts[p.Account]
		if !ok {
			return fmt.Errorf("%w: %s", ErrAccountNotFound, p.Account)
		}
		if p.Amount.IsZero() {
			return fmt.Errorf("%w: zero posting to %s", ErrInvalidEntry, p.Account)
		}
		if c := p.Amount.Currency(); c != a.Currency {
			return fmt.Errorf("%w: %s posting to %s account %s", ErrInvalidEntry, c, a.Currency, a.ID)
		}
		c := p.Amount.Currency()
		sum, ok := sums[c]
		if !ok {
			sum = money.New(0, c)
		}
		sum, err := sum.Add(p.Amount)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidEntry, err)
		}
		sums[c] = sum
	}
	for c, sum := range sums {
		if !sum.IsZero() {
			return fmt.Errorf("%w: %s postings sum to %v", ErrUnbalanced, c, sum)
		}
	}
	return nil
}

// WithPostings returns a copy of e with extra postings appended. The result
// never shares a backing array with e.Postings, even when e.Postings has
// spare capacity.
func WithPostings(e Entry, extra ...Posting) Entry {
	e.Postings = slices.Concat(e.Postings, extra)
	return e
}
