package services_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/services"
)

type settingsSnapshot struct {
	address    string
	addressAt  *time.Time
	verified   bool
	enabled    bool
	verifiedAt *time.Time
	changedAt  *time.Time
}

func snapshotSettings(t *testing.T, f *paymentFixture) settingsSnapshot {
	t.Helper()
	s, err := f.svc.Bitcoin.Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return settingsSnapshot{
		address: s.Address, addressAt: s.AddressAt, verified: s.Verified,
		enabled: s.Enabled, verifiedAt: s.VerifiedAt, changedAt: s.ChangedAt,
	}
}

func sameSettings(a, b settingsSnapshot) bool {
	samePtr := func(x, y *time.Time) bool {
		if x == nil || y == nil {
			return x == nil && y == nil
		}
		return x.Equal(*y)
	}
	return a.address == b.address && a.verified == b.verified && a.enabled == b.enabled &&
		samePtr(a.addressAt, b.addressAt) && samePtr(a.verifiedAt, b.verifiedAt) &&
		samePtr(a.changedAt, b.changedAt)
}

func countRows(t *testing.T, pool *pgxpool.Pool, table string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func activityActions(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	var actions string
	if err := pool.QueryRow(context.Background(),
		`SELECT COALESCE(string_agg(action, ',' ORDER BY action), '') FROM activity_log`).Scan(&actions); err != nil {
		t.Fatal(err)
	}
	return actions
}

func createOtherStaff(t *testing.T, f *paymentFixture, ownerID uuid.UUID) uuid.UUID {
	t.Helper()
	u, err := f.svc.Users.CreateStaff(context.Background(), ownerID, services.CreateStaffInput{
		Username: "other", Password: "password123", Name: "Other", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}

// waitForBlockedBy waits until a statement is waiting for holderPID's lock.
func waitForBlockedBy(t *testing.T, pool *pgxpool.Pool, holderPID int, done <-chan error) {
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
			t.Fatalf("waiting for the write to block: %v", err)
		}
		if blocked {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("write finished before waiting for the staff lock: %v", err)
		default:
		}
		time.Sleep(time.Millisecond)
	}
}

// staleOwnerWrite starts write while a transaction holds the staff lock, makes
// oldOwner stop being an allowed actor (newOwner becomes the owner and
// oldRole, when set, replaces the old owner's role), then releases the lock.
func staleOwnerWrite(t *testing.T, f *paymentFixture, oldOwner, newOwner uuid.UUID, oldRole *uuid.UUID, write func() error) error {
	t.Helper()
	ctx := context.Background()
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
	done := make(chan error, 1)
	go func() { done <- write() }()
	waitForBlockedBy(t, f.pool, holderPID, done)
	if _, err := blocker.Exec(ctx, `UPDATE users SET is_owner = FALSE
		, role_id = COALESCE($2, role_id) WHERE id = $1`, oldOwner, oldRole); err != nil {
		t.Fatal(err)
	}
	if _, err := blocker.Exec(ctx, `UPDATE users SET is_owner = TRUE WHERE id = $1`, newOwner); err != nil {
		t.Fatal(err)
	}
	if err := blocker.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		return err
	case <-time.After(time.Second):
		t.Fatal("write did not finish after the staff lock was released")
		return nil
	}
}

