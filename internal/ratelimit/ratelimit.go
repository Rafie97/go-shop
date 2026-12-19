// Package ratelimit provides small in-memory limiters for the single-process
// server: a per-key fixed-window limiter for public POST routes and an
// exponential backoff for failed logins.
package ratelimit

import (
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/rafa/go-shop/internal/reqinfo"
)

// Limiter is a per-key fixed-window request limiter.
type Limiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	buckets map[string]*bucket
	now     func() time.Time
}

type bucket struct {
	count int
	reset time.Time
}

func New(limit int, window time.Duration) *Limiter {
	return &Limiter{
		limit:   limit,
		window:  window,
		buckets: make(map[string]*bucket),
		now:     time.Now,
	}
}

// Allow reports whether key may make another request, and if not, how long
// until the current window resets.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if len(l.buckets) > 10000 {
		for k, b := range l.buckets {
			if now.After(b.reset) {
				delete(l.buckets, k)
			}
		}
	}

	b, ok := l.buckets[key]
	if !ok || now.After(b.reset) {
		b = &bucket{reset: now.Add(l.window)}
		l.buckets[key] = b
	}
	if b.count >= l.limit {
		return false, b.reset.Sub(now)
	}
	b.count++
	return true, 0
}

// HTTP limits requests per client IP (from reqinfo, so proxy headers are only
// trusted when the peer is a configured trusted proxy).
func (l *Limiter) HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := reqinfo.Get(r.Context()).ClientIP
		key := ip.String()
		if !ip.IsValid() {
			key = "unknown"
		}
		if ok, retry := l.Allow(key); !ok {
			writeLimitResponse(w, retry)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Combo applies a per-guest limit plus an overall per-IP cap. A request
// without a valid guest cookie only counts against the IP cap. The guest ID
// is not a security control: anyone can discard the cookie and fall back to
// the IP budget.
type Combo struct {
	guest *Limiter
	ip    *Limiter
}

func NewCombo(guestLimit, ipLimit int, window time.Duration) *Combo {
	return &Combo{
		guest: New(guestLimit, window),
		ip:    New(ipLimit, window),
	}
}

// Allow checks the guest budget first (when a guest ID is present) and then
// the overall IP cap, so a guest hitting their own limit does not consume the
// shared IP budget.
func (c *Combo) Allow(guestID, ipKey string) (bool, time.Duration) {
	if guestID != "" {
		if ok, retry := c.guest.Allow(guestID); !ok {
			return false, retry
		}
	}
	return c.ip.Allow(ipKey)
}

// HTTP limits requests using the client IP and signed guest cookie from the
// request context.
func (c *Combo) HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := reqinfo.Get(r.Context())
		ipKey := info.ClientIP.String()
		if !info.ClientIP.IsValid() {
			ipKey = "unknown"
		}
		if ok, retry := c.Allow(info.GuestID, ipKey); !ok {
			writeLimitResponse(w, retry)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeLimitResponse(w http.ResponseWriter, retry time.Duration) {
	seconds := int(retry/time.Second) + 1
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	http.Error(w, "Too many requests. Try again shortly.", http.StatusTooManyRequests)
}

// Backoff delays repeated attempts per key (for example username and client
// IP). The delay grows exponentially from base up to max, and entries expire
// after a quiet period, so there is no permanent lockout.
type Backoff struct {
	mu       sync.Mutex
	entries  map[string]*failure
	base     time.Duration
	max      time.Duration
	entryTTL time.Duration
	now      func() time.Time
}

type failure struct {
	count int
	seen  time.Time
}

func NewBackoff(base, max time.Duration) *Backoff {
	return &Backoff{
		entries:  make(map[string]*failure),
		base:     base,
		max:      max,
		entryTTL: 15 * time.Minute,
		now:      time.Now,
	}
}

// Begin records an attempt for each key and returns the longest delay that
// applies before the attempt should be processed. Call Reset with the same
// keys after a successful attempt.
func (b *Backoff) Begin(keys ...string) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()

	now := b.now()
	if len(b.entries) > 10000 {
		for k, e := range b.entries {
			if now.Sub(e.seen) > b.entryTTL {
				delete(b.entries, k)
			}
		}
	}

	var delay time.Duration
	for _, key := range keys {
		if key == "" {
			continue
		}
		e, ok := b.entries[key]
		if !ok || now.Sub(e.seen) > b.entryTTL {
			e = &failure{}
			b.entries[key] = e
		}
		if d := b.delayFor(e.count); d > delay {
			delay = d
		}
		e.count++
		e.seen = now
	}
	return delay
}

// Reset clears the failure history for the given keys.
func (b *Backoff) Reset(keys ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, key := range keys {
		delete(b.entries, key)
	}
}

func (b *Backoff) delayFor(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	d := b.base
	for i := 1; i < failures && d < b.max; i++ {
		d *= 2
	}
	if d > b.max {
		d = b.max
	}
	return d
}
