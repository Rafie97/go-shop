package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/fakes"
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

func seedBitcoinReady(t *testing.T, f *bitcoinFixture, address string) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	if _, err := f.pool.Exec(context.Background(), `
		INSERT INTO app_settings (key, value, updated_at) VALUES
			('bitcoin_address', $1, NOW()),
			('bitcoin_address_at', $2, NOW()),
			('bitcoin_verified', '1', NOW()),
			('bitcoin_enabled', '1', NOW()),
			('bitcoin_verified_at', $3, NOW())`,
		address, at.Format(time.RFC3339Nano), at.UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

func TestBitcoinTestPaidRejectsOrderPaymentWithoutWalletCheck(t *testing.T) {
	f := newBitcoinFixture(t)
	ctx := context.Background()
	ownerID := seedOwner(t, f.h)
	ownerToken := mustSession(t, f.h, ownerID)
	_, recovery := linkViaHTTP(t, f.r, ownerToken)
	seedBitcoinReady(t, f, f.wallet.Address("shop"))
	orderID := placeOrder(t, f.h, 10)
	orderPayment, err := f.h.Services.Payments.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	calls := f.wallet.Calls()
	rec := postValues(f.r, "/admin/bitcoin/test-paid",
		confirmed(map[string]string{"payment_id": orderPayment.ID.String()}, "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Choose the test invoice first.") {
		t.Fatalf("order payment on test-paid = %d %q", rec.Code, rec.Body.String())
	}
	if f.wallet.Calls() != calls {
		t.Fatalf("test-paid checked an order payment with the wallet (%d -> %d)", calls, f.wallet.Calls())
	}
	got, err := f.h.Services.Payments.GetPayment(ctx, orderPayment.ID)
	if err != nil || got.Status != services.PaymentPending || got.PaidAt != nil {
		t.Fatalf("order payment after refusal = %+v, %v", got, err)
	}
	order, err := f.h.Services.Orders.Get(ctx, orderID)
	if err != nil || order.PaidAt != nil || order.PaidSat != 0 {
		t.Fatalf("order after refusal = %+v, %v", order, err)
	}
	var testLogs int
	if err := f.pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity_log WHERE action = $1`, services.ActivityBitcoinTest).Scan(&testLogs); err != nil {
		t.Fatal(err)
	}
	if testLogs != 0 {
		t.Fatalf("refused test confirmation logged %d entries", testLogs)
	}
}

func TestBitcoinTestPaidRefusesFormerOwnerBeforePaymentAccess(t *testing.T) {
	f := newBitcoinFixture(t)
	ctx := context.Background()
	ownerID := seedOwner(t, f.h)
	target, err := f.h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "other", Password: "password123", Name: "Other", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET is_owner = FALSE WHERE id = $1`, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET is_owner = TRUE WHERE id = $1`, target.ID); err != nil {
		t.Fatal(err)
	}
	body := "payment_id=not-a-uuid&reauth=yes&confirm_password=password123"
	req := httptest.NewRequest(http.MethodPost, "/admin/bitcoin/test-paid", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = req.WithContext(context.WithValue(req.Context(), auth.SessionContextKey,
		&auth.SessionData{UserID: ownerID, Username: "owner", IsOwner: true}))
	rec := httptest.NewRecorder()
	f.h.Admin.BitcoinTestPaid(rec, req)
	if rec.Code != http.StatusForbidden || rec.Body.String() != "Forbidden\n" {
		t.Fatalf("former owner test-paid = %d %q, want 403 Forbidden", rec.Code, rec.Body.String())
	}
}