func TestOwnerWritesRecheckOwnership(t *testing.T) {
	t.Run("SetAddress", func(t *testing.T) {
		f := newPaymentFixtureBitcoinOff(t)
		ctx := context.Background()
		ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
		targetID := createOtherStaff(t, f, ownerID)
		before := snapshotSettings(t, f)
		paymentsBefore, logBefore := countRows(t, f.pool, "payments"), activityActions(t, f.pool)
		err := staleOwnerWrite(t, f, ownerID, targetID, nil, func() error {
			_, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, f.wallet.Address("shop"))
			return err
		})
		if !errors.Is(err, services.ErrOwnerOnly) {
			t.Fatalf("SetAddress err = %v, want ErrOwnerOnly", err)
		}
		if after := snapshotSettings(t, f); !sameSettings(before, after) {
			t.Fatalf("settings changed: before %+v after %+v", before, after)
		}
		if countRows(t, f.pool, "payments") != paymentsBefore || activityActions(t, f.pool) != logBefore {
			t.Fatal("a refused SetAddress changed payments or the activity log")
		}
	})

	t.Run("ConfirmTest", func(t *testing.T) {
		f := newPaymentFixtureBitcoinOff(t)
		ctx := context.Background()
		ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
		targetID := createOtherStaff(t, f, ownerID)
		address := f.wallet.Address("shop")
		if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err != nil {
			t.Fatal(err)
		}
		test, err := f.pay.CreateTestInvoice(ctx, ownerID)
		if err != nil {
			t.Fatal(err)
		}
		f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
		paid, err := f.pay.CheckPayment(ctx, test.ID)
		if err != nil || paid.Status != services.PaymentPaid {
			t.Fatalf("test payment = %+v, %v", paid, err)
		}
		before := snapshotSettings(t, f)
		paymentsBefore, logBefore := countRows(t, f.pool, "payments"), activityActions(t, f.pool)
		err = staleOwnerWrite(t, f, ownerID, targetID, nil, func() error {
			return f.svc.Bitcoin.ConfirmTest(ctx, ownerID, paid)
		})
		if !errors.Is(err, services.ErrOwnerOnly) {
			t.Fatalf("ConfirmTest err = %v, want ErrOwnerOnly", err)
		}
		if after := snapshotSettings(t, f); !sameSettings(before, after) {
			t.Fatalf("settings changed: before %+v after %+v", before, after)
		}
		if countRows(t, f.pool, "payments") != paymentsBefore || activityActions(t, f.pool) != logBefore {
			t.Fatal("a refused ConfirmTest changed payments or the activity log")
		}
	})

	t.Run("TurnOn", func(t *testing.T) {
		f := newPaymentFixture(t)
		ctx := context.Background()
		ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
		targetID := createOtherStaff(t, f, ownerID)
		if _, err := f.pool.Exec(ctx, `UPDATE app_settings SET value = '0' WHERE key = 'bitcoin_enabled'`); err != nil {
			t.Fatal(err)
		}
		before := snapshotSettings(t, f)
		paymentsBefore, logBefore := countRows(t, f.pool, "payments"), activityActions(t, f.pool)
		err := staleOwnerWrite(t, f, ownerID, targetID, nil, func() error {
			return f.svc.Bitcoin.TurnOn(ctx, ownerID)
		})
		if !errors.Is(err, services.ErrOwnerOnly) {
			t.Fatalf("TurnOn err = %v, want ErrOwnerOnly", err)
		}
		if after := snapshotSettings(t, f); !sameSettings(before, after) || after.enabled {
			t.Fatalf("settings changed: before %+v after %+v", before, after)
		}
		if countRows(t, f.pool, "payments") != paymentsBefore || activityActions(t, f.pool) != logBefore {
			t.Fatal("a refused TurnOn changed payments or the activity log")
		}
	})

	t.Run("EmergencyOff", func(t *testing.T) {
		f := newPaymentFixture(t)
		ctx := context.Background()
		ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
		targetID := createOtherStaff(t, f, ownerID)
		before := snapshotSettings(t, f)
		paymentsBefore, logBefore := countRows(t, f.pool, "payments"), activityActions(t, f.pool)
		// The new owner's former role is Manager, which lacks bitcoin_emergency.
		managerRole := auth.RoleManagerID
		err := staleOwnerWrite(t, f, ownerID, targetID, &managerRole, func() error {
			return f.svc.Bitcoin.EmergencyOff(ctx, ownerID)
		})
		if !errors.Is(err, services.ErrForbidden) {
			t.Fatalf("EmergencyOff err = %v, want ErrForbidden", err)
		}
		if after := snapshotSettings(t, f); !sameSettings(before, after) || !after.enabled {
			t.Fatalf("settings changed: before %+v after %+v", before, after)
		}
		if countRows(t, f.pool, "payments") != paymentsBefore || activityActions(t, f.pool) != logBefore {
			t.Fatal("a refused EmergencyOff changed payments or the activity log")
		}
	})
}

