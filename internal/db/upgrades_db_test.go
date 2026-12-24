package db_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/db"
)

// rowSnapshot returns "count|md5" for every table in schema in one query.
func rowSnapshot(t *testing.T, pool *pgxpool.Pool, schema string) map[string]string {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx,
		`SELECT tablename FROM pg_tables WHERE schemaname = $1 ORDER BY tablename`, schema)
	if err != nil {
		t.Fatalf("listing tables: %v", err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	parts := make([]string, 0, len(tables))
	for _, table := range tables {
		ident := pgx.Identifier{schema, table}.Sanitize()
		parts = append(parts, fmt.Sprintf(
			`SELECT '%s' AS t, count(*)::text || '|' || md5(COALESCE(string_agg(x::text, E'\n' ORDER BY x::text), '')) AS v FROM %s x`,
			table, ident))
	}
	query := strings.Join(parts, " UNION ALL ") + " ORDER BY 1"

	snapshot := map[string]string{}
	snapRows, err := pool.Query(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	defer snapRows.Close()
	for snapRows.Next() {
		var table, value string
		if err := snapRows.Scan(&table, &value); err != nil {
			t.Fatal(err)
		}
		snapshot[table] = value
	}
	if err := snapRows.Err(); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func snapshotCount(t *testing.T, value string) int {
	t.Helper()
	count, _, ok := strings.Cut(value, "|")
	if !ok {
		t.Fatalf("bad snapshot value %q", value)
	}
	n, err := strconv.Atoi(count)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestEveryUpgradeFixtureKeepsRowsAndIsIdempotent loads each saved release
// schema and its sample rows, upgrades it, and checks that no row is lost and
// that a second upgrade changes neither the schema nor any row.
func TestEveryUpgradeFixtureKeepsRowsAndIsIdempotent(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; skipping DB-backed test")
	}
	fixtures, err := filepath.Glob(filepath.Join("testdata", "upgrades", "*.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if len(fixtures) == 0 {
		t.Fatal("no upgrade fixtures found in testdata/upgrades")
	}
	sort.Strings(fixtures)

	ctx := context.Background()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatalf("connecting to test database: %v", err)
	}
	t.Cleanup(admin.Close)

	for i, fixture := range fixtures {
		name := strings.TrimSuffix(filepath.Base(fixture), ".sql")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			schema := fmt.Sprintf("goshop_up_%d_%d", i, time.Now().UnixNano()%1_000_000)
			if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
				t.Fatalf("creating schema: %v", err)
			}
			t.Cleanup(func() {
				_, _ = admin.Exec(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
			})
			pool := poolForSchema(t, url, schema)

			fixtureSQL, err := os.ReadFile(fixture)
			if err != nil {
				t.Fatalf("reading fixture: %v", err)
			}
			if _, err := pool.Exec(ctx, string(fixtureSQL)); err != nil {
				t.Fatalf("loading fixture: %v", err)
			}

			before := rowSnapshot(t, pool, schema)
			if err := db.Migrate(pool); err != nil {
				t.Fatalf("first upgrade: %v", err)
			}
			after := rowSnapshot(t, pool, schema)
			for table, value := range before {
				upgraded, ok := after[table]
				if !ok {
					t.Fatalf("table %s disappeared during upgrade", table)
				}
				if snapshotCount(t, upgraded) < snapshotCount(t, value) {
					t.Fatalf("table %s lost rows: %s -> %s", table, value, upgraded)
				}
			}

			firstShape := shapeOf(t, pool, schema)
			if err := db.Migrate(pool); err != nil {
				t.Fatalf("second upgrade: %v", err)
			}
			if secondShape := shapeOf(t, pool, schema); !reflect.DeepEqual(firstShape, secondShape) {
				t.Fatalf("second upgrade changed the schema:\n%s", describeShapeDiff(firstShape, secondShape))
			}
			if second := rowSnapshot(t, pool, schema); !reflect.DeepEqual(after, second) {
				t.Fatalf("second upgrade changed rows: %v -> %v", after, second)
			}

			if name == "before-plan-10" {
				checkBeforePlan10Upgrade(t, pool)
			}
		})
	}
}


func checkBeforePlan10Upgrade(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	ctx := context.Background()

	var users, items, orders int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&users); err != nil || users != 3 {
		t.Fatalf("users after upgrade = %d err=%v, want 3", users, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM items`).Scan(&items); err != nil || items != 9 {
		t.Fatalf("items after upgrade = %d err=%v, want 9", items, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM orders`).Scan(&orders); err != nil || orders != 1 {
		t.Fatalf("orders after upgrade = %d err=%v, want 1", orders, err)
	}
	var barcodes, distinctBarcodes, nonNullBarcodes int
	if err := pool.QueryRow(ctx, `
		SELECT count(*), count(DISTINCT barcode), count(barcode) FROM items`,
	).Scan(&barcodes, &distinctBarcodes, &nonNullBarcodes); err != nil {
		t.Fatal(err)
	}
	if barcodes != 9 || nonNullBarcodes != 7 || distinctBarcodes != 7 {
		t.Fatalf("barcodes after upgrade: items=%d non-null=%d distinct=%d, want 9/7/7",
			barcodes, nonNullBarcodes, distinctBarcodes)
	}
	rows, err := pool.Query(ctx, `SELECT id::text, COALESCE(barcode, '<null>') FROM items ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	gotBarcodes := map[string]string{}
	for rows.Next() {
		var id, barcode string
		if err := rows.Scan(&id, &barcode); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		gotBarcodes[id] = barcode
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"aaaaaaaa-0000-0000-0000-000000000001": "111",
		"aaaaaaaa-0000-0000-0000-000000000002": "222",
		"aaaaaaaa-0000-0000-0000-000000000003": "123",
		"aaaaaaaa-0000-0000-0000-000000000004": " 123 ",
		"aaaaaaaa-0000-0000-0000-000000000005": " 456 ",
		"aaaaaaaa-0000-0000-0000-000000000006": "<null>",
		"aaaaaaaa-0000-0000-0000-000000000007": "<null>",
		"aaaaaaaa-0000-0000-0000-000000000008": "  456",
		"aaaaaaaa-0000-0000-0000-000000000009": "789",
	} {
		if got := gotBarcodes[id]; got != want {
			t.Fatalf("item %s barcode = %q, want %q", id, got, want)
		}
	}

	var roleID string
	if err := pool.QueryRow(ctx, `SELECT role_id::text FROM users WHERE username = 'boss'`).Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	if roleID != auth.RoleAdminID.String() {
		t.Fatalf("old admin role = %s, want the Admin role", roleID)
	}
	var isNull bool
	if err := pool.QueryRow(ctx, `SELECT role_id IS NULL FROM users WHERE username = 'shopper'`).Scan(&isNull); err != nil || !isNull {
		t.Fatalf("old user account should have no role (null=%v err=%v)", isNull, err)
	}
	var key string
	if err := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = 'guest_cookie_key'`).Scan(&key); err != nil || len(key) != 64 {
		t.Fatalf("guest key after upgrade = %q err=%v", key, err)
	}
}
