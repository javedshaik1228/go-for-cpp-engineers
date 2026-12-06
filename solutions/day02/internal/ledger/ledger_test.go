package ledger_test

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
)

// newLedger returns a ledger with three JPY accounts and one USD account,
// laid out like a captured card payment: the acquirer owes us (asset), we owe
// the merchant (liability), and we keep a fee (revenue).
func newLedger(t testing.TB) *ledger.Ledger {
	t.Helper()
	l := ledger.New()
	for _, a := range []ledger.Account{
		{ID: "acquirer:a1:receivable:JPY", Type: ledger.Asset, Currency: money.JPY},
		{ID: "merchant:m42:payable:JPY", Type: ledger.Liability, Currency: money.JPY},
		{ID: "revenue:fees:JPY", Type: ledger.Revenue, Currency: money.JPY},
		{ID: "merchant:m42:payable:USD", Type: ledger.Liability, Currency: money.USD},
	} {
		if err := l.CreateAccount(a); err != nil {
			t.Fatalf("CreateAccount(%s): %v", a.ID, err)
		}
	}
	return l
}

func jpy(n int64) money.Amount { return money.New(n, money.JPY) }

// capture is the entry for a captured ¥10,000 payment with a 3% fee.
func capture() ledger.Entry {
	return ledger.Entry{
		Description: "capture pay_1",
		Postings: []ledger.Posting{
			{Account: "acquirer:a1:receivable:JPY", Amount: jpy(10000)},
			{Account: "merchant:m42:payable:JPY", Amount: jpy(-9700)},
			{Account: "revenue:fees:JPY", Amount: jpy(-300)},
		},
	}
}

func balance(t *testing.T, l *ledger.Ledger, id ledger.AccountID) money.Amount {
	t.Helper()
	b, err := l.Balance(id)
	if err != nil {
		t.Fatalf("Balance(%s): %v", id, err)
	}
	return b
}

func TestAccountTypeString(t *testing.T) {
	want := map[ledger.AccountType]string{
		ledger.Asset:     "asset",
		ledger.Liability: "liability",
		ledger.Equity:    "equity",
		ledger.Revenue:   "revenue",
		ledger.Expense:   "expense",
	}
	for typ, s := range want {
		if typ.String() != s {
			t.Errorf("%d.String() = %q, want %q", typ, typ.String(), s)
		}
	}
	if got := ledger.AccountType(0).String(); got != "AccountType(0)" {
		t.Errorf("AccountType(0).String() = %q, want %q", got, "AccountType(0)")
	}
}

func TestCreateAccount(t *testing.T) {
	l := newLedger(t)

	got, err := l.Account("revenue:fees:JPY")
	if err != nil {
		t.Fatalf("Account: %v", err)
	}
	if got.Type != ledger.Revenue || got.Currency != money.JPY {
		t.Errorf("Account = %+v", got)
	}
	if b := balance(t, l, "revenue:fees:JPY"); b != jpy(0) {
		t.Errorf("new account balance = %v, want JPY 0", b)
	}

	err = l.CreateAccount(ledger.Account{ID: "revenue:fees:JPY", Type: ledger.Revenue, Currency: money.JPY})
	if !errors.Is(err, ledger.ErrAccountExists) {
		t.Errorf("duplicate CreateAccount error = %v, want ErrAccountExists", err)
	}

	for name, a := range map[string]ledger.Account{
		"empty ID":    {Type: ledger.Asset, Currency: money.USD},
		"no type":     {ID: "x", Currency: money.USD},
		"bad type":    {ID: "x", Type: 99, Currency: money.USD},
		"no currency": {ID: "x", Type: ledger.Asset},
	} {
		if err := l.CreateAccount(a); !errors.Is(err, ledger.ErrInvalidAccount) {
			t.Errorf("%s: error = %v, want ErrInvalidAccount", name, err)
		}
	}

	if _, err := l.Account("nope"); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Errorf("Account(nope) error = %v, want ErrAccountNotFound", err)
	}
	if _, err := l.Balance("nope"); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Errorf("Balance(nope) error = %v, want ErrAccountNotFound", err)
	}
}

