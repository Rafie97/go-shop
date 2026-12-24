package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

type loginAttempt struct {
	session *auth.SessionData
	err     error
}

func waitForBlockedSessionInsert(t *testing.T, pool *pgxpool.Pool, loginDone <-chan loginAttempt) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for {
		var pid int
		err := pool.QueryRow(ctx, `
			SELECT l.pid FROM pg_locks l
			WHERE l.relation = 'sessions'::regclass AND NOT l.granted
			LIMIT 1`,
		).Scan(&pid)
		if err == nil {
			return pid
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("waiting for blocked session insert: %v", err)
		}
		select {
		case res := <-loginDone:
			t.Fatalf("login finished before its session insert blocked: %v", res.err)
		default:
		}
	}
}

func waitForMutationBlockedBy(t *testing.T, pool *pgxpool.Pool, loginPID, sessionLockPID int, mutationDone <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for {
		var blocked, reachedDelete bool
		err := pool.QueryRow(ctx, `
			SELECT
				EXISTS (
					SELECT 1 FROM pg_stat_activity a
					WHERE a.pid <> pg_backend_pid()
					  AND a.pid <> $1
					  AND a.pid <> $2
					  AND a.wait_event_type = 'Lock'
					  AND $1 = ANY(pg_blocking_pids(a.pid))
				),
				EXISTS (
					SELECT 1 FROM pg_stat_activity a
					WHERE a.pid <> pg_backend_pid()
					  AND a.pid <> $1
					  AND a.pid <> $2
					  AND a.wait_event_type = 'Lock'
					  AND $2 = ANY(pg_blocking_pids(a.pid))
					  AND a.query ILIKE '%DELETE FROM sessions%'
				)`, loginPID, sessionLockPID).Scan(&blocked, &reachedDelete)
		if err != nil {
			t.Fatalf("waiting for blocked credential mutation: %v", err)
		}
		if blocked {
			return
		}
		if reachedDelete {
			t.Fatal("ResetPassword reached DELETE FROM sessions without waiting for the session issue user-row lock")
		}
		select {
		case err := <-mutationDone:
			t.Fatalf("ResetPassword finished while the session issue transaction was open: %v", err)
		default:
		}
	}
}

// Hold the sessions table so a real login stops after locking the user row and
// before inserting its session. A real UsersService.ResetPassword must wait
// for that user-row lock, then delete the session the login inserts. Without
// the FOR UPDATE lock, the reset would finish first and the late session would
// survive.
func TestResetPasswordWaitsForSessionIssueUserLock(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	a := auth.New(pool, time.Hour)
	svc := services.New(pool)
	ownerID := newOwner(t, svc, a)
	staff, err := svc.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "staff", Password: "initialpass1", Name: "Staff", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}

	blocker, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Rollback(ctx)
	if _, err := blocker.Exec(ctx, `LOCK TABLE sessions IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	var sessionLockPID int
	if err := blocker.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&sessionLockPID); err != nil {
		t.Fatal(err)
	}

	loginDone := make(chan loginAttempt, 1)
	go func() {
		session, err := a.Login(ctx, auth.LoginInput{Username: "staff", Password: "initialpass1"})
		loginDone <- loginAttempt{session: session, err: err}
	}()
	loginPID := waitForBlockedSessionInsert(t, pool, loginDone)

	mutationDone := make(chan error, 1)
	go func() {
		mutationDone <- svc.Users.ResetPassword(ctx, ownerID, staff.ID, "newpassword1")
	}()
	waitForMutationBlockedBy(t, pool, loginPID, sessionLockPID, mutationDone)

	if err := blocker.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	res := <-loginDone
	if res.err != nil {
		t.Fatalf("login: %v", res.err)
	}
	if res.session == nil {
		t.Fatal("login returned no session")
	}
	if err := <-mutationDone; err != nil {
		t.Fatalf("ResetPassword: %v", err)
	}

	var sessions int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM sessions WHERE user_id = $1`, staff.ID).Scan(&sessions); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 {
		t.Fatalf("ResetPassword left %d sessions after the blocked login, want 0", sessions)
	}
	if _, err := a.Sessions.Validate(ctx, res.session.Token); err == nil {
		t.Fatal("session issued before the waiting password reset is still valid")
	}
}
