package auth

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestCodeGuardWithoutState(t *testing.T) {
	empty := &Auth{}
	now := time.Now()
	if empty.codeLocked(uuid.New(), now) {
		t.Fatal("nil guard reported locked")
	}
	if err := empty.codeFailed(context.Background(), uuid.New(), now); err != ErrInvalidCode {
		t.Fatalf("nil guard codeFailed = %v, want ErrInvalidCode", err)
	}
	empty.codeSucceeded(uuid.New())
}

func TestCodeGuardPrunesAtCap(t *testing.T) {
	now := time.Now()
	fill := func(entry func() *codeLock) *codeGuard {
		guard := newCodeGuard()
		for i := 0; i < codeLockEntries; i++ {
			guard.byUser[uuid.New()] = entry()
		}
		return guard
	}

	// An old unlocked entry is dropped first.
	guard := fill(func() *codeLock { return &codeLock{seen: now} })
	oldID := uuid.New()
	guard.byUser[oldID] = &codeLock{seen: now.Add(-2 * time.Hour)}
	if err := (&Auth{codes: guard}).codeFailed(context.Background(), uuid.New(), now); err != ErrInvalidCode {
		t.Fatalf("codeFailed = %v", err)
	}
	if _, ok := guard.byUser[oldID]; ok {
		t.Fatal("stale entry was not pruned")
	}

	// With no stale entries an unlocked one is evicted.
	guard2 := fill(func() *codeLock { return &codeLock{seen: now} })
	if err := (&Auth{codes: guard2}).codeFailed(context.Background(), uuid.New(), now); err != ErrInvalidCode {
		t.Fatalf("codeFailed = %v", err)
	}
	if len(guard2.byUser) != codeLockEntries+1-1 {
		t.Fatalf("guard size = %d, want %d", len(guard2.byUser), codeLockEntries)
	}

	// When every entry is locked the new one is still tracked.
	guard3 := fill(func() *codeLock { return &codeLock{seen: now, lockedUntil: now.Add(time.Hour)} })
	if err := (&Auth{codes: guard3}).codeFailed(context.Background(), uuid.New(), now); err != ErrInvalidCode {
		t.Fatalf("codeFailed = %v", err)
	}
	if len(guard3.byUser) != codeLockEntries+1 {
		t.Fatalf("guard size = %d, want %d", len(guard3.byUser), codeLockEntries+1)
	}
}

func TestRecordCodeLockDatabaseFailureDoesNotPanic(t *testing.T) {
	a, ctx, userID, _, _ := newAuthWithOwner(t)
	a.pool.Close()
	a.recordCodeLock(ctx, userID, time.Minute)
	if err := a.codeFailed(ctx, userID, time.Now()); err != ErrInvalidCode {
		t.Fatalf("codeFailed on a closed pool = %v, want ErrInvalidCode", err)
	}
}
