package auth

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/google/uuid"
)

// ErrCodeLocked is returned when an account entered too many wrong
// authenticator or recovery codes and code entry is locked for a while.
var ErrCodeLocked = errors.New("too many wrong codes; code entry is locked for a while")

const (
	codeMaxFailures = 5
	codeLockBase    = 15 * time.Minute
	codeLockMax     = 24 * time.Hour
	codeLockEntries = 5000
)

type codeLock struct {
	failures    int
	lockouts    int
	lockedUntil time.Time
	seen        time.Time
}

// codeGuard limits code guessing per account: after 5 wrong codes in a row
// code entry is locked for 15 minutes; each further lockout doubles, up to 24
// hours. A correct code clears the count. Each lock is written to the activity
// log so staff can see someone was guessing.
type codeGuard struct {
	mu     sync.Mutex
	byUser map[uuid.UUID]*codeLock
}

func newCodeGuard() *codeGuard { return &codeGuard{byUser: map[uuid.UUID]*codeLock{}} }

// codeLocked reports whether code entry is refused for userID at now.
func (a *Auth) codeLocked(userID uuid.UUID, now time.Time) bool {
	if a.codes == nil {
		return false
	}
	a.codes.mu.Lock()
	defer a.codes.mu.Unlock()
	entry := a.codes.byUser[userID]
	return entry != nil && now.Before(entry.lockedUntil)
}

// codeFailed records a wrong code and returns ErrInvalidCode, locking the
// account when five codes in a row were wrong.
func (a *Auth) codeFailed(ctx context.Context, userID uuid.UUID, now time.Time) error {
	if a.codes == nil {
		return ErrInvalidCode
	}
	a.codes.mu.Lock()
	entry := a.codes.byUser[userID]
	if entry == nil {
		if len(a.codes.byUser) >= codeLockEntries {
			a.pruneCodesLocked(now)
		}
		entry = &codeLock{}
		a.codes.byUser[userID] = entry
	}
	entry.seen = now
	entry.failures++
	var lockFor time.Duration
	if entry.failures >= codeMaxFailures {
		entry.failures = 0
		entry.lockouts++
		lockFor = codeLockBase
		for i := 1; i < entry.lockouts && lockFor < codeLockMax; i++ {
			lockFor *= 2
		}
		if lockFor > codeLockMax {
			lockFor = codeLockMax
		}
		entry.lockedUntil = now.Add(lockFor)
	}
	a.codes.mu.Unlock()
	if lockFor > 0 {
		a.recordCodeLock(ctx, userID, lockFor)
	}
	return ErrInvalidCode
}

// codeSucceeded clears an account's failure count and lockout history.
func (a *Auth) codeSucceeded(userID uuid.UUID) {
	if a.codes == nil {
		return
	}
	a.codes.mu.Lock()
	defer a.codes.mu.Unlock()
	delete(a.codes.byUser, userID)
}

// pruneCodesLocked drops idle, unlocked entries when the guard is full.
func (a *Auth) pruneCodesLocked(now time.Time) {
	for id, entry := range a.codes.byUser {
		if !now.Before(entry.lockedUntil) && now.Sub(entry.seen) > time.Hour {
			delete(a.codes.byUser, id)
		}
	}
	if len(a.codes.byUser) < codeLockEntries {
		return
	}
	for id, entry := range a.codes.byUser {
		if !now.Before(entry.lockedUntil) {
			delete(a.codes.byUser, id)
			return
		}
	}
}

// recordCodeLock appends the lockout to the activity log. The actor is the
// account that was guessed at; no code or secret is stored.
func (a *Auth) recordCodeLock(ctx context.Context, userID uuid.UUID, lockFor time.Duration) {
	var username string
	if err := a.pool.QueryRow(ctx, `SELECT username FROM users WHERE id = $1`, userID).Scan(&username); err != nil {
		log.Printf("auth: recording code lock: %v", err)
		return
	}
	if _, err := a.pool.Exec(ctx, `
		INSERT INTO activity_log (actor_id, actor_username, action, target, old_value, new_value)
		VALUES ($1, $2, 'auth.code_lock', $3, '', $4)`,
		userID, username, userID.String(), lockFor.String()); err != nil {
		log.Printf("auth: recording code lock: %v", err)
	}
}