func TestPost(t *testing.T) {
	l := newLedger(t)
	before := time.Now()

	e, err := l.Post(capture())
	if err != nil {
		t.Fatalf("Post: %v", err)
	}

	id, err := uuid.Parse(e.ID)
	if err != nil || id.Version() != 7 {
		t.Errorf("entry ID %q should be a UUIDv7 (err %v)", e.ID, err)
	}
	if e.CreatedAt.Before(before) || e.CreatedAt.After(time.Now()) {
		t.Errorf("CreatedAt = %v, want the time of Post", e.CreatedAt)
	}
	for _, p := range e.Postings {
		if p.EntryID != e.ID {
			t.Errorf("posting %+v: EntryID = %q, want %q", p, p.EntryID, e.ID)
		}
	}

	if b := balance(t, l, "acquirer:a1:receivable:JPY"); b != jpy(10000) {
		t.Errorf("receivable = %v, want JPY 10000", b)
	}
	if b := balance(t, l, "merchant:m42:payable:JPY"); b != jpy(-9700) {
		t.Errorf("payable = %v, want JPY -9700", b)
	}
	if b := balance(t, l, "revenue:fees:JPY"); b != jpy(-300) {
		t.Errorf("fees = %v, want JPY -300", b)
	}
}

func TestPostKeepsCallerID(t *testing.T) {
	l := newLedger(t)
	in := capture()
	in.ID = "entry-from-caller"
	e, err := l.Post(in)
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	if e.ID != "entry-from-caller" {
		t.Errorf("ID = %q, want the caller's ID", e.ID)
	}
	if _, err := l.Post(in); !errors.Is(err, ledger.ErrEntryExists) {
		t.Errorf("second Post with the same ID: error = %v, want ErrEntryExists", err)
	}
}

func TestPostRejects(t *testing.T) {
	usd := func(n int64) money.Amount { return money.New(n, money.USD) }
	tests := []struct {
		name     string
		postings []ledger.Posting
		want     error
	}{
		{"no postings", nil, ledger.ErrInvalidEntry},
		{"one posting", []ledger.Posting{{Account: "revenue:fees:JPY", Amount: jpy(1)}}, ledger.ErrInvalidEntry},
		{"zero amount", []ledger.Posting{
			{Account: "acquirer:a1:receivable:JPY", Amount: jpy(0)},
			{Account: "revenue:fees:JPY", Amount: jpy(0)},
		}, ledger.ErrInvalidEntry},
		{"unknown account", []ledger.Posting{
			{Account: "acquirer:a1:receivable:JPY", Amount: jpy(5)},
			{Account: "nope", Amount: jpy(-5)},
		}, ledger.ErrAccountNotFound},
		{"currency differs from account", []ledger.Posting{
			{Account: "acquirer:a1:receivable:JPY", Amount: usd(5)},
			{Account: "merchant:m42:payable:USD", Amount: usd(-5)},
		}, ledger.ErrInvalidEntry},
		{"unbalanced", []ledger.Posting{
			{Account: "acquirer:a1:receivable:JPY", Amount: jpy(10000)},
			{Account: "merchant:m42:payable:JPY", Amount: jpy(-9000)},
		}, ledger.ErrUnbalanced},
		{"balanced in total but not per currency", []ledger.Posting{
			{Account: "acquirer:a1:receivable:JPY", Amount: jpy(5)},
			{Account: "merchant:m42:payable:USD", Amount: usd(-5)},
		}, ledger.ErrUnbalanced},
		{"sum overflows", []ledger.Posting{
			{Account: "acquirer:a1:receivable:JPY", Amount: jpy(math.MaxInt64)},
			{Account: "acquirer:a1:receivable:JPY", Amount: jpy(math.MaxInt64)},
			{Account: "merchant:m42:payable:JPY", Amount: jpy(-1)},
		}, money.ErrOverflow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := newLedger(t)
			_, err := l.Post(ledger.Entry{Postings: tt.postings})
			if !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			// A rejected entry changes nothing.
			for _, id := range []ledger.AccountID{"acquirer:a1:receivable:JPY", "merchant:m42:payable:JPY", "revenue:fees:JPY"} {
				if b := balance(t, l, id); !b.IsZero() {
					t.Errorf("%s balance = %v after a rejected entry", id, b)
				}
			}
		})
	}
}

func TestPostIsAllOrNothingOnBalanceOverflow(t *testing.T) {
	l := newLedger(t)
	big := ledger.Entry{Postings: []ledger.Posting{
		{Account: "acquirer:a1:receivable:JPY", Amount: jpy(math.MaxInt64)},
		{Account: "merchant:m42:payable:JPY", Amount: jpy(-math.MaxInt64)},
	}}
	if _, err := l.Post(big); err != nil {
		t.Fatalf("first Post: %v", err)
	}
	// The entry balances, but the receivable balance would overflow.
	if _, err := l.Post(capture()); !errors.Is(err, money.ErrOverflow) {
		t.Fatalf("error = %v, want money.ErrOverflow", err)
	}
	if b := balance(t, l, "revenue:fees:JPY"); !b.IsZero() {
		t.Errorf("fees = %v: a failed Post must not apply any posting", b)
	}
	if b := balance(t, l, "merchant:m42:payable:JPY"); b != jpy(-math.MaxInt64) {
		t.Errorf("payable = %v: a failed Post must not apply any posting", b)
	}
}

