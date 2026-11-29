package pgstore_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/internal/idempotency"
	"example.com/payd/internal/ledger"
	"example.com/payd/internal/money"
	"example.com/payd/internal/outbox"
	"example.com/payd/internal/payment"
	"example.com/payd/internal/pgstore"
	"example.com/payd/internal/storetest"
	"example.com/payd/internal/testdb"
	"example.com/payd/internal/webhook"
)

func TestMain(m *testing.M) { testdb.Main(m) }

func TestLedgerConformance(t *testing.T) {
	storetest.Ledger(t, func(t *testing.T) ledger.Store { return pgstore.NewLedger(testdb.New(t)) })
}

func TestPaymentsConformance(t *testing.T) {
	storetest.Payments(t, func(t *testing.T) payment.Repository { return pgstore.NewPayments(testdb.New(t)) })
}

func TestIdempotencyConformance(t *testing.T) {
	storetest.Idempotency(t, func(t *testing.T, cfg idempotency.Config) idempotency.Store {
		return pgstore.NewIdempotency(testdb.New(t), cfg)
	})
}

func TestOutboxConformance(t *testing.T) {
	storetest.Outbox(t, func(t *testing.T) outbox.Store { return pgstore.NewOutbox(testdb.New(t)) })
}

func TestWebhooksConformance(t *testing.T) {
	storetest.Webhooks(t, func(t *testing.T) webhook.Store { return pgstore.NewWebhooks(testdb.New(t)) })
}

func TestWebhooksDispatchConformance(t *testing.T) {
	storetest.WebhooksDispatch(t, func(t *testing.T, now func() time.Time) webhook.Store {
		return pgstore.NewWebhooks(testdb.New(t), now)
	})
}

func TestAtomicServiceConformance(t *testing.T) {
	storetest.AtomicService(t, func(t *testing.T) storetest.AtomicEnv {
		pool := testdb.New(t)
		return storetest.AtomicEnv{
			Ledger:   pgstore.NewLedger(pool),
			Payments: pgstore.NewPayments(pool),
			Outbox:   pgstore.NewOutbox(pool),
			Tx:       pgstore.NewTransactor(pool),
		}
	})
}

// A full pool makes callers wait, and the caller's context is the only
// acquire timeout there is.
func TestPoolExhaustionHonoursContext(t *testing.T) {
	pool, err := pgstore.Open(t.Context(), testdb.URL(t), pgstore.Config{MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	l := pgstore.NewLedger(pool)
	if err := l.CreateAccount(t.Context(), ledger.Account{ID: "cash", Type: ledger.Asset, Currency: money.USD}); err != nil {
		t.Fatal(err)
	}

	// Two "leaked" connections: say, rows that were never closed.
	var held []*pgxpool.Conn
	for range 2 {
		c, err := pool.Acquire(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = l.Balance(ctx, "cash")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Balance with an exhausted pool: error = %v, want DeadlineExceeded", err)
	}
	if waited := time.Since(start); waited < 90*time.Millisecond {
		t.Errorf("returned after %v; it should have waited for the deadline", waited)
	}
	if st := pool.Stat(); st.EmptyAcquireCount() == 0 {
		t.Error("pool stats don't show a wait for an empty pool")
	}

	for _, c := range held {
		c.Release()
	}
	if _, err := l.Balance(t.Context(), "cash"); err != nil {
		t.Errorf("Balance after release: %v", err)
	}
}

// Under SERIALIZABLE, a read-modify-write that races another transaction
// is aborted with 40001. This interleaves two transactions by hand to
// show it deterministically.
func TestSerializationFailureIsRetryable(t *testing.T) {
	pool := counterDB(t)
	ctx := t.Context()
	serializable := pgx.TxOptions{IsoLevel: pgx.Serializable}

	tx1, err := pool.BeginTx(ctx, serializable)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx1.Rollback(ctx) }()
	var n int
	if err := tx1.QueryRow(ctx, "SELECT n FROM counter WHERE id = 1").Scan(&n); err != nil {
		t.Fatal(err)
	}

	// Another transaction increments and commits in between.
	if _, err := pool.Exec(ctx, "UPDATE counter SET n = n + 1 WHERE id = 1"); err != nil {
		t.Fatal(err)
	}

	_, err = tx1.Exec(ctx, "UPDATE counter SET n = $1 WHERE id = 1", n+1)
	if !pgstore.Retryable(err) {
		t.Fatalf("stale write under SERIALIZABLE: error = %v, want a retryable 40001", err)
	}
}

// InTx re-runs the whole function after a serialization failure, so the
// second attempt reads the committed value and the increment isn't lost.
func TestInTxRetriesFromTheStart(t *testing.T) {
	pool := counterDB(t)
	ctx := t.Context()
	var attempts atomic.Int32
	err := pgstore.InTx(ctx, pool, pgx.TxOptions{IsoLevel: pgx.Serializable}, func(tx pgx.Tx) error {
		attempt := attempts.Add(1)
		var n int
		if err := tx.QueryRow(ctx, "SELECT n FROM counter WHERE id = 1").Scan(&n); err != nil {
			return err
		}
		if attempt == 1 { // a concurrent writer sneaks in, once
			if _, err := pool.Exec(ctx, "UPDATE counter SET n = n + 1 WHERE id = 1"); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "UPDATE counter SET n = $1 WHERE id = 1", n+1)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if attempts.Load() != 2 {
		t.Errorf("fn ran %d times, want 2", attempts.Load())
	}
	var n int
	if err := pool.QueryRow(ctx, "SELECT n FROM counter WHERE id = 1").Scan(&n); err != nil || n != 2 {
		t.Errorf("counter = %d, %v; want 2 (both increments kept)", n, err)
	}
}

func TestInTxDoesNotRetryOtherErrors(t *testing.T) {
	pool := counterDB(t)
	var attempts int
	boom := errors.New("boom")
	err := pgstore.InTx(t.Context(), pool, pgx.TxOptions{}, func(pgx.Tx) error {
		attempts++
		return boom
	})
	if !errors.Is(err, boom) || attempts != 1 {
		t.Errorf("InTx = %v after %d attempts; want boom after 1", err, attempts)
	}
}

func counterDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := testdb.New(t)
	if _, err := pool.Exec(t.Context(), `CREATE TABLE counter (id int PRIMARY KEY, n int NOT NULL);
		INSERT INTO counter VALUES (1, 0)`); err != nil {
		t.Fatal(err)
	}
	return pool
}
