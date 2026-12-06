package pgstore

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/internal/money"
	"example.com/payd/internal/payment"
)

// Payments is a payment.Repository in Postgres, with optimistic
// concurrency on the version column.
type Payments struct {
	q querier
}

var _ payment.Repository = (*Payments)(nil)

func NewPayments(pool *pgxpool.Pool) *Payments { return &Payments{q: pool} }
func newTxPayments(tx pgx.Tx) *Payments        { return &Payments{q: tx} }

const paymentColumns = `id, merchant_id, amount, currency, captured, refunded, status,
	source, acquirer, acquirer_ref, risk_score, failure_reason, version, created_at, updated_at`

func (r *Payments) Create(ctx context.Context, p *payment.Payment) error {
	tag, err := r.q.Exec(ctx, `INSERT INTO payments (`+paymentColumns+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 1, $13, $14)
		ON CONFLICT (id) DO NOTHING`,
		p.ID, p.MerchantID, p.Amount.Minor(), p.Amount.Currency().Code(), p.Captured.Minor(), p.Refunded.Minor(),
		p.Status.String(), p.Source, p.Acquirer, p.AcquirerRef, p.RiskScore, p.FailureReason, p.CreatedAt, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("pgstore: create payment: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", payment.ErrExists, p.ID)
	}
	p.Version = 1
	return nil
}

func (r *Payments) Get(ctx context.Context, merchantID, id string) (*payment.Payment, error) {
	// merchant_id in the WHERE clause, not checked afterwards: the query
	// itself can't return another merchant's row.
	rows, _ := r.q.Query(ctx, `SELECT `+paymentColumns+` FROM payments WHERE id = $1 AND merchant_id = $2`, id, merchantID)
	p, err := pgx.CollectExactlyOneRow(rows, scanPayment)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("%w: %s", payment.ErrNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("pgstore: get payment: %w", err)
	}
	return p, nil
}

// Update writes p if nobody else has since p was read: a compare-and-swap
// on version, done by the WHERE clause in one statement. No lock is held
// between the read and the write, so readers never wait.
func (r *Payments) Update(ctx context.Context, p *payment.Payment) error {
	tag, err := r.q.Exec(ctx, `UPDATE payments SET
			captured = $3, refunded = $4, status = $5, acquirer = $6, acquirer_ref = $7,
			risk_score = $8, failure_reason = $9, updated_at = $10, version = version + 1
		WHERE id = $1 AND version = $2`,
		p.ID, p.Version, p.Captured.Minor(), p.Refunded.Minor(), p.Status.String(),
		p.Acquirer, p.AcquirerRef, p.RiskScore, p.FailureReason, p.UpdatedAt)
	if err != nil {
		return fmt.Errorf("pgstore: update payment: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Not found, or someone else got there first: find out which.
		var v int64
		err := r.q.QueryRow(ctx, `SELECT version FROM payments WHERE id = $1`, p.ID).Scan(&v)
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("%w: %s", payment.ErrNotFound, p.ID)
		}
		if err != nil {
			return fmt.Errorf("pgstore: update payment: %w", err)
		}
		return fmt.Errorf("%w: %s is at version %d, update was based on %d", payment.ErrConflict, p.ID, v, p.Version)
	}
	p.Version++
	return nil
}

func scanPayment(row pgx.CollectableRow) (*payment.Payment, error) {
	var (
		p                          payment.Payment
		amount, captured, refunded int64
		code, status               string
	)
	err := row.Scan(&p.ID, &p.MerchantID, &amount, &code, &captured, &refunded, &status,
		&p.Source, &p.Acquirer, &p.AcquirerRef, &p.RiskScore, &p.FailureReason, &p.Version, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, err
	}
	c, err := money.LookupCurrency(code)
	if err != nil {
		return nil, err
	}
	if p.Status, err = payment.ParseStatus(status); err != nil {
		return nil, err
	}
	p.Amount, p.Captured, p.Refunded = money.New(amount, c), money.New(captured, c), money.New(refunded, c)
	return &p, nil
}
