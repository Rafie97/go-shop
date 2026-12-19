package guestid

import (
	"bytes"
	"context"
	"testing"

	"github.com/rafa/go-shop/internal/testdb"
)

func TestLoadOrCreatePersistsKey(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()

	first, err := LoadOrCreate(ctx, pool)
	if err != nil {
		t.Fatalf("first LoadOrCreate: %v", err)
	}
	if len(first) != keyBytes {
		t.Fatalf("key length = %d, want %d", len(first), keyBytes)
	}

	second, err := LoadOrCreate(ctx, pool)
	if err != nil {
		t.Fatalf("second LoadOrCreate: %v", err)
	}
	if !bytes.Equal(first, second) {
		t.Fatal("LoadOrCreate should reuse the stored key")
	}

	var stored string
	if err := pool.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, settingsKey).Scan(&stored); err != nil {
		t.Fatalf("key row missing: %v", err)
	}
}
