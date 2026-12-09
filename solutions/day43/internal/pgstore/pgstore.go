// Package pgstore implements payd's stores on Postgres with pgx: the
// ledger (ledger.Store) and payments (payment.Repository).
//
// pgx is used directly rather than through database/sql: native types
// (arrays, timestamptz), batches, and a pool built for Postgres. The
// database/sql equivalents are noted where they differ.
package pgstore

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// querier is the subset of *pgxpool.Pool and pgx.Tx used by stores that can
// run either standalone or inside a shared Transactor transaction.
type querier interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	SendBatch(ctx context.Context, b *pgx.Batch) pgx.BatchResults
}

// Config tunes the connection pool. Zero fields keep pgx's defaults or the
// values in the URL (pool_max_conns=..., and so on).
type Config struct {
	// MaxConns caps open connections. Every connection is a Postgres
	// backend process (~10MB), so the sum over all replicas must stay
	// under the server's max_connections. A request that finds the pool
	// empty waits until its context ends: the context is the acquire
	// timeout.
	MaxConns int32
	MinConns int32
	// MaxConnLifetime recycles connections, so a pool rebalances after a
	// failover or a load balancer change instead of pinning old backends.
	MaxConnLifetime time.Duration
	MaxConnIdleTime time.Duration

	// StatementTimeout is enforced by the server on every statement: the
	// backstop for a query whose client forgot a deadline.
	StatementTimeout time.Duration
	// IdleInTxTimeout kills sessions that sit in an open transaction (a
	// bug, or a goroutine stuck between BEGIN and COMMIT). Idle
	// transactions hold locks and block vacuum.
	IdleInTxTimeout time.Duration
}

// Open connects a pool and checks it with a ping.
func Open(ctx context.Context, url string, c Config) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		// The error can echo the URL; don't wrap it with the password in.
		return nil, errors.New("pgstore: invalid database URL")
	}
	if c.MaxConns > 0 {
		cfg.MaxConns = c.MaxConns
	}
	if c.MinConns > 0 {
		cfg.MinConns = c.MinConns
	}
	if c.MaxConnLifetime > 0 {
		cfg.MaxConnLifetime = c.MaxConnLifetime
	}
	if c.MaxConnIdleTime > 0 {
		cfg.MaxConnIdleTime = c.MaxConnIdleTime
	}
	rp := cfg.ConnConfig.RuntimeParams
	if c.StatementTimeout > 0 {
		rp["statement_timeout"] = strconv.FormatInt(c.StatementTimeout.Milliseconds(), 10)
	}
	if c.IdleInTxTimeout > 0 {
		rp["idle_in_transaction_session_timeout"] = strconv.FormatInt(c.IdleInTxTimeout.Milliseconds(), 10)
	}
	if rp["application_name"] == "" {
		rp["application_name"] = "payd" // shows up in pg_stat_activity
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("pgstore: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("pgstore: ping: %w", err)
	}
	return pool, nil
}

// maxAttempts bounds InTx retries. Contention that survives five jittered
// attempts is a design problem, not bad luck.
const maxAttempts = 5

// InTx runs fn in a transaction and commits it. When Postgres aborts the
// transaction with a serialization failure (40001) or a deadlock (40P01),
// InTx runs fn again from BEGIN: those errors mean "nothing happened, try
// again", and under SERIALIZABLE they're part of normal operation.
//
// So fn may run more than once and must have no effects outside tx: no
// HTTP calls, no channel sends, no appending to a caller's slice without
// resetting it first.
func InTx(ctx context.Context, pool *pgxpool.Pool, opts pgx.TxOptions, fn func(pgx.Tx) error) error {
	for attempt := 1; ; attempt++ {
		err := pgx.BeginTxFunc(ctx, pool, opts, fn)
		if err == nil || !Retryable(err) || attempt == maxAttempts {
			return err
		}
		// Full jitter, 0..2^attempt ms: retries from colliding
		// transactions spread out instead of colliding again.
		wait := time.Duration(rand.Int64N(int64(time.Millisecond) << attempt))
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return errors.Join(err, ctx.Err())
		case <-t.C:
		}
	}
}

// Retryable reports whether err aborted a transaction in a way that makes
// re-running it from the start safe and likely to succeed.
func Retryable(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && (pgErr.Code == "40001" || pgErr.Code == "40P01") // serialization_failure, deadlock_detected
}
