package db_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/db"
)

type schemaShape struct {
	Tables      []string
	Columns     []string
	Constraints []string
	Indexes     []string
	Sequences   []string
}

func shapeOf(t *testing.T, pool *pgxpool.Pool, schema string) schemaShape {
	t.Helper()
	ctx := context.Background()
	shape := schemaShape{}

	collect := func(query string, dest *[]string, scan func(pgx.Rows) (string, error)) {
		t.Helper()
		rows, err := pool.Query(ctx, query, schema)
		if err != nil {
			t.Fatalf("reading schema shape: %v", err)
		}
		defer rows.Close()
		for rows.Next() {
			line, err := scan(rows)
			if err != nil {
				t.Fatalf("scanning schema shape: %v", err)
			}
			*dest = append(*dest, strings.ReplaceAll(line, schema, "<schema>"))
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("reading schema shape: %v", err)
		}
	}

	collect(`SELECT tablename FROM pg_tables WHERE schemaname = $1 ORDER BY tablename`,
		&shape.Tables, func(rows pgx.Rows) (string, error) {
			var name string
			err := rows.Scan(&name)
			return name, err
		})

	collect(`
		SELECT table_name, column_name, data_type, udt_name, is_nullable,
		       COALESCE(column_default, ''), COALESCE(character_maximum_length::text, ''),
		       COALESCE(numeric_precision::text, ''), COALESCE(numeric_scale::text, ''),
		       is_identity, COALESCE(identity_generation, ''), COALESCE(identity_start, ''),
		       COALESCE(identity_increment, ''), is_generated, COALESCE(generation_expression, '')
		FROM information_schema.columns
		WHERE table_schema = $1
		ORDER BY table_name, ordinal_position`,
		&shape.Columns, func(rows pgx.Rows) (string, error) {
			var cols [15]string
			err := rows.Scan(&cols[0], &cols[1], &cols[2], &cols[3], &cols[4], &cols[5], &cols[6],
				&cols[7], &cols[8], &cols[9], &cols[10], &cols[11], &cols[12], &cols[13], &cols[14])
			return strings.Join(cols[:], "|"), err
		})

	collect(`
		SELECT c.relname, con.contype::text, con.conname, pg_get_constraintdef(con.oid)
		FROM pg_constraint con
		JOIN pg_class c ON c.oid = con.conrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1
		ORDER BY c.relname, con.conname`,
		&shape.Constraints, func(rows pgx.Rows) (string, error) {
			var table, kind, name, def string
			err := rows.Scan(&table, &kind, &name, &def)
			return table + "|" + kind + "|" + name + "|" + def, err
		})

	collect(`
		SELECT c.relname, pg_get_indexdef(i.indexrelid)
		FROM pg_index i
		JOIN pg_class c ON c.oid = i.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = $1
		ORDER BY c.relname, pg_get_indexdef(i.indexrelid)`,
		&shape.Indexes, func(rows pgx.Rows) (string, error) {
			var table, def string
			err := rows.Scan(&table, &def)
			return table + "|" + def, err
		})

	collect(`
		SELECT sequencename, data_type, start_value::text, min_value::text,
		       max_value::text, increment_by::text, cycle::text
		FROM pg_sequences
		WHERE schemaname = $1
		ORDER BY sequencename`,
		&shape.Sequences, func(rows pgx.Rows) (string, error) {
			var cols [7]string
			err := rows.Scan(&cols[0], &cols[1], &cols[2], &cols[3], &cols[4], &cols[5], &cols[6])
			return strings.Join(cols[:], "|"), err
		})

	return shape
}

func describeShapeDiff(want, got schemaShape) string {
	var out strings.Builder
	section := func(name string, wantLines, gotLines []string) {
		if reflect.DeepEqual(wantLines, gotLines) {
			return
		}
		fmt.Fprintf(&out, "%s differ:\n", name)
		for _, line := range missingFrom(gotLines, wantLines) {
			fmt.Fprintf(&out, "  only in migrations: %s\n", line)
		}
		for _, line := range missingFrom(wantLines, gotLines) {
			fmt.Fprintf(&out, "  only in schema.sql: %s\n", line)
		}
	}
	section("tables", want.Tables, got.Tables)
	section("columns", want.Columns, got.Columns)
	section("constraints", want.Constraints, got.Constraints)
	section("indexes", want.Indexes, got.Indexes)
	section("sequences", want.Sequences, got.Sequences)
	return out.String()
}

func missingFrom(all, other []string) []string {
	present := make(map[string]bool, len(other))
	for _, line := range other {
		present[line] = true
	}
	var out []string
	for _, line := range all {
		if !present[line] {
			out = append(out, line)
		}
	}
	return out
}

func TestSchemaSQLMatchesStartupMigrations(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping DB-backed test")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	sqlSchema := "goshop_sql_" + suffix
	migSchema := "goshop_mig_" + suffix
	for _, schema := range []string{sqlSchema, migSchema} {
		if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
			admin.Close()
			t.Fatalf("creating schema %s: %v", schema, err)
		}
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+sqlSchema+" CASCADE")
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+migSchema+" CASCADE")
		admin.Close()
	})

	schemaPool := poolForSchema(t, url, sqlSchema)
	migPool := poolForSchema(t, url, migSchema)

	schemaSQL, err := os.ReadFile(filepath.Join("..", "..", "db", "schema.sql"))
	if err != nil {
		t.Fatalf("reading db/schema.sql: %v", err)
	}
	if _, err := schemaPool.Exec(ctx, string(schemaSQL)); err != nil {
		t.Fatalf("loading db/schema.sql: %v", err)
	}

	if err := db.Migrate(migPool); err != nil {
		t.Fatalf("running startup migrations: %v", err)
	}
	if err := db.Migrate(migPool); err != nil {
		t.Fatalf("running startup migrations again: %v", err)
	}

	sqlShape := shapeOf(t, schemaPool, sqlSchema)
	migShape := shapeOf(t, migPool, migSchema)
	if !reflect.DeepEqual(sqlShape, migShape) {
		t.Fatalf("db/schema.sql and the startup migrations differ:\n%s", describeShapeDiff(sqlShape, migShape))
	}

	// Running the migrations on the schema.sql schema must change nothing.
	if err := db.Migrate(schemaPool); err != nil {
		t.Fatalf("migrating the db/schema.sql schema: %v", err)
	}
	after := shapeOf(t, schemaPool, sqlSchema)
	if !reflect.DeepEqual(sqlShape, after) {
		t.Fatalf("the startup migrations changed the db/schema.sql schema:\n%s", describeShapeDiff(sqlShape, after))
	}
}

func poolForSchema(t *testing.T, url, schema string) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("parsing test database URL: %v", err)
	}
	if cfg.ConnConfig.RuntimeParams == nil {
		cfg.ConnConfig.RuntimeParams = map[string]string{}
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatalf("creating pool for schema %s: %v", schema, err)
	}
	t.Cleanup(pool.Close)
	return pool
}
