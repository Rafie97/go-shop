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

// ErrLoginTimeout is returned when an attempt would have to wait longer than
// the guard's total waiting budget (queue time plus failure delay).
var ErrLoginTimeout = errors.New("login attempt waited too long")

// LoginGuard serialises login attempts per username so parallel requests
// cannot skip the failure delay, caps how many password checks run at once
// (bcrypt is expensive), and caps the waiting queue per username and per IP.
// Failure delays are counted per account and reset on success; entries expire
// after a quiet period, so there is no permanent lockout.
//
// Browsers that carry a valid staff device cookie use a separate lane, keyed
// by device instead of username: its own queue, its own failure count and
// reserved password-check slots, with no per-IP accounting. Attempts without
// a device cookie can never delay or block that lane, so a stranger flooding
// an account with guesses cannot lock its staff member out.
type LoginGuard struct {
	mu           sync.Mutex
	accounts     map[string]*guardAccount
	devices      map[string]*guardAccount
	ips          map[string]int
	checks       chan struct{}
	deviceChecks chan struct{}
	baseDelay    time.Duration
	maxDelay     time.Duration
	maxWait      time.Duration
	entryTTL     time.Duration
	maxAccountQ  int
	maxIPQueue   int
	maxAccounts  int
	now          func() time.Time
}

type guardAccount struct {
	failures int
	seen     time.Time
	busy     bool
	waiters  []chan struct{}
}

// LoginAttempt holds the queue slot, IP slot and password-check slot for one
// login. Call Release exactly once when finished.
type LoginAttempt struct {
	guard   *LoginGuard
	ipKey   string // empty for the device lane
	checks  chan struct{}
	account *guardAccount
	// accountKey is set for device-lane attempts: a wrong password from a
	// known device also counts against the account lane (slowing guessers
	// without a device cookie), never against the device's own queue.
	accountKey string
}

// DefaultMaxLoginWait keeps queue time plus failure delay well under the
// server's 15s WriteTimeout and under the 10s the login page promises.
const DefaultMaxLoginWait = 9 * time.Second

// NewLoginGuard builds a guard. maxChecks is the total number of password
// checks that may run at once; a quarter of them (at least one) is reserved
// for the known-device lane and the rest serve everyone else.
func NewLoginGuard(maxChecks, maxAccountQueue, maxIPQueue int, baseDelay, maxDelay time.Duration) *LoginGuard {
	deviceSlots := maxChecks / 4
	if deviceSlots < 1 {
		deviceSlots = 1
	}
	shared := maxChecks - deviceSlots
	if shared < 1 {
		shared = 1
	}
	return &LoginGuard{
		accounts:     make(map[string]*guardAccount),
		devices:      make(map[string]*guardAccount),
		ips:          make(map[string]int),
		checks:       make(chan struct{}, shared),
		deviceChecks: make(chan struct{}, deviceSlots),
		baseDelay:    baseDelay,
		maxDelay:     maxDelay,
		maxWait:      DefaultMaxLoginWait,
		entryTTL:     15 * time.Minute,
		maxAccountQ:  maxAccountQueue,
		maxIPQueue:   maxIPQueue,
		maxAccounts:  5000,
		now:          time.Now,
	}
}

// SetMaxWait changes the total waiting budget (tests use a short one).
func (g *LoginGuard) SetMaxWait(d time.Duration) { g.maxWait = d }

// Acquire waits for this username's turn, applies the failure delay, and
// takes a password-check slot. It returns ErrLoginBusy immediately when the
// per-username or per-IP queue is full, and ErrLoginTimeout when the wait
// would exceed the guard's budget.
func (g *LoginGuard) Acquire(ctx context.Context, username, ipKey string) (*LoginAttempt, error) {
	if ipKey == "" {
		ipKey = "unknown"
	}
	return g.acquire(ctx, g.accounts, strings.ToLower(strings.TrimSpace(username)), ipKey, g.checks)
}

// AcquireDevice is Acquire for a browser with a verified staff device
// cookie. It is keyed by device ID, ignores IP queues and uses the reserved
// password-check slots. username is only used to record a failure against
// the account lane as well.
func (g *LoginGuard) AcquireDevice(ctx context.Context, deviceID, username string) (*LoginAttempt, error) {
	a, err := g.acquire(ctx, g.devices, deviceID, "", g.deviceChecks)
	if a != nil {
		a.accountKey = strings.ToLower(strings.TrimSpace(username))
	}
	return a, err
}

// PasswordCheck holds one shared password-check slot for work outside login,
// such as resetting the owner login. Call Release exactly once when finished.
type PasswordCheck struct {
	checks chan struct{}
}

