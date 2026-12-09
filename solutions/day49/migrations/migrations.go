// Package migrations holds payd's schema as numbered SQL files, embedded in
// the binary, and a small runner that applies them.
//
// Files are named NNNN_description.sql and run in name order. Never edit a
// file that has shipped: add a new one.
package migrations

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed *.sql
var files embed.FS

// FS returns the embedded migration files.
func FS() fs.FS { return files }

// lockKey is an arbitrary constant: every payd process that migrates takes
// the same advisory lock, so replicas starting together queue up instead
// of racing to create the same tables.
const lockKey int64 = 0x70617964 // "payd"

var name = regexp.MustCompile(`^[0-9]{4}_[a-z0-9_]+\.sql$`)

// Up applies the embedded migrations that haven't run yet and returns the
// versions it applied.
func Up(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	return Apply(ctx, pool, files)
}

// Apply applies the *.sql files in fsys that aren't recorded in
// schema_migrations yet.
//
// Everything runs in ONE transaction: Postgres DDL is transactional, so a
// failing migration leaves the schema exactly as it was. (Statements that
// can't run in a transaction, like CREATE INDEX CONCURRENTLY, need a
// separate, non-transactional step; payd has none yet.)
func Apply(ctx context.Context, pool *pgxpool.Pool, fsys fs.FS) ([]string, error) {
	paths, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	slices.Sort(paths)
	for _, p := range paths {
		if !name.MatchString(p) {
			return nil, fmt.Errorf("migrations: %q is not named NNNN_description.sql", p)
		}
	}

	var applied []string
	err = pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		// Transaction-scoped: released at COMMIT or ROLLBACK, even if this
		// process dies, so it can never leak onto a pooled connection.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
			version    text        PRIMARY KEY,
			applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, "SELECT version FROM schema_migrations")
		done, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, p := range paths {
			version := strings.TrimSuffix(p, ".sql")
			if slices.Contains(done, version) {
				continue
			}
			sql, err := fs.ReadFile(fsys, p)
			if err != nil {
				return err
			}
			// No arguments: pgx uses the simple protocol, which allows
			// several statements in one string.
			if _, err := tx.Exec(ctx, string(sql)); err != nil {
				return fmt.Errorf("migrations: %s: %w", p, err)
			}
			if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version) VALUES ($1)", version); err != nil {
				return err
			}
			applied = append(applied, version)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return applied, nil
}
