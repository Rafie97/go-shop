package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
)

func waitForHTTPBlockedBy(t *testing.T, pool *pgxpool.Pool, holderPID int, done <-chan *httptest.ResponseRecorder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for {
		var blocked bool
		err := pool.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM pg_stat_activity a
				WHERE a.pid <> pg_backend_pid()
				  AND a.pid <> $1
				  AND a.wait_event_type = 'Lock'
				  AND $1 = ANY(pg_blocking_pids(a.pid))
			)`, holderPID).Scan(&blocked)
		if err != nil {
			t.Fatalf("waiting for the request to block: %v", err)
		}
		if blocked {
			return
		}
		select {
		case rec := <-done:
			t.Fatalf("request finished before waiting for the staff lock: %d %s", rec.Code, rec.Body.String())
		default:
		}
		time.Sleep(time.Millisecond)
	}
}

func TestBitcoinAddressRechecksOwnershipOverHTTP(t *testing.T) {
	f := newBitcoinFixture(t)
	ctx := context.Background()
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	target, err := f.h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "other", Password: "password123", Name: "Other", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}

	blocker, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	if _, err := blocker.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		t.Fatal(err)
	}
	var holderPID int
	if err := blocker.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&holderPID); err != nil {
		t.Fatal(err)
	}
	address := f.wallet.Address("shop")
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		done <- postValues(f.r, "/admin/bitcoin/address",
			confirmed(map[string]string{"address": address}, "password123", recovery[0]), ownerToken)
	}()
	waitForHTTPBlockedBy(t, f.pool, holderPID, done)
	if _, err := blocker.Exec(ctx, `UPDATE users SET is_owner = FALSE WHERE id = $1`, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := blocker.Exec(ctx, `UPDATE users SET is_owner = TRUE WHERE id = $1`, target.ID); err != nil {
		t.Fatal(err)
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case rec := <-done:
		if rec.Code != http.StatusForbidden {
			t.Fatalf("address save after ownership transfer = %d %q, want 403", rec.Code, rec.Body.String())
		}
	case <-time.After(time.Second):
		t.Fatal("address request did not finish after the staff lock was released")
	}
	settings, err := f.h.Services.Bitcoin.Get(ctx)
	if err != nil || settings.Address != "" {
		t.Fatalf("settings after refused address save = %+v, %v", settings, err)
	}
	var entries int
	if err := f.pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity_log WHERE action LIKE 'bitcoin.%'`).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if entries != 0 {
		t.Fatalf("bitcoin activity entries = %d, want 0", entries)
	}
}
