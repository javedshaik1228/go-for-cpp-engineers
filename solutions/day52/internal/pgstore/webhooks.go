package pgstore

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/internal/webhook"
)

// Webhooks is a webhook.Store in Postgres.
type Webhooks struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

var _ webhook.Store = (*Webhooks)(nil)

func NewWebhooks(pool *pgxpool.Pool, now ...func() time.Time) *Webhooks {
	clock := time.Now
	if len(now) > 0 && now[0] != nil {
		clock = now[0]
	}
	return &Webhooks{pool: pool, now: clock}
}

const webhookColumns = `id, event_id, merchant_id, event_type, payload, status,
	attempts, next_attempt_at, lease_until, last_error, created_at, delivered_at`

func scanWebhook(row pgx.CollectableRow) (webhook.Delivery, error) {
	var d webhook.Delivery
	err := row.Scan(
		&d.ID, &d.EventID, &d.MerchantID, &d.EventType, &d.Payload,
		&d.Status, &d.Attempts, &d.NextAttemptAt, &d.LeaseUntil,
		&d.LastError, &d.CreatedAt, &d.DeliveredAt,
	)
	return d, err
}

func (w *Webhooks) Enqueue(ctx context.Context, d webhook.Delivery) (bool, error) {
	if d.ID == "" {
		d.ID = "whd_" + d.EventID
	}
	status := d.Status
	if status == "" {
		status = webhook.StatusPending
	}
	created := d.CreatedAt
	if created.IsZero() {
		created = w.now().UTC()
	}
	nextAt := d.NextAttemptAt
	if nextAt.IsZero() {
		nextAt = created
	}
	tag, err := w.pool.Exec(ctx, `INSERT INTO webhook_deliveries (
			id, event_id, merchant_id, event_type, payload, status, next_attempt_at, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (event_id) DO NOTHING`,
		d.ID, d.EventID, d.MerchantID, d.EventType, d.Payload, status, nextAt, created)
	if err != nil {
		return false, fmt.Errorf("pgstore: enqueue webhook: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (w *Webhooks) List(ctx context.Context, merchantID string) ([]webhook.Delivery, error) {
	rows, _ := w.pool.Query(ctx, `
		SELECT `+webhookColumns+`
		FROM webhook_deliveries
		WHERE ($1 = '' OR merchant_id = $1)
		ORDER BY created_at, id`, merchantID)
	out, err := pgx.CollectRows(rows, scanWebhook)
	if err != nil {
		return nil, fmt.Errorf("pgstore: list webhooks: %w", err)
	}
	return out, nil
}

func (w *Webhooks) Claim(ctx context.Context, limit int, leaseFor time.Duration) ([]webhook.Delivery, error) {
	if limit <= 0 {
		limit = 32
	}
	now := w.now().UTC()
	leaseUntil := now.Add(leaseFor)
	var out []webhook.Delivery
	err := InTx(ctx, w.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `
			WITH due AS (
				SELECT id
				FROM webhook_deliveries
				WHERE status = 'pending'
				  AND next_attempt_at <= $1
				  AND (lease_until IS NULL OR lease_until <= $1)
				ORDER BY next_attempt_at, created_at, id
				LIMIT $3
				FOR UPDATE SKIP LOCKED
			)
			UPDATE webhook_deliveries wd
			SET lease_until = $2
			FROM due
			WHERE wd.id = due.id
			RETURNING wd.id, wd.event_id, wd.merchant_id, wd.event_type, wd.payload,
			          wd.status, wd.attempts, wd.next_attempt_at, wd.lease_until,
			          wd.last_error, wd.created_at, wd.delivered_at`,
			now, leaseUntil, limit)
		claimed, err := pgx.CollectRows(rows, scanWebhook)
		if err != nil {
			return fmt.Errorf("pgstore: claim webhooks: %w", err)
		}
		slices.SortFunc(claimed, func(a, b webhook.Delivery) int {
			if c := a.NextAttemptAt.Compare(b.NextAttemptAt); c != 0 {
				return c
			}
			if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
		out = claimed
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (w *Webhooks) ReleaseLease(ctx context.Context, id string) error {
	tag, err := w.pool.Exec(ctx, `
		UPDATE webhook_deliveries
		SET lease_until = NULL
		WHERE id = $1 AND status = 'pending'`, id)
	if err != nil {
		return fmt.Errorf("pgstore: release webhook lease: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := w.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM webhook_deliveries WHERE id = $1)`, id).Scan(&exists); err != nil {
			return fmt.Errorf("pgstore: check webhook exists: %w", err)
		}
		if !exists {
			return fmt.Errorf("%w: %s", webhook.ErrNotFound, id)
		}
	}
	return nil
}

func (w *Webhooks) MarkDelivered(ctx context.Context, id string) error {
	now := w.now().UTC()
	tag, err := w.pool.Exec(ctx, `
		UPDATE webhook_deliveries
		SET status = 'delivered',
		    attempts = attempts + 1,
		    lease_until = NULL,
		    last_error = '',
		    delivered_at = $2
		WHERE id = $1 AND status = 'pending'`, id, now)
	if err != nil {
		return fmt.Errorf("pgstore: mark webhook delivered: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", webhook.ErrNotFound, id)
	}
	return nil
}

func (w *Webhooks) ScheduleRetry(ctx context.Context, id string, nextAt time.Time, lastErr string) error {
	tag, err := w.pool.Exec(ctx, `
		UPDATE webhook_deliveries
		SET attempts = attempts + 1,
		    next_attempt_at = $2,
		    lease_until = NULL,
		    last_error = $3
		WHERE id = $1 AND status = 'pending'`, id, nextAt.UTC(), lastErr)
	if err != nil {
		return fmt.Errorf("pgstore: schedule webhook retry: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", webhook.ErrNotFound, id)
	}
	return nil
}

func (w *Webhooks) DeadLetter(ctx context.Context, id, lastErr string) error {
	tag, err := w.pool.Exec(ctx, `
		UPDATE webhook_deliveries
		SET status = 'dead_letter',
		    attempts = attempts + 1,
		    lease_until = NULL,
		    last_error = $2
		WHERE id = $1 AND status = 'pending'`, id, lastErr)
	if err != nil {
		return fmt.Errorf("pgstore: dead-letter webhook: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", webhook.ErrNotFound, id)
	}
	return nil
}

func (w *Webhooks) Replay(ctx context.Context, id string) error {
	now := w.now().UTC()
	tag, err := w.pool.Exec(ctx, `
		UPDATE webhook_deliveries
		SET status = 'pending',
		    attempts = 0,
		    next_attempt_at = $2,
		    lease_until = NULL,
		    last_error = '',
		    delivered_at = NULL
		WHERE id = $1 AND status = 'dead_letter'`, id, now)
	if err != nil {
		return fmt.Errorf("pgstore: replay webhook: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", webhook.ErrNotFound, id)
	}
	return nil
}