// The ledger must not share memory with the caller's slices: changing a
// slice after Post, or the returned entry, must not change the ledger.
func TestPostCopiesPostings(t *testing.T) {
	l := newLedger(t)
	in := capture()
	out, err := l.Post(in)
	if err != nil {
		t.Fatalf("Post: %v", err)
	}

	in.Postings[0].Amount = jpy(1)
	out.Postings[1].Amount = jpy(1)

	for p := range l.History("acquirer:a1:receivable:JPY") {
		if p.Amount != jpy(10000) {
			t.Errorf("history changed through the caller's slice: %v", p.Amount)
		}
	}
	for p := range l.History("merchant:m42:payable:JPY") {
		if p.Amount != jpy(-9700) {
			t.Errorf("history changed through the returned entry: %v", p.Amount)
		}
	}
}

func TestHistory(t *testing.T) {
	l := newLedger(t)
	var ids []string
	for range 3 {
		e, err := l.Post(capture())
		if err != nil {
			t.Fatalf("Post: %v", err)
		}
		ids = append(ids, e.ID)
	}

	var got []string
	for p := range l.History("revenue:fees:JPY") {
		if p.Account != "revenue:fees:JPY" || p.Amount != jpy(-300) {
			t.Errorf("unexpected posting %+v", p)
		}
		got = append(got, p.EntryID)
	}
	if !slices.Equal(got, ids) {
		t.Errorf("History entry IDs = %v, want %v (oldest first)", got, ids)
	}

	// Breaking out of the loop stops the iterator.
	n := 0
	for range l.History("revenue:fees:JPY") {
		n++
		break
	}
	if n != 1 {
		t.Errorf("break after the first posting visited %d postings", n)
	}

	// Unknown accounts have an empty history.
	for p := range l.History("nope") {
		t.Errorf("unexpected posting %+v for an unknown account", p)
	}
}

func TestWithPostings(t *testing.T) {
	// A base entry whose Postings slice has spare capacity, the situation in
	// which a naive append writes into memory the caller still uses.
	base := ledger.Entry{Postings: make([]ledger.Posting, 2, 8)}
	base.Postings[0] = ledger.Posting{Account: "acquirer:a1:receivable:JPY", Amount: jpy(10000)}
	base.Postings[1] = ledger.Posting{Account: "merchant:m42:payable:JPY", Amount: jpy(-10000)}

	fee := ledger.Posting{Account: "revenue:fees:JPY", Amount: jpy(-300)}
	adj := ledger.Posting{Account: "merchant:m42:payable:JPY", Amount: jpy(300)}

	a := ledger.WithPostings(base, fee, adj)
	b := ledger.WithPostings(base, ledger.Posting{Account: "revenue:fees:JPY", Amount: jpy(-1)}, ledger.Posting{Account: "merchant:m42:payable:JPY", Amount: jpy(1)})

	if len(base.Postings) != 2 {
		t.Fatalf("base was modified: %d postings", len(base.Postings))
	}
	if len(a.Postings) != 4 || a.Postings[2] != fee || a.Postings[3] != adj {
		t.Errorf("a = %+v: building b overwrote a's postings (shared backing array)", a.Postings)
	}
	if b.Postings[2].Amount != jpy(-1) {
		t.Errorf("b = %+v", b.Postings)
	}
	// And the result must balance and post.
	l := newLedger(t)
	if _, err := l.Post(a); err != nil {
		t.Errorf("Post(a): %v", err)
	}
}

func BenchmarkPost(b *testing.B) {
	l := newLedger(b)
	e := capture()
	for b.Loop() {
		if _, err := l.Post(e); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBalance(b *testing.B) {
	l := newLedger(b)
	for range 1000 {
		if _, err := l.Post(capture()); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		if _, err := l.Balance("revenue:fees:JPY"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHistory(b *testing.B) {
	l := newLedger(b)
	for range 1000 {
		if _, err := l.Post(capture()); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		n := 0
		for range l.History("revenue:fees:JPY") {
			n++
		}
		if n != 1000 {
			b.Fatalf("n = %d", n)
		}
	}
}
