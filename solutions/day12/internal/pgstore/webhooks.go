package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/internal/webhook"
)

// Webhooks is a webhook.Store in Postgres.
type Webhooks struct {
	pool *pgxpool.Pool
}

var _ webhook.Store = (*Webhooks)(nil)

func NewWebhooks(pool *pgxpool.Pool) *Webhooks { return &Webhooks{pool: pool} }

func (w *Webhooks) Enqueue(ctx context.Context, d webhook.Delivery) (bool, error) {
	status := d.Status
	if status == "" {
		status = "pending"
	}
	created := d.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	tag, err := w.pool.Exec(ctx, `INSERT INTO webhook_deliveries (
			id, event_id, merchant_id, event_type, payload, status, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (event_id) DO NOTHING`,
		d.ID, d.EventID, d.MerchantID, d.EventType, d.Payload, status, created)
	if err != nil {
		return false, fmt.Errorf("pgstore: enqueue webhook: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (w *Webhooks) List(ctx context.Context, merchantID string) ([]webhook.Delivery, error) {
	rows, _ := w.pool.Query(ctx, `
		SELECT id, event_id, merchant_id, event_type, payload, status, attempts, created_at
		FROM webhook_deliveries
		WHERE ($1 = '' OR merchant_id = $1)
		ORDER BY created_at, id`, merchantID)
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (webhook.Delivery, error) {
		var d webhook.Delivery
		err := row.Scan(&d.ID, &d.EventID, &d.MerchantID, &d.EventType, &d.Payload, &d.Status, &d.Attempts, &d.CreatedAt)
		return d, err
	})
	if err != nil {
		return nil, fmt.Errorf("pgstore: list webhooks: %w", err)
	}
	return out, nil
}
