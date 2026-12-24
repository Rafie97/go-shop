//go:build !testcost

package auth

import (
	"context"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/testdb"
	"golang.org/x/crypto/bcrypt"
)

// scripts/test.sh runs these without the testcost tag, so they check the
// password cost that real builds use.

func TestProductionCostIs12(t *testing.T) {
	hash, err := HashPassword("password123")
	if err != nil {
		t.Fatal(err)
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != 12 {
		t.Fatalf("cost = %d, err = %v, want 12", cost, err)
	}
}

func TestProductionCostLoginUnknownUserTakesAsLongAsWrongPassword(t *testing.T) {
	pool := testdb.New(t)
	a := New(pool, time.Hour)
	ctx := context.Background()

	if err := a.CreateFirstAdmin(ctx, RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}

	measure := func(username, password string) time.Duration {
		start := time.Now()
		_, _ = a.Login(ctx, LoginInput{Username: username, Password: password})
		return time.Since(start)
	}

	wrongPassword := measure("boss", "not-the-password")
	unknownUser := measure("nobody-here", "not-the-password")

	// Both paths must run bcrypt, so both take tens of milliseconds. The
	// bounds are generous to avoid flaking on slow machines while still
	// catching a missing dummy compare (which would be microseconds).
	if wrongPassword < 20*time.Millisecond {
		t.Fatalf("wrong-password login too fast: %v", wrongPassword)
	}
	if unknownUser < 20*time.Millisecond {
		t.Fatalf("unknown-user login too fast (%v) — dummy compare missing", unknownUser)
	}
}
