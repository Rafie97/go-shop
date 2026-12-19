package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
)

// ErrLoginBusy is returned when a username's queue or a client IP's queue is
// full. It is a concurrency cap, not a failure-based lockout.
var ErrLoginBusy = errors.New("too many login attempts at once")

// LoginGuard serialises login attempts per username so parallel requests
// cannot skip the failure delay, caps how many password checks run at once
// (bcrypt is expensive), and caps the waiting queue per username and per IP.
// Failure delays are counted per account and reset on success; entries expire
// after a quiet period, so there is no permanent lockout.
type LoginGuard struct {
	mu          sync.Mutex
	accounts    map[string]*guardAccount
	ips         map[string]int
	checks      chan struct{}
	baseDelay   time.Duration
	maxDelay    time.Duration
	entryTTL    time.Duration
	maxAccountQ int
	maxIPQueue  int
	maxAccounts int
	now         func() time.Time
}

type guardAccount struct {
	failures int
	seen     time.Time
	busy     bool
	waiters  []chan struct{}
}

// LoginAttempt holds the account slot, IP slot and password-check slot for
// one login. Call Release exactly once when finished.
type LoginAttempt struct {
	guard      *LoginGuard
	accountKey string
	ipKey      string
	account    *guardAccount
}

func NewLoginGuard(maxChecks, maxAccountQueue, maxIPQueue int, baseDelay, maxDelay time.Duration) *LoginGuard {
	return &LoginGuard{
		accounts:    make(map[string]*guardAccount),
		ips:         make(map[string]int),
		checks:      make(chan struct{}, maxChecks),
		baseDelay:   baseDelay,
		maxDelay:    maxDelay,
		entryTTL:    15 * time.Minute,
		maxAccountQ: maxAccountQueue,
		maxIPQueue:  maxIPQueue,
		maxAccounts: 5000,
		now:         time.Now,
	}
}

// Acquire waits for this username's turn, applies the failure delay, and
// takes a password-check slot. It returns ErrLoginBusy immediately when the
// per-username or per-IP queue is full.
func (g *LoginGuard) Acquire(ctx context.Context, username, ipKey string) (*LoginAttempt, error) {
	accountKey := strings.ToLower(strings.TrimSpace(username))
	if ipKey == "" {
		ipKey = "unknown"
	}

	g.mu.Lock()
	now := g.now()
	g.pruneExpiredLocked(now)

	if g.ips[ipKey] >= g.maxIPQueue {
		g.mu.Unlock()
		return nil, ErrLoginBusy
	}

	acct, ok := g.accounts[accountKey]
	if !ok {
		if len(g.accounts) >= g.maxAccounts && !g.evictOldestLocked(accountKey) {
			g.mu.Unlock()
			return nil, ErrLoginBusy
		}
		acct = &guardAccount{}
		g.accounts[accountKey] = acct
	}
	acct.seen = now
	g.ips[ipKey]++

	if acct.busy {
		if len(acct.waiters) >= g.maxAccountQ {
			g.releaseIPLocked(ipKey)
			g.mu.Unlock()
			return nil, ErrLoginBusy
		}
		ch := make(chan struct{})
		acct.waiters = append(acct.waiters, ch)
		g.mu.Unlock()

		select {
		case <-ch:
			// Ownership was handed to us; acct.busy is still true.
		case <-ctx.Done():
			g.mu.Lock()
			if !removeWaiter(acct, ch) {
				// The handoff raced with cancellation: pass ownership on.
				g.handoffLocked(acct)
			}
			g.releaseIPLocked(ipKey)
			g.mu.Unlock()
			return nil, ctx.Err()
		}
	} else {
		acct.busy = true
		g.mu.Unlock()
	}

	g.mu.Lock()
	delay := g.delayFor(acct.failures)
	g.mu.Unlock()
	if err := g.wait(ctx, delay, acct, ipKey); err != nil {
		return nil, err
	}

	// Bound simultaneous bcrypt comparisons.
	select {
	case g.checks <- struct{}{}:
	case <-ctx.Done():
		g.mu.Lock()
		g.handoffLocked(acct)
		g.releaseIPLocked(ipKey)
		g.mu.Unlock()
		return nil, ctx.Err()
	}

	return &LoginAttempt{guard: g, accountKey: accountKey, ipKey: ipKey, account: acct}, nil
}

func (g *LoginGuard) wait(ctx context.Context, delay time.Duration, acct *guardAccount, ipKey string) error {
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		g.mu.Lock()
		g.handoffLocked(acct)
		g.releaseIPLocked(ipKey)
		g.mu.Unlock()
		return ctx.Err()
	}
}

// Release finishes the attempt: frees the password-check, account and IP
// slots, and records success (clearing failures) or failure (growing delay).
func (a *LoginAttempt) Release(success bool) {
	g := a.guard
	<-g.checks

	g.mu.Lock()
	if success {
		a.account.failures = 0
	} else {
		a.account.failures++
	}
	a.account.seen = g.now()
	g.handoffLocked(a.account)
	g.releaseIPLocked(a.ipKey)
	g.mu.Unlock()
}

func (g *LoginGuard) handoffLocked(acct *guardAccount) {
	if len(acct.waiters) > 0 {
		next := acct.waiters[0]
		acct.waiters = acct.waiters[1:]
		close(next)
		return
	}
	acct.busy = false
}

func (g *LoginGuard) releaseIPLocked(ipKey string) {
	g.ips[ipKey]--
	if g.ips[ipKey] <= 0 {
		delete(g.ips, ipKey)
	}
}

func removeWaiter(acct *guardAccount, ch chan struct{}) bool {
	for i, waiter := range acct.waiters {
		if waiter == ch {
			acct.waiters = append(acct.waiters[:i], acct.waiters[i+1:]...)
			return true
		}
	}
	return false
}

func (g *LoginGuard) delayFor(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	d := g.baseDelay
	for i := 1; i < failures && d < g.maxDelay; i++ {
		d *= 2
	}
	if d > g.maxDelay {
		d = g.maxDelay
	}
	return d
}

func (g *LoginGuard) pruneExpiredLocked(now time.Time) {
	for key, acct := range g.accounts {
		if acct.busy || len(acct.waiters) > 0 {
			continue
		}
		if now.Sub(acct.seen) > g.entryTTL {
			delete(g.accounts, key)
		}
	}
}

// evictOldestLocked removes the least recently seen idle account when the
// map is at its hard cap. It reports whether anything was evicted.
func (g *LoginGuard) evictOldestLocked(skipKey string) bool {
	var oldestKey string
	var oldest time.Time
	for key, acct := range g.accounts {
		if key == skipKey || acct.busy || len(acct.waiters) > 0 {
			continue
		}
		if oldestKey == "" || acct.seen.Before(oldest) {
			oldestKey = key
			oldest = acct.seen
		}
	}
	if oldestKey == "" {
		return false
	}
	delete(g.accounts, oldestKey)
	return true
}

// StartJanitor removes expired account entries on a timer until ctx is done.
func (g *LoginGuard) StartJanitor(ctx context.Context, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				g.mu.Lock()
				g.pruneExpiredLocked(g.now())
				g.mu.Unlock()
			}
		}
	}()
}
