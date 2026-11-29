package pgstore

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
)

// Ledger is a ledger.Store in Postgres. Each account row carries its
// running balance; Post locks the rows it touches, checks, and writes
// postings and new balances in one transaction.
type Ledger struct {
	pool *pgxpool.Pool
	tx   pgx.Tx
	q    querier
}

var _ ledger.Store = (*Ledger)(nil)

func NewLedger(pool *pgxpool.Pool) *Ledger { return &Ledger{pool: pool, q: pool} }
func newTxLedger(tx pgx.Tx) *Ledger        { return &Ledger{tx: tx, q: tx} }

func (l *Ledger) CreateAccount(ctx context.Context, a ledger.Account) error {
	if a.ID == "" || !a.Type.Valid() || a.Currency.IsZero() {
		return fmt.Errorf("%w: %+v", ledger.ErrInvalidAccount, a)
	}
	// ON CONFLICT DO NOTHING instead of catching unique_violation (23505):
	// an error inside a transaction aborts it, "no row" doesn't.
	tag, err := l.q.Exec(ctx,
		`INSERT INTO accounts (id, type, currency) VALUES ($1, $2, $3) ON CONFLICT (id) DO NOTHING`,
		a.ID, a.Type, a.Currency.Code())
	if err != nil {
		return fmt.Errorf("pgstore: create account: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", ledger.ErrAccountExists, a.ID)
	}
	return nil
}

func (l *Ledger) Account(ctx context.Context, id ledger.AccountID) (ledger.Account, error) {
	var (
		a    = ledger.Account{ID: id}
		code string
	)
	err := l.q.QueryRow(ctx, `SELECT type, currency FROM accounts WHERE id = $1`, id).Scan(&a.Type, &code)
	if errors.Is(err, pgx.ErrNoRows) {
		return ledger.Account{}, fmt.Errorf("%w: %s", ledger.ErrAccountNotFound, id)
	}
	if err != nil {
		return ledger.Account{}, fmt.Errorf("pgstore: account: %w", err)
	}
	if a.Currency, err = money.LookupCurrency(code); err != nil {
		return ledger.Account{}, err
	}
	return a, nil
}

func (l *Ledger) Balance(ctx context.Context, id ledger.AccountID) (money.Amount, error) {
	var (
		code  string
		minor int64
	)
	err := l.q.QueryRow(ctx, `SELECT currency, balance FROM accounts WHERE id = $1`, id).Scan(&code, &minor)
	if errors.Is(err, pgx.ErrNoRows) {
		return money.Amount{}, fmt.Errorf("%w: %s", ledger.ErrAccountNotFound, id)
	}
	if err != nil {
		return money.Amount{}, fmt.Errorf("pgstore: balance: %w", err)
	}
	c, err := money.LookupCurrency(code)
	if err != nil {
		return money.Amount{}, err
	}
	return money.New(minor, c), nil
}

func (l *Ledger) History(ctx context.Context, id ledger.AccountID, limit int) ([]ledger.Posting, error) {
	var lim *int // NULL: LIMIT NULL means no limit
	if limit > 0 {
		lim = &limit
	}
	// Served by postings_account_seq (account_id, seq DESC): an index range
	// scan that stops after limit rows, whatever the table size.
	rows, _ := l.q.Query(ctx, `
		SELECT entry_id, amount, currency FROM postings
		WHERE account_id = $1 ORDER BY seq DESC LIMIT $2`, id, lim)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (ledger.Posting, error) {
		var (
			p     = ledger.Posting{Account: id}
			minor int64
			code  string
		)
		if err := row.Scan(&p.EntryID, &minor, &code); err != nil {
			return p, err
		}
		c, err := money.LookupCurrency(code)
		p.Amount = money.New(minor, c)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("pgstore: history: %w", err)
	}
	if len(out) == 0 { // no postings, or no account?
		if _, err := l.Account(ctx, id); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// lockedAccount is an account row read under FOR UPDATE.
type lockedAccount struct {
	ledger.Account
	before, after money.Amount
}

// Post records e atomically.
//
// Concurrency: READ COMMITTED plus SELECT ... FOR UPDATE on every account
// the entry touches. Two entries that touch the same account serialize on
// its row lock; the second one reads the balance the first one committed.
// The locks are taken in account-ID order (ORDER BY id), so two entries
// touching A and B in opposite orders queue up instead of deadlocking.
//
// Without FOR UPDATE, two concurrent payouts both read balance 100, both
// pass the overdraft check, and both commit: the account ends at -100.
// That's the Day 10 drill.
func (l *Ledger) Post(ctx context.Context, e ledger.Entry) (ledger.Entry, error) {
	if e.ID == "" {
		id, err := uuid.NewV7()
		if err != nil {
			return ledger.Entry{}, fmt.Errorf("ledger: new entry ID: %w", err)
		}
		e.ID = id.String()
	}
	if err := checkShape(e); err != nil {
		return ledger.Entry{}, err
	}

	ids := make([]string, 0, len(e.Postings))
	for _, p := range e.Postings {
		ids = append(ids, string(p.Account))
	}
	slices.Sort(ids)
	ids = slices.Compact(ids)

	// Column slices for the postings insert: one statement, any number of
	// rows, via unnest over arrays (pgx encodes []string as text[]).
	accountCol := make([]string, len(e.Postings))
	amountCol := make([]int64, len(e.Postings))
	currencyCol := make([]string, len(e.Postings))
	for i, p := range e.Postings {
		accountCol[i], amountCol[i], currencyCol[i] = string(p.Account), p.Amount.Minor(), p.Amount.Currency().Code()
	}

	out := e
	run := func(fn func(pgx.Tx) error) error {
		if l.tx != nil {
			return fn(l.tx)
		}
		return InTx(ctx, l.pool, pgx.TxOptions{}, fn)
	}
	err := run(func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `
			SELECT id, type, currency, balance FROM accounts
			WHERE id = ANY($1) ORDER BY id FOR UPDATE`, ids)
		locked, err := pgx.CollectRows(rows, scanLocked)
		if err != nil {
			return fmt.Errorf("pgstore: lock accounts: %w", err)
		}
		if len(locked) != len(ids) {
			return fmt.Errorf("%w: %s", ledger.ErrAccountNotFound, missing(ids, locked))
		}
		if err := apply(e, locked); err != nil {
			return err
		}

		// Three statements, one round trip. Row locks are held until
		// COMMIT, so every round trip inside the transaction is time other
		// writers to these accounts spend waiting.
		b := &pgx.Batch{}
		b.Queue(`INSERT INTO entries (id, description, created_at) VALUES ($1, $2, now())
			ON CONFLICT (id) DO NOTHING RETURNING created_at`, e.ID, e.Description).
			QueryRow(func(row pgx.Row) error {
				err := row.Scan(&out.CreatedAt)
				if errors.Is(err, pgx.ErrNoRows) {
					return fmt.Errorf("%w: %s", ledger.ErrEntryExists, e.ID)
				}
				return err
			})
		b.Queue(`INSERT INTO postings (entry_id, account_id, amount, currency)
			SELECT $1, a, m, c FROM unnest($2::text[], $3::bigint[], $4::text[]) WITH ORDINALITY AS t(a, m, c, n)
			ORDER BY n`, e.ID, accountCol, amountCol, currencyCol)
		balIDs := make([]string, len(locked))
		balances := make([]int64, len(locked))
		for i, a := range locked {
			balIDs[i], balances[i] = string(a.ID), a.after.Minor()
		}
		b.Queue(`UPDATE accounts SET balance = v.b FROM unnest($1::text[], $2::bigint[]) AS v(id, b)
			WHERE accounts.id = v.id`, balIDs, balances)
		return tx.SendBatch(ctx, b).Close()
	})
	if err != nil {
		return ledger.Entry{}, err
	}
	out.Postings = make([]ledger.Posting, len(e.Postings))
	for i, p := range e.Postings {
		p.EntryID = e.ID
		out.Postings[i] = p
	}
	return out, nil
}

