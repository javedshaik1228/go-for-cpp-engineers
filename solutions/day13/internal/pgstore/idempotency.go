package pgstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/internal/idempotency"
)

// Idempotency is an idempotency.Store in Postgres.
type Idempotency struct {
	pool *pgxpool.Pool
	cfg  idempotency.Config
}

var _ idempotency.Store = (*Idempotency)(nil)

func NewIdempotency(pool *pgxpool.Pool, cfg ...idempotency.Config) *Idempotency {
	var c idempotency.Config
	if len(cfg) > 0 {
		c = cfg[0]
	}
	return &Idempotency{pool: pool, cfg: c}
}

func (s *Idempotency) lockTimeout() time.Duration {
	if s.cfg.LockTimeout > 0 {
		return s.cfg.LockTimeout
	}
	return idempotency.DefaultLockTimeout
}

func (s *Idempotency) now() time.Time {
	if s.cfg.Now != nil {
		return s.cfg.Now()
	}
	return time.Now()
}

const idempotencyColumns = `merchant_id, key, fingerprint, recovery_point, payment_id, acquirer,
	response_status, response_location, response_body, in_flight, locked_at, created_at, updated_at`

func (s *Idempotency) Acquire(ctx context.Context, merchantID, key string, fp [32]byte) (idempotency.Record, bool, error) {
	if merchantID == "" || key == "" || len(key) > idempotency.MaxKeyBytes {
		return idempotency.Record{}, false, idempotency.ErrInvalidKey
	}
	now := s.now()
	tag, err := s.pool.Exec(ctx, `INSERT INTO idempotency_keys (
			merchant_id, key, fingerprint, recovery_point, in_flight, locked_at, created_at, updated_at
		) VALUES ($1, $2, $3, $4, true, $5, $5, $5)
		ON CONFLICT (merchant_id, key) DO NOTHING`,
		merchantID, key, fp[:], string(idempotency.PointStarted), now)
	if err != nil {
		return idempotency.Record{}, false, fmt.Errorf("pgstore: acquire idempotency key: %w", err)
	}
	if tag.RowsAffected() == 1 {
		return idempotency.Record{
			MerchantID:    merchantID,
			Key:           key,
			Fingerprint:   fp,
			RecoveryPoint: idempotency.PointStarted,
			InFlight:      true,
			LockedAt:      now,
			CreatedAt:     now,
			UpdatedAt:     now,
		}, false, nil
	}

	var (
		rec      idempotency.Record
		replayed bool
	)
	err = InTx(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, `SELECT `+idempotencyColumns+` FROM idempotency_keys
			WHERE merchant_id = $1 AND key = $2 FOR UPDATE`, merchantID, key)
		got, err := pgx.CollectExactlyOneRow(rows, scanIdempotency)
		if err != nil {
			return err
		}
		if !bytes.Equal(got.Fingerprint[:], fp[:]) {
			return idempotency.ErrKeyMismatch
		}
		if got.Response != nil {
			rec, replayed = got, true
			return nil
		}
		if got.InFlight && now.Sub(got.LockedAt) < s.lockTimeout() {
			return idempotency.ErrInFlight
		}
		if _, err := tx.Exec(ctx, `UPDATE idempotency_keys
			SET in_flight = true, locked_at = $3, updated_at = $3
			WHERE merchant_id = $1 AND key = $2`, merchantID, key, now); err != nil {
			return err
		}
		got.InFlight = true
		got.LockedAt = now
		got.UpdatedAt = now
		rec, replayed = got, false
		return nil
	})
	if err != nil {
		if errors.Is(err, idempotency.ErrKeyMismatch) || errors.Is(err, idempotency.ErrInFlight) {
			return idempotency.Record{}, false, err
		}
		return idempotency.Record{}, false, fmt.Errorf("pgstore: acquire idempotency key: %w", err)
	}
	return rec, replayed, nil
}

func (s *Idempotency) Checkpoint(ctx context.Context, merchantID, key string, point idempotency.Point, paymentID, acquirer string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE idempotency_keys SET
			recovery_point = $3,
			payment_id = CASE WHEN $4 <> '' THEN $4 ELSE payment_id END,
			acquirer   = CASE WHEN $3 = 'created' THEN '' WHEN $5 <> '' THEN $5 ELSE acquirer END,
			updated_at = $6
		WHERE merchant_id = $1 AND key = $2`,
		merchantID, key, string(point), paymentID, acquirer, s.now())
	if err != nil {
		return fmt.Errorf("pgstore: checkpoint idempotency key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", idempotency.ErrNotFound, key)
	}
	return nil
}

func (s *Idempotency) Complete(ctx context.Context, merchantID, key string, resp idempotency.Response) error {
	tag, err := s.pool.Exec(ctx, `UPDATE idempotency_keys SET
			recovery_point = $3, response_status = $4, response_location = $5,
			response_body = $6, in_flight = false, updated_at = $7
		WHERE merchant_id = $1 AND key = $2`,
		merchantID, key, string(idempotency.PointCompleted), resp.Status, resp.Location, resp.Body, s.now())
	if err != nil {
		return fmt.Errorf("pgstore: complete idempotency key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", idempotency.ErrNotFound, key)
	}
	return nil
}

func (s *Idempotency) Release(ctx context.Context, merchantID, key string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE idempotency_keys SET
			in_flight = false, updated_at = $3
		WHERE merchant_id = $1 AND key = $2`,
		merchantID, key, s.now())
	if err != nil {
		return fmt.Errorf("pgstore: release idempotency key: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: %s", idempotency.ErrNotFound, key)
	}
	return nil
}

func scanIdempotency(row pgx.CollectableRow) (idempotency.Record, error) {
	var (
		rec      idempotency.Record
		fp, body []byte
		point    string
		status   int
		location string
	)
	err := row.Scan(&rec.MerchantID, &rec.Key, &fp, &point, &rec.PaymentID, &rec.Acquirer,
		&status, &location, &body, &rec.InFlight, &rec.LockedAt, &rec.CreatedAt, &rec.UpdatedAt)
	if err != nil {
		return idempotency.Record{}, err
	}
	copy(rec.Fingerprint[:], fp)
	rec.RecoveryPoint = idempotency.Point(point)
	if status > 0 {
		rec.Response = &idempotency.Response{
			Status:   status,
			Location: location,
			Body:     bytes.Clone(body),
		}
	}
	return rec, nil
}
