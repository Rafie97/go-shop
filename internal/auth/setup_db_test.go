package auth

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/testdb"
)

func TestCreateFirstAdminRejectsSecondAdmin(t *testing.T) {
	pool := testdb.New(t)
	a := New(pool, time.Hour)
	ctx := context.Background()

	if err := a.CreateFirstAdmin(ctx, RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatalf("first admin: %v", err)
	}

	err := a.CreateFirstAdmin(ctx, RegisterInput{Username: "other", Password: "password123", Name: "Other"})
	if !errors.Is(err, ErrSetupComplete) {
		t.Fatalf("second setup err = %v, want ErrSetupComplete", err)
	}

	var owners, users int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE is_owner`).Scan(&owners); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&users); err != nil {
		t.Fatal(err)
	}
	if owners != 1 || users != 1 {
		t.Fatalf("owners=%d users=%d, want 1 and 1", owners, users)
	}
	var roleID string
	if err := pool.QueryRow(ctx, `SELECT role_id::text FROM users WHERE is_owner`).Scan(&roleID); err != nil {
		t.Fatal(err)
	}
	if roleID != RoleAdminID.String() {
		t.Fatalf("owner role = %s, want the Admin role", roleID)
	}
}

func TestCreateFirstAdminConcurrentOnlyOneWins(t *testing.T) {
	pool := testdb.New(t)
	a := New(pool, time.Hour)
	ctx := context.Background()

	const attempts = 4
	start := make(chan struct{})
	results := make(chan error, attempts)

	var wg sync.WaitGroup
	for i := 0; i < attempts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			results <- a.CreateFirstAdmin(ctx, RegisterInput{
				Username: fmt.Sprintf("admin%d", i),
				Password: "password123",
				Name:     "Admin",
			})
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	successes, rejected := 0, 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrSetupComplete):
			rejected++
		default:
			t.Fatalf("unexpected setup error: %v", err)
		}
	}
	if successes != 1 || rejected != attempts-1 {
		t.Fatalf("successes=%d rejected=%d, want 1 and %d", successes, rejected, attempts-1)
	}

	var owners int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM users WHERE is_owner`).Scan(&owners); err != nil {
		t.Fatal(err)
	}
	if owners != 1 {
		t.Fatalf("owners = %d, want 1", owners)
	}
}

func TestLoginRejectsDisabledAccount(t *testing.T) {
	pool := testdb.New(t)
	a := New(pool, time.Hour)
	ctx := context.Background()

	if err := a.CreateFirstAdmin(ctx, RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE users SET disabled = TRUE WHERE username = 'boss'`); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Login(ctx, LoginInput{Username: "boss", Password: "password123"}); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("disabled login err = %v, want ErrInvalidCredentials", err)
	}
}

func TestLoginUnknownUserTakesAsLongAsWrongPassword(t *testing.T) {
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
