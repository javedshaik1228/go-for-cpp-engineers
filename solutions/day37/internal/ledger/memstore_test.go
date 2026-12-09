package ledger_test

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
)

// The rest of payd depends on the interface, never on *MemStore.
var _ ledger.Store = (*ledger.MemStore)(nil)

func jpy(n int64) money.Amount { return money.New(n, money.JPY) }
func usd(n int64) money.Amount { return money.New(n, money.USD) }

const (
	receivable ledger.AccountID = "acquirer:a1:receivable:JPY"
	payable    ledger.AccountID = "merchant:m42:payable:JPY"
	fees       ledger.AccountID = "revenue:fees:JPY"
	payableUSD ledger.AccountID = "merchant:m42:payable:USD"
)

func newStore(t testing.TB) ledger.Store {
	t.Helper()
	s := ledger.NewMemStore()
	for _, a := range []ledger.Account{
		{ID: receivable, Type: ledger.Asset, Currency: money.JPY},
		{ID: payable, Type: ledger.Liability, Currency: money.JPY},
		{ID: fees, Type: ledger.Revenue, Currency: money.JPY},
		{ID: payableUSD, Type: ledger.Liability, Currency: money.USD},
	} {
		if err := s.CreateAccount(context.Background(), a); err != nil {
			t.Fatalf("CreateAccount(%s): %v", a.ID, err)
		}
	}
	return s
}

func capture() ledger.Entry {
	return ledger.Entry{
		Description: "capture pay_1",
		Postings: []ledger.Posting{
			{Account: receivable, Amount: jpy(10000)},
			{Account: payable, Amount: jpy(-9700)},
			{Account: fees, Amount: jpy(-300)},
		},
	}
}

func balance(t *testing.T, s ledger.Store, id ledger.AccountID) money.Amount {
	t.Helper()
	b, err := s.Balance(t.Context(), id)
	if err != nil {
		t.Fatalf("Balance(%s): %v", id, err)
	}
	return b
}

func TestAccountTypeString(t *testing.T) {
	for typ, s := range map[ledger.AccountType]string{
		ledger.Asset: "asset", ledger.Liability: "liability", ledger.Equity: "equity",
		ledger.Revenue: "revenue", ledger.Expense: "expense", 0: "AccountType(0)", 9: "AccountType(9)",
	} {
		if typ.String() != s {
			t.Errorf("String() = %q, want %q", typ.String(), s)
		}
	}
}

func TestCreateAccount(t *testing.T) {
	s := newStore(t)
	ctx := t.Context()

	got, err := s.Account(ctx, fees)
	if err != nil || got.Type != ledger.Revenue || got.Currency != money.JPY {
		t.Fatalf("Account = %+v, %v", got, err)
	}
	if b := balance(t, s, fees); b != jpy(0) {
		t.Errorf("new account balance = %v, want JPY 0", b)
	}
	if err := s.CreateAccount(ctx, ledger.Account{ID: fees, Type: ledger.Revenue, Currency: money.JPY}); !errors.Is(err, ledger.ErrAccountExists) {
		t.Errorf("duplicate: error = %v, want ErrAccountExists", err)
	}
	for name, a := range map[string]ledger.Account{
		"empty ID":    {Type: ledger.Asset, Currency: money.USD},
		"no type":     {ID: "x", Currency: money.USD},
		"bad type":    {ID: "x", Type: 99, Currency: money.USD},
		"no currency": {ID: "x", Type: ledger.Asset},
	} {
		if err := s.CreateAccount(ctx, a); !errors.Is(err, ledger.ErrInvalidAccount) {
			t.Errorf("%s: error = %v, want ErrInvalidAccount", name, err)
		}
	}
	if _, err := s.Account(ctx, "nope"); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Errorf("Account(nope): error = %v, want ErrAccountNotFound", err)
	}
	if _, err := s.Balance(ctx, "nope"); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Errorf("Balance(nope): error = %v, want ErrAccountNotFound", err)
	}
	if _, err := s.History(ctx, "nope", 0); !errors.Is(err, ledger.ErrAccountNotFound) {
		t.Errorf("History(nope): error = %v, want ErrAccountNotFound", err)
	}
}

