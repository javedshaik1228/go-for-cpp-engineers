// Package ledger is payd's double-entry ledger: every money movement is an
// Entry whose Postings sum to zero in each currency, and an account's
// balance is the sum of its postings.
//
// Store is the interface the rest of payd uses. MemStore implements it in
// memory and pgstore.Ledger in Postgres; storetest.Ledger checks that both
// keep the same contract.
package ledger

import (
	"context"
	"errors"
	"strconv"
	"time"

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
	if t.Valid() {
		return accountTypeNames[t]
	}
	return "AccountType(" + strconv.Itoa(int(t)) + ")"
}

// Valid reports whether t is one of the five account types.
func (t AccountType) Valid() bool { return t >= Asset && t <= Expense }

// DebitNormal reports whether the account's balance normally sits on the
// debit (positive) side: assets and expenses. Liabilities, equity and
// revenue are credit-normal and normally carry a negative balance here.
func (t AccountType) DebitNormal() bool { return t == Asset || t == Expense }

// Overdraws reports whether moving an account of this type from before to
// after overdraws it: after is past zero against the normal side, and the
// move went that way. An entry that improves an already-overdrawn account
// is not an overdraft.
func (t AccountType) Overdraws(before, after money.Amount) bool {
	if t.DebitNormal() {
		return after.Minor() < 0 && after.Minor() < before.Minor()
	}
	return after.Minor() > 0 && after.Minor() > before.Minor()
}

// Account is a ledger account. Each account holds a single currency.
type Account struct {
	ID       AccountID
	Type     AccountType
	Currency money.Currency
}

// Posting moves Amount into (positive, a debit) or out of (negative, a
// credit) one account. EntryID is set when the entry is posted.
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

	// NoOverdraft lists accounts this entry must not overdraw (see
	// AccountType.Overdraws). Post fails with ErrInsufficientFunds instead,
	// and the check and the write are atomic: two concurrent entries can't
	// both spend the same balance.
	NoOverdraft []AccountID
}

var (
	ErrAccountExists   = errors.New("ledger: account already exists")
	ErrAccountNotFound = errors.New("ledger: account not found")
	ErrInvalidAccount  = errors.New("ledger: invalid account")
	ErrEntryExists     = errors.New("ledger: entry already exists")
	ErrInvalidEntry    = errors.New("ledger: invalid entry")
	ErrUnbalanced      = errors.New("ledger: entry does not balance")
	// ErrInsufficientFunds: the entry would overdraw a NoOverdraft account.
	ErrInsufficientFunds = errors.New("ledger: insufficient funds")
)

// Store is a ledger. Implementations must be atomic per call: Post applies
// all of an entry's postings or none of them.
type Store interface {
	// CreateAccount adds an account with a zero balance.
	CreateAccount(ctx context.Context, a Account) error
	// Account returns the account with the given ID.
	Account(ctx context.Context, id AccountID) (Account, error)
	// Post validates and records an entry and returns the stored entry.
	Post(ctx context.Context, e Entry) (Entry, error)
	// Balance returns the sum of the account's postings.
	Balance(ctx context.Context, id AccountID) (money.Amount, error)
	// History returns up to limit of the account's postings, newest first.
	// limit <= 0 means no limit.
	History(ctx context.Context, id AccountID, limit int) ([]Posting, error)
}

// Totals sums posting amounts grouped by key(p), for example by currency or
// by account. It fails if a group mixes currencies or overflows.
func Totals[K comparable](ps []Posting, key func(Posting) K) (map[K]money.Amount, error) {
	out := make(map[K]money.Amount)
	for _, p := range ps {
		k := key(p)
		sum, ok := out[k]
		if !ok {
			sum = money.New(0, p.Amount.Currency())
		}
		sum, err := sum.Add(p.Amount)
		if err != nil {
			return nil, err
		}
		out[k] = sum
	}
	return out, nil
}
