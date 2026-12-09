package migrations_test

import (
	"slices"
	"sync"
	"testing"
	"testing/fstest"

	"example.com/payd/internal/testdb"
	"example.com/payd/migrations"
)

func TestMain(m *testing.M) { testdb.Main(m) }

func TestUpAppliesOnce(t *testing.T) {
	pool := testdb.Empty(t)
	got, err := migrations.Up(t.Context(), pool)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"0001_ledger", "0002_payments", "0003_idempotency", "0004_outbox", "0005_webhooks"}; !slices.Equal(got, want) {
		t.Errorf("first Up applied %v, want %v", got, want)
	}
	got, err = migrations.Up(t.Context(), pool)
	if err != nil || len(got) != 0 {
		t.Errorf("second Up applied %v, %v; want nothing", got, err)
	}
}

// Several replicas starting at once: the advisory lock queues them, and
// each migration still runs exactly once.
func TestConcurrentUp(t *testing.T) {
	pool := testdb.Empty(t)
	var (
		mu    sync.Mutex
		total []string
		wg    sync.WaitGroup
	)
	for range 8 {
		wg.Go(func() {
			got, err := migrations.Up(t.Context(), pool)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			total = append(total, got...)
			mu.Unlock()
		})
	}
	wg.Wait()
	slices.Sort(total)
	if want := []string{"0001_ledger", "0002_payments", "0003_idempotency", "0004_outbox", "0005_webhooks"}; !slices.Equal(total, want) {
		t.Errorf("8 concurrent Ups applied %v in total, want %v", total, want)
	}
}

// DDL is transactional in Postgres: a failing migration takes the ones
// before it in the same run down with it.
func TestFailedRunRollsBack(t *testing.T) {
	pool := testdb.Empty(t)
	fsys := fstest.MapFS{
		"0001_ok.sql":  {Data: []byte("CREATE TABLE a (x int);")},
		"0002_bad.sql": {Data: []byte("CREATE TABLE b (x int); SELECT 1/0;")},
	}
	if _, err := migrations.Apply(t.Context(), pool, fsys); err == nil {
		t.Fatal("Apply with a failing migration succeeded")
	}
	var a, versions *string
	if err := pool.QueryRow(t.Context(),
		"SELECT to_regclass('a')::text, to_regclass('schema_migrations')::text").Scan(&a, &versions); err != nil {
		t.Fatal(err)
	}
	if a != nil || versions != nil {
		t.Errorf("after a failed run: table a = %v, schema_migrations = %v; want neither", a, versions)
	}
}

func TestBadFileName(t *testing.T) {
	fsys := fstest.MapFS{"1_init.sql": {Data: []byte("SELECT 1")}}
	// The name check runs before any database access, so no pool needed.
	if _, err := migrations.Apply(t.Context(), nil, fsys); err == nil {
		t.Error("Apply accepted 1_init.sql")
	}
}