func TestPost(t *testing.T) {
	s := newStore(t)
	before := time.Now()
	e, err := s.Post(t.Context(), capture())
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	if id, err := uuid.Parse(e.ID); err != nil || id.Version() != 7 {
		t.Errorf("entry ID %q should be a UUIDv7 (err %v)", e.ID, err)
	}
	if e.CreatedAt.Before(before) || e.CreatedAt.After(time.Now()) {
		t.Errorf("CreatedAt = %v", e.CreatedAt)
	}
	for _, p := range e.Postings {
		if p.EntryID != e.ID {
			t.Errorf("posting EntryID = %q, want %q", p.EntryID, e.ID)
		}
	}
	for id, want := range map[ledger.AccountID]money.Amount{receivable: jpy(10000), payable: jpy(-9700), fees: jpy(-300)} {
		if b := balance(t, s, id); b != want {
			t.Errorf("%s = %v, want %v", id, b, want)
		}
	}
}

func TestPostKeepsCallerID(t *testing.T) {
	s := newStore(t)
	in := capture()
	in.ID = "entry-from-caller"
	if e, err := s.Post(t.Context(), in); err != nil || e.ID != in.ID {
		t.Fatalf("Post = %q, %v", e.ID, err)
	}
	if _, err := s.Post(t.Context(), in); !errors.Is(err, ledger.ErrEntryExists) {
		t.Errorf("second Post: error = %v, want ErrEntryExists", err)
	}
}

func TestPostRejects(t *testing.T) {
	tests := []struct {
		name     string
		postings []ledger.Posting
		want     error
	}{
		{"no postings", nil, ledger.ErrInvalidEntry},
		{"one posting", []ledger.Posting{{Account: fees, Amount: jpy(1)}}, ledger.ErrInvalidEntry},
		{"zero amount", []ledger.Posting{{Account: receivable, Amount: jpy(0)}, {Account: fees, Amount: jpy(0)}}, ledger.ErrInvalidEntry},
		{"unknown account", []ledger.Posting{{Account: receivable, Amount: jpy(5)}, {Account: "nope", Amount: jpy(-5)}}, ledger.ErrAccountNotFound},
		{"currency differs from account", []ledger.Posting{{Account: receivable, Amount: usd(5)}, {Account: payableUSD, Amount: usd(-5)}}, ledger.ErrInvalidEntry},
		{"unbalanced", []ledger.Posting{{Account: receivable, Amount: jpy(10000)}, {Account: payable, Amount: jpy(-9000)}}, ledger.ErrUnbalanced},
		{"balanced only across currencies", []ledger.Posting{{Account: receivable, Amount: jpy(5)}, {Account: payableUSD, Amount: usd(-5)}}, ledger.ErrUnbalanced},
		{"sum overflows", []ledger.Posting{
			{Account: receivable, Amount: jpy(math.MaxInt64)},
			{Account: receivable, Amount: jpy(math.MaxInt64)},
			{Account: payable, Amount: jpy(-1)},
		}, money.ErrOverflow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			if _, err := s.Post(t.Context(), ledger.Entry{Postings: tt.postings}); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
			for _, id := range []ledger.AccountID{receivable, payable, fees} {
				if b := balance(t, s, id); !b.IsZero() {
					t.Errorf("%s = %v after a rejected entry", id, b)
				}
			}
		})
	}
}

func TestPostIsAllOrNothing(t *testing.T) {
	s := newStore(t)
	big := ledger.Entry{Postings: []ledger.Posting{
		{Account: receivable, Amount: jpy(math.MaxInt64)},
		{Account: payable, Amount: jpy(-math.MaxInt64)},
	}}
	if _, err := s.Post(t.Context(), big); err != nil {
		t.Fatalf("first Post: %v", err)
	}
	if _, err := s.Post(t.Context(), capture()); !errors.Is(err, money.ErrOverflow) {
		t.Fatalf("error = %v, want money.ErrOverflow", err)
	}
	if b := balance(t, s, fees); !b.IsZero() {
		t.Errorf("fees = %v: a failed Post must not apply any posting", b)
	}
}

func TestPostCopiesPostings(t *testing.T) {
	s := newStore(t)
	in := capture()
	out, err := s.Post(t.Context(), in)
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	in.Postings[0].Amount = jpy(1)
	out.Postings[1].Amount = jpy(1)

	h, err := s.History(t.Context(), receivable, 0)
	if err != nil || len(h) != 1 || h[0].Amount != jpy(10000) {
		t.Errorf("receivable history = %v, %v: changed through the caller's slice", h, err)
	}
	h, err = s.History(t.Context(), payable, 0)
	if err != nil || len(h) != 1 || h[0].Amount != jpy(-9700) {
		t.Errorf("payable history = %v, %v: changed through the returned entry", h, err)
	}
	h[0].Amount = jpy(1) // History's result belongs to the caller too.
	if h2, _ := s.History(t.Context(), payable, 0); h2[0].Amount != jpy(-9700) {
		t.Error("History returned the store's own backing array")
	}
}

