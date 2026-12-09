// Package testdb gives each test its own throwaway Postgres database.
//
// The server comes from one of two places:
//
//   - TEST_DATABASE_URL, a postgres:// URL with rights to create
//     databases, for a server you run yourself (make deps-up starts one
//     in a Podman pod), or
//   - a testcontainers Postgres on Podman, started once per test binary,
//     when the tests are built with -tags=integration.
//
// With neither, database tests skip, so plain `go test ./...` stays fast
// and needs nothing installed.
//
// Each test gets a fresh database cloned from a migrated template
// (CREATE DATABASE ... TEMPLATE is a file copy, ~10ms), so tests can run
// in parallel and never see each other's rows.
package testdb

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"example.com/payd/migrations"
)

// startContainer is set by container.go in -tags=integration builds. It
// returns a superuser URL and a function that removes the container.
var startContainer func(context.Context) (url string, stop func(), err error)

var (
	setupOnce sync.Once
	setupErr  error
	skipMsg   string
	adminURL  string
	template  string
	stopFn    func()

	createMu sync.Mutex // CREATE DATABASE ... TEMPLATE, one at a time
)

// Main runs the package's tests, then drops the template database and
// stops the container if testdb started them. Call it from TestMain in
// every package that uses New:
//
//	func TestMain(m *testing.M) { testdb.Main(m) }
func Main(m *testing.M) {
	code := m.Run()
	if template != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if err := exec(ctx, adminURL, "DROP DATABASE IF EXISTS "+pgx.Identifier{template}.Sanitize()+" WITH (FORCE)"); err != nil {
			fmt.Fprintln(os.Stderr, "testdb: drop template:", err)
		}
		cancel()
	}
	if stopFn != nil {
		stopFn()
	}
	os.Exit(code)
}

// New returns a pool on a new, fully migrated database that is dropped
// when the test ends. It skips the test when no Postgres is configured.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return connect(t, create(t, true))
}

// Empty is New without the migrations: an empty database, for testing
// the migration runner itself.
func Empty(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return connect(t, create(t, false))
}

// URL creates a new, fully migrated database like New and returns its
// URL, for code that opens its own pool (pgstore.Open, cmd/payd).
func URL(t testing.TB) string {
	t.Helper()
	return create(t, true)
}

func connect(t testing.TB, url string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), url)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	t.Cleanup(pool.Close) // cleanups run last-in first-out: before the DROP
	return pool
}

// create makes a database and returns its URL; it's dropped (WITH FORCE,
// closing any connections left) when the test ends.
func create(t testing.TB, migrated bool) string {
	t.Helper()
	if testing.Short() {
		t.Skip("testdb: skipped in -short mode")
	}
	setupOnce.Do(setup)
	if skipMsg != "" {
		t.Skip(skipMsg)
	}
	if setupErr != nil {
		t.Fatalf("testdb: %v", setupErr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := "t_" + rand.Text()[:16]
	stmt := "CREATE DATABASE " + pgx.Identifier{db}.Sanitize()
	if migrated {
		stmt += " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	}
	createMu.Lock()
	err := exec(ctx, adminURL, stmt)
	createMu.Unlock()
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := exec(ctx, adminURL, "DROP DATABASE IF EXISTS "+pgx.Identifier{db}.Sanitize()+" WITH (FORCE)"); err != nil {
			t.Errorf("testdb: drop %s: %v", db, err)
		}
	})
	return withDatabase(adminURL, db)
}

// withDatabase returns url pointing at database db instead.
func withDatabase(raw, db string) string {
	u, err := url.Parse(raw)
	if err != nil {
		panic("testdb: TEST_DATABASE_URL must be a postgres:// URL") // checked in setup
	}
	u.Path = "/" + db
	return u.String()
}

func setup() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	adminURL = os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		if startContainer == nil {
			skipMsg = "testdb: set TEST_DATABASE_URL (see `make deps-up`) or run with -tags=integration"
			return
		}
		adminURL, stopFn, setupErr = startContainer(ctx)
		if setupErr != nil {
			return
		}
	}

	if u, err := url.Parse(adminURL); err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		setupErr = errors.New("TEST_DATABASE_URL must be a postgres:// URL")
		return
	}

	// The template: a database with every migration applied, cloned by New.
	template = "tmpl_" + rand.Text()[:16]
	if setupErr = exec(ctx, adminURL, "CREATE DATABASE "+pgx.Identifier{template}.Sanitize()); setupErr != nil {
		template = ""
		return
	}
	pool, err := pgxpool.New(ctx, withDatabase(adminURL, template))
	if err != nil {
		setupErr = err
		return
	}
	defer pool.Close() // a template can't be cloned while anyone is connected
	if _, err := migrations.Up(ctx, pool); err != nil {
		setupErr = fmt.Errorf("migrate template: %w", err)
	}
}

// exec runs one statement on its own connection. CREATE/DROP DATABASE
// can't run inside a transaction, and shouldn't hold a pooled connection.
func exec(ctx context.Context, dsn, sql string) error {
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	_, err = conn.Exec(ctx, sql)
	return err
}
