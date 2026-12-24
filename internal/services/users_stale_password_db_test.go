package services

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/testdb"
)

func stallPasswordHash(t *testing.T) (started <-chan struct{}, release func()) {
	t.Helper()
	orig := hashPassword
	startedCh := make(chan struct{})
	releaseCh := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	hashPassword = func(password string) (string, error) {
		startOnce.Do(func() { close(startedCh) })
		<-releaseCh
		return orig(password)
	}
	release = func() {
		releaseOnce.Do(func() { close(releaseCh) })
	}
	t.Cleanup(func() {
		release()
		hashPassword = orig
	})
	return startedCh, release
}

func beginStalePasswordChange(t *testing.T, svc *Services, userID uuid.UUID, current, stale string) (release func(), done <-chan error) {
	t.Helper()
	started, release := stallPasswordHash(t)
	doneCh := make(chan error, 1)
	go func() {
		doneCh <- svc.Users.ChangeOwnPassword(context.Background(), userID, current, stale)
	}()
	select {
	case <-started:
		return release, doneCh
	case <-time.After(time.Second):
		release()
		t.Fatal("password change did not reach the hash step")
		return nil, nil
	}
}

func requireStaleChangeRejected(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if !errors.Is(err, ErrInvalidPassword) {
			t.Fatalf("stale password change err = %v, want ErrInvalidPassword", err)
		}
	case <-time.After(time.Second):
		t.Fatal("stale password change did not finish")
	}
}

func requireLoginFails(t *testing.T, a *auth.Auth, username, password string) {
	t.Helper()
	if _, err := a.Login(context.Background(), auth.LoginInput{Username: username, Password: password}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("login %q err = %v, want ErrInvalidCredentials", password, err)
	}
}

func TestChangeOwnPasswordRejectsStaleCredentialState(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	a.SetAppKey([]byte("0123456789abcdef0123456789abcdef"))
	svc := New(pool)
	if err := a.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatalf("creating first owner: %v", err)
	}
	users, err := svc.Users.GetAll(ctx)
	if err != nil || len(users) != 1 {
		t.Fatalf("users = %v, err = %v", users, err)
	}
	ownerID := users[0].ID
	newStaff := func(t *testing.T, username string) uuid.UUID {
		t.Helper()
		staff, err := svc.Users.CreateStaff(ctx, ownerID, CreateStaffInput{
			Username: username, Password: "initialpass1", Name: "Staff", RoleID: auth.RoleManagerID,
		})
		if err != nil {
			t.Fatalf("creating %s: %v", username, err)
		}
		return staff.ID
	}
	passwordHash := func(t *testing.T, userID uuid.UUID) string {
		t.Helper()
		var hash string
		if err := pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&hash); err != nil {
			t.Fatal(err)
		}
		return hash
	}

	t.Run("staff reset wins", func(t *testing.T) {
		staffID := newStaff(t, "staffreset")
		release, done := beginStalePasswordChange(t, svc, staffID, "initialpass1", "stalepass1")

		if err := svc.Users.ResetPassword(ctx, ownerID, staffID, "resetpass1"); err != nil {
			t.Fatalf("ResetPassword: %v", err)
		}
		resetSession, err := a.Login(ctx, auth.LoginInput{Username: "staffreset", Password: "resetpass1"})
		if err != nil {
			t.Fatalf("login with reset password: %v", err)
		}

		release()
		requireStaleChangeRejected(t, done)

		if _, err := a.Sessions.Validate(ctx, resetSession.Token); err != nil {
			t.Fatalf("reset session was ended by the stale change: %v", err)
		}
		requireLoginFails(t, a, "staffreset", "initialpass1")
		requireLoginFails(t, a, "staffreset", "stalepass1")
		if _, err := a.Login(ctx, auth.LoginInput{Username: "staffreset", Password: "resetpass1"}); err != nil {
			t.Fatalf("login with reset password after stale change: %v", err)
		}
	})

	t.Run("owner recovery wins", func(t *testing.T) {
		release, done := beginStalePasswordChange(t, svc, ownerID, "password123", "stalepass1")

		now := time.Now()
		token, _, _, err := a.CreateOwnerReset(ctx, now)
		if err != nil {
			t.Fatalf("CreateOwnerReset: %v", err)
		}
		resetSession, err := a.ResetOwner(ctx, token, "resetpass1", now)
		if err != nil {
			t.Fatalf("ResetOwner: %v", err)
		}

		release()
		requireStaleChangeRejected(t, done)

		if _, err := a.Sessions.Validate(ctx, resetSession.Token); err != nil {
			t.Fatalf("recovery session was ended by the stale change: %v", err)
		}
		requireLoginFails(t, a, "boss", "password123")
		requireLoginFails(t, a, "boss", "stalepass1")
		if _, err := a.Login(ctx, auth.LoginInput{Username: "boss", Password: "resetpass1"}); err != nil {
			t.Fatalf("login with recovery password after stale change: %v", err)
		}
	})

	t.Run("disabled account", func(t *testing.T) {
		staffID := newStaff(t, "staffdisabled")
		before := passwordHash(t, staffID)
		release, done := beginStalePasswordChange(t, svc, staffID, "initialpass1", "stalepass1")

		if _, err := pool.Exec(ctx, `UPDATE users SET disabled = TRUE WHERE id = $1`, staffID); err != nil {
			t.Fatal(err)
		}
		release()
		requireStaleChangeRejected(t, done)

		if after := passwordHash(t, staffID); after != before {
			t.Fatal("disabled account password changed by the stale request")
		}
	})

	t.Run("device epoch changed", func(t *testing.T) {
		staffID := newStaff(t, "staffepoch")
		before := passwordHash(t, staffID)
		release, done := beginStalePasswordChange(t, svc, staffID, "initialpass1", "stalepass1")

		if _, err := pool.Exec(ctx, `UPDATE users SET device_epoch = device_epoch + 1 WHERE id = $1`, staffID); err != nil {
			t.Fatal(err)
		}
		release()
		requireStaleChangeRejected(t, done)

		if after := passwordHash(t, staffID); after != before {
			t.Fatal("password changed after the device epoch moved")
		}
	})

	t.Run("password hash changed", func(t *testing.T) {
		staffID := newStaff(t, "staffhash")
		replacement, err := auth.HashPassword("replacement1")
		if err != nil {
			t.Fatal(err)
		}
		release, done := beginStalePasswordChange(t, svc, staffID, "initialpass1", "stalepass1")

		if _, err := pool.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, staffID, replacement); err != nil {
			t.Fatal(err)
		}
		release()
		requireStaleChangeRejected(t, done)

		requireLoginFails(t, a, "staffhash", "initialpass1")
		requireLoginFails(t, a, "staffhash", "stalepass1")
		if _, err := a.Login(ctx, auth.LoginInput{Username: "staffhash", Password: "replacement1"}); err != nil {
			t.Fatalf("login with replacement password: %v", err)
		}
	})
}