func TestHistoryNewestFirstWithLimit(t *testing.T) {
	s := newStore(t)
	var ids []string
	for range 5 {
		e, err := s.Post(t.Context(), capture())
		if err != nil {
			t.Fatalf("Post: %v", err)
		}
		ids = append(ids, e.ID)
	}
	slices.Reverse(ids) // newest first

	entryIDs := func(ps []ledger.Posting) []string {
		var out []string
		for _, p := range ps {
			out = append(out, p.EntryID)
		}
		return out
	}
	all, err := s.History(t.Context(), fees, 0)
	if err != nil || !slices.Equal(entryIDs(all), ids) {
		t.Errorf("History(limit 0) = %v, %v; want %v", entryIDs(all), err, ids)
	}
	two, err := s.History(t.Context(), fees, 2)
	if err != nil || !slices.Equal(entryIDs(two), ids[:2]) {
		t.Errorf("History(limit 2) = %v, %v; want %v", entryIDs(two), err, ids[:2])
	}
	many, err := s.History(t.Context(), fees, 100)
	if err != nil || len(many) != 5 {
		t.Errorf("History(limit 100) returned %d postings, %v", len(many), err)
	}
}

func TestTotals(t *testing.T) {
	ps := []ledger.Posting{
		{Account: receivable, Amount: jpy(100)},
		{Account: payableUSD, Amount: usd(-5)},
		{Account: receivable, Amount: jpy(50)},
		{Account: payable, Amount: jpy(-150)},
	}
	byCurrency, err := ledger.Totals(ps, func(p ledger.Posting) money.Currency { return p.Amount.Currency() })
	if err != nil {
		t.Fatalf("Totals: %v", err)
	}
	if byCurrency[money.JPY] != jpy(0) || byCurrency[money.USD] != usd(-5) || len(byCurrency) != 2 {
		t.Errorf("by currency = %v", byCurrency)
	}
	byAccount, err := ledger.Totals(ps, func(p ledger.Posting) ledger.AccountID { return p.Account })
	if err != nil {
		t.Fatalf("Totals: %v", err)
	}
	if byAccount[receivable] != jpy(150) || byAccount[payable] != jpy(-150) || byAccount[payableUSD] != usd(-5) {
		t.Errorf("by account = %v", byAccount)
	}
	// One group, two currencies: an error, not a silently wrong sum.
	_, err = ledger.Totals(ps, func(ledger.Posting) string { return "all" })
	if !errors.Is(err, money.ErrCurrencyMismatch) {
		t.Errorf("mixed-currency group: error = %v, want ErrCurrencyMismatch", err)
	}
}

func TestWithPostings(t *testing.T) {
	base := ledger.Entry{Postings: make([]ledger.Posting, 2, 8)}
	base.Postings[0] = ledger.Posting{Account: receivable, Amount: jpy(10000)}
	base.Postings[1] = ledger.Posting{Account: payable, Amount: jpy(-10000)}
	fee := ledger.Posting{Account: fees, Amount: jpy(-300)}
	adj := ledger.Posting{Account: payable, Amount: jpy(300)}

	a := ledger.WithPostings(base, fee, adj)
	_ = ledger.WithPostings(base, ledger.Posting{Account: fees, Amount: jpy(-1)}, ledger.Posting{Account: payable, Amount: jpy(1)})
	if len(base.Postings) != 2 || len(a.Postings) != 4 || a.Postings[2] != fee || a.Postings[3] != adj {
		t.Errorf("a = %+v: shared backing array", a.Postings)
	}
}

func BenchmarkPost(b *testing.B) {
	s := newStore(b)
	e := capture()
	ctx := context.Background()
	for b.Loop() {
		if _, err := s.Post(ctx, e); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBalance(b *testing.B) {
	s := newStore(b)
	ctx := context.Background()
	for range 1000 {
		if _, err := s.Post(ctx, capture()); err != nil {
			b.Fatal(err)
		}
	}
	for b.Loop() {
		if _, err := s.Balance(ctx, fees); err != nil {
			b.Fatal(err)
		}
	}
}
