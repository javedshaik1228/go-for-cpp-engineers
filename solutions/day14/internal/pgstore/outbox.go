package pgstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/internal/outbox"
)

// Outbox is an outbox.Store in Postgres. Drain uses FOR UPDATE SKIP LOCKED so
// concurrent relays claim disjoint batches without blocking each other.
type Outbox struct {
	pool *pgxpool.Pool
	q    querier
}

var _ outbox.Store = (*Outbox)(nil)

func NewOutbox(pool *pgxpool.Pool) *Outbox { return &Outbox{pool: pool, q: pool} }
func newTxOutbox(tx pgx.Tx) *Outbox        { return &Outbox{q: tx} }

func (o *Outbox) Append(ctx context.Context, msg outbox.Message) error {
	created := msg.CreatedAt
	if created.IsZero() {
		created = time.Now().UTC()
	}
	tag, err := o.q.Exec(ctx, `INSERT INTO outbox (id, topic, partition_key, event_type, payload, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (id) DO NOTHING`,
		msg.ID, msg.Topic, msg.Key, msg.EventType, msg.Payload, created)
	if err != nil {
		return fmt.Errorf("pgstore: append outbox: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", outbox.ErrExists, msg.ID)
	}
	return nil
}

// Drain locks up to limit unpublished rows with FOR UPDATE SKIP LOCKED, passes
// them to fn, and marks them published only if fn returns nil. If fn fails (or
// the process crashes), the transaction rolls back and the rows become
// immediately available to another relay.
func (o *Outbox) Drain(ctx context.Context, limit int, fn func(context.Context, []outbox.Message) error) (int, error) {
	if limit <= 0 {
		limit = 64
	}
	var count int
	err := InTx(ctx, o.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `
			SELECT seq, id, topic, partition_key, event_type, payload, created_at
			FROM outbox
			WHERE published_at IS NULL
			ORDER BY seq
			LIMIT $1
			FOR UPDATE SKIP LOCKED`, limit)
		msgs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (outbox.Message, error) {
			var m outbox.Message
			err := row.Scan(&m.Seq, &m.ID, &m.Topic, &m.Key, &m.EventType, &m.Payload, &m.CreatedAt)
			return m, err
		})
		if err != nil {
			return fmt.Errorf("pgstore: drain outbox: %w", err)
		}
		if len(msgs) == 0 {
			count = 0
			return nil
		}
		if err := fn(ctx, msgs); err != nil {
			return err
		}
		ids := make([]string, len(msgs))
		for i, m := range msgs {
			ids[i] = m.ID
		}
		if _, err := tx.Exec(ctx, `UPDATE outbox SET published_at = now() WHERE id = ANY($1)`, ids); err != nil {
			return fmt.Errorf("pgstore: mark outbox published: %w", err)
		}
		count = len(msgs)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

func (o *Outbox) Pending(ctx context.Context) (int, error) {
	var n int
	if err := o.q.QueryRow(ctx, `SELECT COUNT(*) FROM outbox WHERE published_at IS NULL`).Scan(&n); err != nil {
		return 0, fmt.Errorf("pgstore: pending outbox: %w", err)
	}
	return n, nil
}