func TestCreateTestInvoiceRechecksOwnership(t *testing.T) {
	f := newPaymentFixtureBitcoinOff(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	targetID := createOtherStaff(t, f, ownerID)
	if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, f.wallet.Address("shop")); err != nil {
		t.Fatal(err)
	}
	before := snapshotSettings(t, f)
	err := staleOwnerWrite(t, f, ownerID, targetID, nil, func() error {
		_, err := f.pay.CreateTestInvoice(ctx, ownerID)
		return err
	})
	if !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("CreateTestInvoice err = %v, want ErrOwnerOnly", err)
	}
	if after := snapshotSettings(t, f); !sameSettings(before, after) {
		t.Fatalf("settings changed: before %+v after %+v", before, after)
	}
	if countRows(t, f.pool, "payments") != 0 {
		t.Fatal("refused test invoice was stored")
	}
	if actions := activityActions(t, f.pool); strings.Contains(actions, services.ActivityBitcoinTest) {
		t.Fatalf("refused test invoice wrote activity %q", actions)
	}
}

func TestSetAddressChecksOwnerBeforeAddressValidation(t *testing.T) {
	f := newPaymentFixtureBitcoinOff(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	staff, err := f.svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "staff1", Password: "password123", Name: "Staff", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotSettings(t, f)
	beforeActions := activityActions(t, f.pool)
	if _, err := f.svc.Bitcoin.SetAddress(ctx, staff.ID, "not an address"); !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("SetAddress by non-owner with bad address err = %v, want ErrOwnerOnly", err)
	}
	if after := snapshotSettings(t, f); !sameSettings(before, after) {
		t.Fatalf("rejected address changed settings: %+v -> %+v", before, after)
	}
	if countRows(t, f.pool, "payments") != 0 {
		t.Fatal("rejected address created a payment")
	}
	if actions := activityActions(t, f.pool); actions != beforeActions {
		t.Fatalf("rejected address changed activity from %q to %q", beforeActions, actions)
	}
}

