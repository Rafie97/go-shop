// Package testdb creates isolated, migrated Postgres schemas for DB-backed
// tests. Tests are skipped when TEST_DATABASE_URL is not set.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/db"
)

// The migrations run once per test process into a template schema. Each test
// gets a fresh copy of that schema, which is much faster than running every
// migration again. The template stays in the throwaway test database, so two
// test runs never share it.
var (
	templateOnce sync.Once
	templateName string
	adminPool    *pgxpool.Pool
	templateErr  error
)

func setupTemplate(url string) (string, *pgxpool.Pool, error) {
	templateOnce.Do(func() {
		ctx := context.Background()
		admin, err := pgxpool.New(ctx, url)
		if err != nil {
			templateErr = fmt.Errorf("connecting to test database: %w", err)
			return
		}

		name := "goshop_tmpl_" + randomHex(6)
		if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{name}.Sanitize()); err != nil {
			admin.Close()
			templateErr = fmt.Errorf("creating template schema: %w", err)
			return
		}

		cfg, err := pgxpool.ParseConfig(url)
		if err != nil {
			admin.Close()
			templateErr = fmt.Errorf("parsing test database URL: %w", err)
			return
		}
		if cfg.ConnConfig.RuntimeParams == nil {
			cfg.ConnConfig.RuntimeParams = map[string]string{}
		}
		cfg.ConnConfig.RuntimeParams["search_path"] = name
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{name}.Sanitize()+" CASCADE")
			admin.Close()
			templateErr = fmt.Errorf("creating template pool: %w", err)
			return
		}
		if err := db.Migrate(pool); err != nil {
			pool.Close()
			_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{name}.Sanitize()+" CASCADE")
			admin.Close()
			templateErr = fmt.Errorf("migrating template schema: %w", err)
			return
		}
		pool.Close()
		templateName = name
		adminPool = admin
	})
	return templateName, adminPool, templateErr
}

// New returns a pool whose search_path points at a fresh schema copied from
// the migrated template schema. The schema is dropped when the test finishes.
func New(t *testing.T) *pgxpool.Pool {
	t.Helper()

	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping DB-backed test")
	}

	template, admin, err := setupTemplate(url)
	if err != nil {
		t.Fatalf("preparing test template: %v", err)
	}

	ctx := context.Background()
	schema := "goshop_test_" + randomHex(6)
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatalf("creating test schema: %v", err)
	}
	if err := copySchema(ctx, admin, template, schema); err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		t.Fatalf("copying test schema: %v", err)
	}

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parsing test database URL: %v", err)
	}
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		t.Fatalf("creating test pool: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
	})

	return pool
}

// copySchema copies tables, their constraints, indexes and defaults from the
// template schema, then adds the foreign keys. Postgres's LIKE ... INCLUDING
// ALL copies everything except foreign keys.
func copySchema(ctx context.Context, admin *pgxpool.Pool, template, schema string) error {
	rows, err := admin.Query(ctx,
		`SELECT tablename FROM pg_tables WHERE schemaname = $1 ORDER BY tablename`, template)
	if err != nil {
		return err
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return err
		}
		tables = append(tables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	tx, err := admin.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Foreign key definitions are unqualified when the template schema is on
	// the search path, so they resolve to the new schema when applied there.
	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+pgx.Identifier{template}.Sanitize()); err != nil {
		return err
	}
	fkRows, err := tx.Query(ctx, `
		SELECT c.relname, con.conname, pg_get_constraintdef(con.oid)
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE con.contype = 'f' AND n.nspname = $1
		ORDER BY c.relname, con.conname
	`, template)
	if err != nil {
		return err
	}
	type foreignKey struct {
		table string
		name  string
		def   string
	}
	var fks []foreignKey
	for fkRows.Next() {
		var fk foreignKey
		if err := fkRows.Scan(&fk.table, &fk.name, &fk.def); err != nil {
			fkRows.Close()
			return err
		}
		fks = append(fks, fk)
	}
	fkRows.Close()
	if err := fkRows.Err(); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, "SET LOCAL search_path TO "+pgx.Identifier{schema}.Sanitize()); err != nil {
		return err
	}
	for _, table := range tables {
		stmt := fmt.Sprintf("CREATE TABLE %s (LIKE %s INCLUDING ALL)",
			pgx.Identifier{schema, table}.Sanitize(),
			pgx.Identifier{template, table}.Sanitize())
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("copying table %s: %w", table, err)
		}
	}
	for _, fk := range fks {
		stmt := fmt.Sprintf("ALTER TABLE %s ADD CONSTRAINT %s %s",
			pgx.Identifier{schema, fk.table}.Sanitize(),
			pgx.Identifier{fk.name}.Sanitize(),
			fk.def)
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("copying foreign key %s on %s: %w", fk.name, fk.table, err)
		}
	}
	// Copy the rows the migrations seeded (the starting roles and the seed
	// markers), so every test starts from the same state as a migrated schema.
	for _, table := range tables {
		stmt := fmt.Sprintf("INSERT INTO %s OVERRIDING SYSTEM VALUE SELECT * FROM %s",
			pgx.Identifier{schema, table}.Sanitize(),
			pgx.Identifier{template, table}.Sanitize())
		if _, err := tx.Exec(ctx, stmt); err != nil {
			return fmt.Errorf("copying rows of %s: %w", table, err)
		}
	}
	return tx.Commit(ctx)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "fallback"
	}
	return hex.EncodeToString(b)
}