func scanLocked(row pgx.CollectableRow) (*lockedAccount, error) {
	var (
		a     lockedAccount
		code  string
		minor int64
	)
	if err := row.Scan(&a.ID, &a.Type, &code, &minor); err != nil {
		return nil, err
	}
	c, err := money.LookupCurrency(code)
	if err != nil {
		return nil, err
	}
	a.Currency = c
	a.before = money.New(minor, c)
	a.after = a.before
	return &a, nil
}

// checkShape validates what needs no database: count, zero postings, and
// per-currency balance.
func checkShape(e ledger.Entry) error {
	if len(e.Postings) < 2 {
		return fmt.Errorf("%w: need at least 2 postings, got %d", ledger.ErrInvalidEntry, len(e.Postings))
	}
	sums := map[money.Currency]money.Amount{}
	for _, p := range e.Postings {
		if p.Amount.IsZero() {
			return fmt.Errorf("%w: zero posting to %s", ledger.ErrInvalidEntry, p.Account)
		}
		c := p.Amount.Currency()
		sum, ok := sums[c]
		if !ok {
			sum = money.New(0, c)
		}
		sum, err := sum.Add(p.Amount)
		if err != nil {
			return fmt.Errorf("%w: %w", ledger.ErrInvalidEntry, err)
		}
		sums[c] = sum
	}
	for c, sum := range sums {
		if !sum.IsZero() {
			return fmt.Errorf("%w: %s postings sum to %v", ledger.ErrUnbalanced, c, sum)
		}
	}
	return nil
}

// apply checks e against the locked accounts and computes their new
// balances.
func apply(e ledger.Entry, locked []*lockedAccount) error {
	// A linear scan, not a binary search: the rows come back in the
	// database collation's order, which needn't match Go's byte order.
	// Entries touch a handful of accounts anyway.
	find := func(id ledger.AccountID) *lockedAccount {
		i := slices.IndexFunc(locked, func(a *lockedAccount) bool { return a.ID == id })
		return locked[i] // present: len(locked) == len(ids) was checked
	}
	for _, p := range e.Postings {
		a := find(p.Account)
		if c := p.Amount.Currency(); c != a.Currency {
			return fmt.Errorf("%w: %s posting to %s account %s", ledger.ErrInvalidEntry, c, a.Currency, a.ID)
		}
		next, err := a.after.Add(p.Amount)
		if err != nil {
			return fmt.Errorf("ledger: balance of %s: %w", a.ID, err)
		}
		a.after = next
	}
	for _, id := range e.NoOverdraft {
		for _, a := range locked {
			if a.ID == id && a.Type.Overdraws(a.before, a.after) {
				return fmt.Errorf("%w: %s would go to %v", ledger.ErrInsufficientFunds, id, a.after)
			}
		}
	}
	return nil
}

func missing(ids []string, locked []*lockedAccount) string {
	for _, id := range ids {
		if !slices.ContainsFunc(locked, func(a *lockedAccount) bool { return string(a.ID) == id }) {
			return id
		}
	}
	return ""
}