func TestRequireOwnerChecksCurrentState(t *testing.T) {
	f := newPaymentFixtureBitcoinOff(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	other := createOtherStaff(t, f, ownerID)
	if err := f.svc.Bitcoin.RequireOwner(ctx, ownerID); err != nil {
		t.Fatalf("RequireOwner(current owner) = %v", err)
	}
	if err := f.svc.Bitcoin.RequireOwner(ctx, other); !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("RequireOwner(non-owner) = %v, want ErrOwnerOnly", err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET is_owner = FALSE WHERE id = $1`, ownerID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET is_owner = TRUE WHERE id = $1`, other); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Bitcoin.RequireOwner(ctx, ownerID); !errors.Is(err, services.ErrOwnerOnly) {
		t.Fatalf("RequireOwner(former owner) = %v, want ErrOwnerOnly", err)
	}
	if err := f.svc.Bitcoin.RequireOwner(ctx, other); err != nil {
		t.Fatalf("RequireOwner(new owner) = %v", err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE users SET disabled = TRUE WHERE id = $1`, other); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Bitcoin.RequireOwner(ctx, other); !errors.Is(err, services.ErrForbidden) {
		t.Fatalf("RequireOwner(disabled owner) = %v, want ErrForbidden", err)
	}
	if err := f.svc.Bitcoin.RequireOwner(ctx, uuid.New()); !errors.Is(err, services.ErrForbidden) {
		t.Fatalf("RequireOwner(unknown) = %v, want ErrForbidden", err)
	}
}

func TestEmergencyOffRequiresCurrentPermission(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	admin, err := f.svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "admin1", Password: "password123", Name: "Admin", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE roles SET permissions = ARRAY['orders'] WHERE id = $1`, auth.RoleAdminID); err != nil {
		t.Fatal(err)
	}
	beforeActions := activityActions(t, f.pool)
	if err := f.svc.Bitcoin.EmergencyOff(ctx, admin.ID); !errors.Is(err, services.ErrForbidden) {
		t.Fatalf("EmergencyOff without permission err = %v, want ErrForbidden", err)
	}
	if s := snapshotSettings(t, f); !s.enabled {
		t.Fatal("refused emergency off turned bitcoin off")
	}
	if actions := activityActions(t, f.pool); actions != beforeActions {
		t.Fatalf("refused emergency off changed activity from %q to %q", beforeActions, actions)
	}
}

func TestOwnerWritesAndAuditAreAtomic(t *testing.T) {
	ctx := context.Background()
	const constraint = `ALTER TABLE activity_log ADD CONSTRAINT test_no_bitcoin_audit CHECK (action NOT LIKE 'bitcoin.%') NOT VALID`

	t.Run("SetAddress", func(t *testing.T) {
		f := newPaymentFixtureBitcoinOff(t)
		ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
		address := f.wallet.Address("shop")
		if _, err := f.pool.Exec(ctx, constraint); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err == nil {
			t.Fatal("SetAddress succeeded without its audit entry")
		}
		if s := snapshotSettings(t, f); s.address != "" {
			t.Fatalf("failed SetAddress left settings %+v", s)
		}
		if _, err := f.pool.Exec(ctx, `ALTER TABLE activity_log DROP CONSTRAINT test_no_bitcoin_audit`); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err != nil {
			t.Fatal(err)
		}
		if s := snapshotSettings(t, f); s.address != address {
			t.Fatalf("retried SetAddress settings = %+v", s)
		}
		if actions := activityActions(t, f.pool); actions != services.ActivityBitcoinAddressSet {
			t.Fatalf("activity after retry = %q", actions)
		}
	})

	t.Run("ConfirmTest", func(t *testing.T) {
		f := newPaymentFixtureBitcoinOff(t)
		ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
		address := f.wallet.Address("shop")
		if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err != nil {
			t.Fatal(err)
		}
		test, err := f.pay.CreateTestInvoice(ctx, ownerID)
		if err != nil {
			t.Fatal(err)
		}
		f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
		paid, err := f.pay.CheckPayment(ctx, test.ID)
		if err != nil || paid.Status != services.PaymentPaid {
			t.Fatalf("test payment = %+v, %v", paid, err)
		}
		before := snapshotSettings(t, f)
		beforeActions := activityActions(t, f.pool)
		if _, err := f.pool.Exec(ctx, constraint); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.Bitcoin.ConfirmTest(ctx, ownerID, paid); err == nil {
			t.Fatal("ConfirmTest succeeded without its audit entry")
		}
		if after := snapshotSettings(t, f); !sameSettings(before, after) {
			t.Fatalf("failed ConfirmTest changed settings: %+v -> %+v", before, after)
		}
		if activityActions(t, f.pool) != beforeActions {
			t.Fatal("failed ConfirmTest changed the activity log")
		}
		if _, err := f.pool.Exec(ctx, `ALTER TABLE activity_log DROP CONSTRAINT test_no_bitcoin_audit`); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.Bitcoin.ConfirmTest(ctx, ownerID, paid); err != nil {
			t.Fatal(err)
		}
		if after := snapshotSettings(t, f); !after.verified || !after.enabled {
			t.Fatalf("retried ConfirmTest settings = %+v", after)
		}
		if actions := activityActions(t, f.pool); actions != beforeActions+","+services.ActivityBitcoinTest {
			t.Fatalf("activity after retry = %q", actions)
		}
	})

	t.Run("TurnOn", func(t *testing.T) {
		f := newPaymentFixture(t)
		ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
		if _, err := f.pool.Exec(ctx, `UPDATE app_settings SET value = '0' WHERE key = 'bitcoin_enabled'`); err != nil {
			t.Fatal(err)
		}
		before := snapshotSettings(t, f)
		if _, err := f.pool.Exec(ctx, constraint); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.Bitcoin.TurnOn(ctx, ownerID); err == nil {
			t.Fatal("TurnOn succeeded without its audit entry")
		}
		if after := snapshotSettings(t, f); !sameSettings(before, after) || after.enabled {
			t.Fatalf("failed TurnOn changed settings: %+v -> %+v", before, after)
		}
		if actions := activityActions(t, f.pool); actions != "" {
			t.Fatalf("failed TurnOn wrote activity %q", actions)
		}
		if _, err := f.pool.Exec(ctx, `ALTER TABLE activity_log DROP CONSTRAINT test_no_bitcoin_audit`); err != nil {
			t.Fatal(err)
		}
		if err := f.svc.Bitcoin.TurnOn(ctx, ownerID); err != nil {
			t.Fatal(err)
		}
		if s := snapshotSettings(t, f); !s.enabled {
			t.Fatal("retried TurnOn did not enable bitcoin")
		}
		if actions := activityActions(t, f.pool); actions != services.ActivityBitcoinOn {
			t.Fatalf("activity after retry = %q", actions)
		}
	})
}

func TestEmergencyOffStillTurnsOffWhenAuditFails(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	if _, err := f.pool.Exec(ctx, `ALTER TABLE activity_log ADD CONSTRAINT test_no_bitcoin_audit CHECK (action NOT LIKE 'bitcoin.%') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Bitcoin.EmergencyOff(ctx, ownerID); err != nil {
		t.Fatalf("EmergencyOff with audit unavailable: %v", err)
	}
	if s := snapshotSettings(t, f); s.enabled {
		t.Fatal("emergency off did not turn bitcoin off")
	}
	if actions := activityActions(t, f.pool); actions != "" {
		t.Fatalf("activity with audit unavailable = %q", actions)
	}
	if _, err := f.pool.Exec(ctx, `ALTER TABLE activity_log DROP CONSTRAINT test_no_bitcoin_audit`); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Bitcoin.EmergencyOff(ctx, ownerID); err != nil {
		t.Fatal(err)
	}
	if actions := activityActions(t, f.pool); actions != services.ActivityBitcoinOff {
		t.Fatalf("activity after audit available = %q", actions)
	}
}

func TestConcurrentAddressSavesLogBothInOrder(t *testing.T) {
	f := newPaymentFixtureBitcoinOff(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	first := f.wallet.Address("one")
	second := f.wallet.Address("two")
	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for _, addr := range []string{first, second} {
		wg.Add(1)
		go func(addr string) {
			defer wg.Done()
			<-start
			_, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, addr)
			errs <- err
		}(addr)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	final := snapshotSettings(t, f)
	rows, err := f.pool.Query(ctx, `SELECT action, old_value, new_value FROM activity_log WHERE action LIKE 'bitcoin.%'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type entry struct{ action, old, new string }
	var entries []entry
	for rows.Next() {
		var e entry
		if err := rows.Scan(&e.action, &e.old, &e.new); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, e)
	}
	if len(entries) != 2 {
		t.Fatalf("activity entries = %d, want 2", len(entries))
	}
	var set, changed *entry
	for i := range entries {
		switch entries[i].action {
		case services.ActivityBitcoinAddressSet:
			set = &entries[i]
			if entries[i].old != "" {
				t.Fatalf("set old value = %q, want empty", entries[i].old)
			}
		case services.ActivityBitcoinAddressChanged:
			changed = &entries[i]
		default:
			t.Fatalf("unexpected action %q", entries[i].action)
		}
	}
	if set == nil || changed == nil {
		t.Fatalf("entries = %+v", entries)
	}
	if set.new != changed.old {
		t.Fatalf("second old value %q is not first new value %q", changed.old, set.new)
	}
	if changed.new != final.address || (set.new != first && set.new != second) || set.new == changed.new {
		t.Fatalf("entries %+v do not match final address %q", entries, final.address)
	}
}

func TestSavingSameAddressAgainLogsNothing(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	address := f.wallet.Address("shop")
	if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err != nil {
		t.Fatal(err)
	}
	before := snapshotSettings(t, f)
	if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err != nil {
		t.Fatal(err)
	}
	if after := snapshotSettings(t, f); !sameSettings(before, after) {
		t.Fatalf("re-saving the same address changed settings: %+v -> %+v", before, after)
	}
	if actions := activityActions(t, f.pool); actions != "" {
		t.Fatalf("re-saving the same address wrote activity %q", actions)
	}
}

func verifyAddress(t *testing.T, f *paymentFixture, ownerID uuid.UUID, address string) {
	t.Helper()
	ctx := context.Background()
	if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, address); err != nil {
		t.Fatalf("SetAddress(%q): %v", address, err)
	}
	test, err := f.pay.CreateTestInvoice(ctx, ownerID)
	if err != nil {
		t.Fatalf("CreateTestInvoice(%q): %v", address, err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	paid, err := f.pay.CheckPayment(ctx, test.ID)
	if err != nil || paid.Status != services.PaymentPaid {
		t.Fatalf("test payment for %q = %+v, %v", address, paid, err)
	}
	if err := f.svc.Bitcoin.ConfirmTest(ctx, ownerID, paid); err != nil {
		t.Fatalf("ConfirmTest(%q): %v", address, err)
	}
	f.wallet.Set(func(w *fakes.Wallet) { w.Settled = false })
}

func TestNewAddressDoesNotReuseOldWalletInvoice(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	oldAddress := f.wallet.Address("shop")
	newAddress := f.wallet.Address("other")
	orderID := f.createOrder(t, 10)
	oldInvoice, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	if oldInvoice.Address != oldAddress {
		t.Fatalf("old invoice address = %q, want %q", oldInvoice.Address, oldAddress)
	}
	f.clock.Advance(time.Second)
	verifyAddress(t, f, ownerID, newAddress)
	// Make the settings version old enough that only the wallet address keeps
	// the old invoice from being reused.
	var oldCreated time.Time
	if err := f.pool.QueryRow(ctx, `SELECT created_at FROM payments WHERE id = $1`, oldInvoice.ID).Scan(&oldCreated); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE app_settings SET value = $1 WHERE key = 'bitcoin_address_at'`,
		oldCreated.UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	invoicesBefore := f.wallet.Invoices()
	fresh, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ID == oldInvoice.ID || fresh.Address != newAddress {
		t.Fatalf("new invoice = %+v, old = %+v", fresh, oldInvoice)
	}
	if f.wallet.Invoices() != invoicesBefore+1 {
		t.Fatalf("wallet invoices = %d, want %d", f.wallet.Invoices(), invoicesBefore+1)
	}
}

func TestReAddedAddressDoesNotReuseOldInvoice(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	firstAddress := f.wallet.Address("shop")
	secondAddress := f.wallet.Address("other")
	orderID := f.createOrder(t, 10)
	oldInvoice, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Second)
	verifyAddress(t, f, ownerID, secondAddress)
	f.clock.Advance(time.Second)
	verifyAddress(t, f, ownerID, firstAddress)
	if got := f.clock.Now().Sub(oldInvoice.CreatedAt); got >= services.InvoiceReuseWindow {
		t.Fatalf("test clock moved %v past the reuse window", got)
	}
	invoicesBefore := f.wallet.Invoices()
	fresh, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	if fresh.ID == oldInvoice.ID || fresh.Address != firstAddress {
		t.Fatalf("new invoice after A-B-A = %+v, old = %+v", fresh, oldInvoice)
	}
	if f.wallet.Invoices() != invoicesBefore+1 {
		t.Fatalf("wallet invoices = %d, want %d", f.wallet.Invoices(), invoicesBefore+1)
	}
}

func TestExpiredPendingInvoiceIsNotReused(t *testing.T) {
	f := newPaymentFixture(t)
	ctx := context.Background()
	f.wallet.Set(func(w *fakes.Wallet) { w.Expiry = 30 * time.Second })
	orderID := f.createOrder(t, 10)
	p, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	again, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != p.ID {
		t.Fatalf("valid pending invoice was not reused: %+v, %+v", again, p)
	}
	f.clock.Advance(time.Minute)
	next, err := f.pay.CreateInvoice(ctx, orderID)
	if err != nil {
		t.Fatal(err)
	}
	if next.ID == p.ID {
		t.Fatalf("expired pending invoice was reused: %+v", next)
	}
	if next.Address != p.Address {
		t.Fatalf("replacement address = %q, want %q", next.Address, p.Address)
	}
	if f.wallet.Invoices() != 2 {
		t.Fatalf("wallet invoices = %d, want 2", f.wallet.Invoices())
	}
}

type onInvoiceCase struct {
	name   string
	change func(t *testing.T, f *paymentFixture, ownerID uuid.UUID)
}

func runOnInvoiceCases(t *testing.T, cases []onInvoiceCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPaymentFixture(t)
			ctx := context.Background()
			ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
			orderID := f.createOrder(t, 10)
			f.wallet.Set(func(w *fakes.Wallet) {
				w.OnInvoice = func() { tc.change(t, f, ownerID) }
			})
			payment, err := f.pay.CreateInvoice(ctx, orderID)
			if err == nil {
				t.Fatalf("invoice returned despite settings change: %+v", payment)
			}
			if !errors.Is(err, services.ErrBitcoinNotReady) {
				t.Fatalf("err = %v, want ErrBitcoinNotReady", err)
			}
			if f.wallet.Invoices() != 1 {
				t.Fatalf("wallet invoices = %d, want 1", f.wallet.Invoices())
			}
			payments, err := f.pay.PaymentsForOrder(ctx, orderID)
			if err != nil || len(payments) != 0 {
				t.Fatalf("stored payments = %d, %v", len(payments), err)
			}
		})
	}
}

func TestOnInvoiceSettingsChangesRejectShopperInvoice(t *testing.T) {
	runOnInvoiceCases(t, []onInvoiceCase{
		{
			name: "address changed",
			change: func(t *testing.T, f *paymentFixture, ownerID uuid.UUID) {
				if _, err := f.svc.Bitcoin.SetAddress(context.Background(), ownerID, f.wallet.Address("other")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "turned off",
			change: func(t *testing.T, f *paymentFixture, ownerID uuid.UUID) {
				if err := f.svc.Bitcoin.EmergencyOff(context.Background(), ownerID); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "address changed away and back",
			change: func(t *testing.T, f *paymentFixture, ownerID uuid.UUID) {
				ctx := context.Background()
				saved := snapshotSettings(t, f)
				f.clock.Advance(time.Second)
				if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, f.wallet.Address("other")); err != nil {
					t.Fatal(err)
				}
				f.clock.Advance(time.Second)
				if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, saved.address); err != nil {
					t.Fatal(err)
				}
			},
		},
	})
}

func TestOnInvoiceVerifiedSettingsVersionRejectShopperInvoice(t *testing.T) {
	runOnInvoiceCases(t, []onInvoiceCase{
		{
			name: "new verified address",
			change: func(t *testing.T, f *paymentFixture, ownerID uuid.UUID) {
				ctx := context.Background()
				at := f.clock.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
				if _, err := f.pool.Exec(ctx, `
					UPDATE app_settings SET value = $1 WHERE key = 'bitcoin_address';`, f.wallet.Address("other")); err != nil {
					t.Fatal(err)
				}
				if _, err := f.pool.Exec(ctx, `UPDATE app_settings SET value = $1 WHERE key = 'bitcoin_address_at'`,
					at.Format(time.RFC3339Nano)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "new verified address with same address",
			change: func(t *testing.T, f *paymentFixture, ownerID uuid.UUID) {
				ctx := context.Background()
				saved := snapshotSettings(t, f)
				at := f.clock.Now().UTC().Add(time.Second).Truncate(time.Microsecond)
				if _, err := f.pool.Exec(ctx, `UPDATE app_settings SET value = $1 WHERE key = 'bitcoin_address_at'`,
					at.Format(time.RFC3339Nano)); err != nil {
					t.Fatal(err)
				}
				if saved.address == "" {
					t.Fatal("fixture has no address")
				}
			},
		},
	})
}

func TestCreateTestInvoiceRejectsChangedSettings(t *testing.T) {
	f := newPaymentFixtureBitcoinOff(t)
	ctx := context.Background()
	ownerID := newOwner(t, f.svc, auth.New(f.pool, time.Hour))
	first := f.wallet.Address("shop")
	if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, first); err != nil {
		t.Fatal(err)
	}
	f.clock.Advance(time.Second)
	f.wallet.Set(func(w *fakes.Wallet) {
		w.OnInvoice = func() {
			ctx := context.Background()
			if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, f.wallet.Address("other")); err != nil {
				t.Error(err)
			}
			f.clock.Advance(time.Second)
			if _, err := f.svc.Bitcoin.SetAddress(ctx, ownerID, first); err != nil {
				t.Error(err)
			}
		}
	})
	if p, err := f.pay.CreateTestInvoice(ctx, ownerID); !errors.Is(err, services.ErrBitcoinAddress) {
		t.Fatalf("CreateTestInvoice = %+v, %v, want ErrBitcoinAddress", p, err)
	}
	if countRows(t, f.pool, "payments") != 0 {
		t.Fatal("stale test invoice was stored")
	}
	if actions := activityActions(t, f.pool); strings.Contains(actions, services.ActivityBitcoinTest) {
		t.Fatalf("stale test invoice logged %q", actions)
	}
}
