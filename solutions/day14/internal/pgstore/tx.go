package pgstore

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/internal/ledger"
	"example.com/payd/internal/outbox"
	"example.com/payd/internal/payment"
)

// Transactor runs ledger, payment and outbox writes in one Postgres
// transaction, closing the Day 10 gap where ledger posts and payment updates
// could diverge under concurrent captures.
type Transactor struct {
	pool *pgxpool.Pool
}

var _ payment.Transactor = (*Transactor)(nil)

func NewTransactor(pool *pgxpool.Pool) *Transactor { return &Transactor{pool: pool} }

func (t *Transactor) Run(ctx context.Context, fn func(ledger.Store, payment.Repository, outbox.Store) error) error {
	return InTx(ctx, t.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		return fn(newTxLedger(tx), newTxPayments(tx), newTxOutbox(tx))
	})
}