// AcquirePasswordCheck waits for one of the shared password-check slots (never
// the device-reserved ones), at most the guard's total waiting budget.
func (g *LoginGuard) AcquirePasswordCheck(parent context.Context) (*PasswordCheck, error) {
	ctx, cancel := context.WithTimeout(parent, g.maxWait)
	defer cancel()
	select {
	case g.checks <- struct{}{}:
		return &PasswordCheck{checks: g.checks}, nil
	case <-ctx.Done():
		if parent.Err() == nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return nil, ErrLoginTimeout
		}
		return nil, ctx.Err()
	}
}

func (c *PasswordCheck) Release() {
	<-c.checks
}

func (g *LoginGuard) acquire(parent context.Context, lane map[string]*guardAccount, key, ipKey string, checks chan struct{}) (*LoginAttempt, error) {
	ctx, cancel := context.WithTimeout(parent, g.maxWait)
	defer cancel()
	deadline, _ := ctx.Deadline()

	g.mu.Lock()
	now := g.now()
	g.pruneExpiredLocked(now)

	if ipKey != "" && g.ips[ipKey] >= g.maxIPQueue {
		g.mu.Unlock()
		return nil, ErrLoginBusy
	}

	acct, ok := lane[key]
	if !ok {
		if len(lane) >= g.maxAccounts && !evictOldestLocked(lane, key) {
			g.mu.Unlock()
			return nil, ErrLoginBusy
		}
		acct = &guardAccount{}
		lane[key] = acct
	}
	acct.seen = now
	g.takeIPLocked(ipKey)

	fail := func(err error) (*LoginAttempt, error) {
		if parent.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			err = ErrLoginTimeout
		}
		return nil, err
	}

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
			return fail(ctx.Err())
		}
	} else {
		acct.busy = true
		g.mu.Unlock()
	}

	g.mu.Lock()
	delay := g.delayFor(acct.failures)
	if delay > 0 && time.Until(deadline) < delay {
		// Waiting out the delay would exceed the budget: give the turn back
		// now instead of sleeping until the deadline.
		g.handoffLocked(acct)
		g.releaseIPLocked(ipKey)
		g.mu.Unlock()
		return nil, ErrLoginTimeout
	}
	g.mu.Unlock()
	if err := g.wait(ctx, delay, acct, ipKey); err != nil {
		return fail(err)
	}

	// Bound simultaneous bcrypt comparisons.
	select {
	case checks <- struct{}{}:
	case <-ctx.Done():
		g.mu.Lock()
		g.handoffLocked(acct)
		g.releaseIPLocked(ipKey)
		g.mu.Unlock()
		return fail(ctx.Err())
	}

	return &LoginAttempt{guard: g, ipKey: ipKey, checks: checks, account: acct}, nil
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

// Release finishes the attempt: frees the password-check, queue and IP slots,
// and records success (clearing failures) or failure (growing delay) for the
// lane the attempt used.
func (a *LoginAttempt) Release(success bool) {
	g := a.guard
	<-a.checks

	g.mu.Lock()
	if success {
		a.account.failures = 0
	} else {
		a.account.failures++
		if a.accountKey != "" {
			acct, ok := g.accounts[a.accountKey]
			if !ok && (len(g.accounts) < g.maxAccounts || evictOldestLocked(g.accounts, a.accountKey)) {
				acct = &guardAccount{}
				g.accounts[a.accountKey] = acct
				ok = true
			}
			if ok {
				acct.failures++
				acct.seen = g.now()
			}
		}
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

func (g *LoginGuard) takeIPLocked(ipKey string) {
	if ipKey != "" {
		g.ips[ipKey]++
	}
}

func (g *LoginGuard) releaseIPLocked(ipKey string) {
	if ipKey == "" {
		return
	}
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
	for _, lane := range []map[string]*guardAccount{g.accounts, g.devices} {
		for key, acct := range lane {
			if acct.busy || len(acct.waiters) > 0 {
				continue
			}
			if now.Sub(acct.seen) > g.entryTTL {
				delete(lane, key)
			}
		}
	}
}

// evictOldestLocked removes the least recently seen idle entry when a lane is
// at its hard cap. It reports whether anything was evicted.
func evictOldestLocked(lane map[string]*guardAccount, skipKey string) bool {
	var oldestKey string
	var oldest time.Time
	for key, acct := range lane {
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
	delete(lane, oldestKey)
	return true
}

// StartJanitor removes expired entries on a timer until ctx is done.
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
