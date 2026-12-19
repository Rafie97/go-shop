// Package ratelimit provides small in-memory limiters for the single-process
// server: a per-key fixed-window limiter for public POST routes and an
// exponential backoff for failed logins.
package ratelimit

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/rafa/go-shop/internal/reqinfo"
)

// Limiter is a per-key fixed-window request limiter with a hard entry cap.
type Limiter struct {
	mu         sync.Mutex
	limit      int
	window     time.Duration
	buckets    map[string]*bucket
	maxEntries int
	now        func() time.Time
}

type bucket struct {
	count int
	reset time.Time
}

func New(limit int, window time.Duration) *Limiter {
	return &Limiter{
		limit:      limit,
		window:     window,
		buckets:    make(map[string]*bucket),
		maxEntries: 10000,
		now:        time.Now,
	}
}

// Allow reports whether key may make another request, and if not, how long
// until the current window resets.
func (l *Limiter) Allow(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.now()
	if _, exists := l.buckets[key]; !exists && len(l.buckets) >= l.maxEntries {
		l.pruneLocked(now)
		for len(l.buckets) >= l.maxEntries {
			if !l.evictOldestLocked() {
				break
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

func (l *Limiter) pruneLocked(now time.Time) {
	for key, b := range l.buckets {
		if now.After(b.reset) {
			delete(l.buckets, key)
		}
	}
}

func (l *Limiter) evictOldestLocked() bool {
	var oldestKey string
	var oldest time.Time
	for key, b := range l.buckets {
		if oldestKey == "" || b.reset.Before(oldest) {
			oldestKey = key
			oldest = b.reset
		}
	}
	if oldestKey == "" {
		return false
	}
	delete(l.buckets, oldestKey)
	return true
}

// StartJanitor removes expired buckets on a timer until ctx is done.
func (l *Limiter) StartJanitor(ctx context.Context, interval time.Duration) {
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				l.mu.Lock()
				l.pruneLocked(l.now())
				l.mu.Unlock()
			}
		}
	}()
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
// StartJanitor prunes expired buckets in both underlying limiters.
func (c *Combo) StartJanitor(ctx context.Context, interval time.Duration) {
	c.guest.StartJanitor(ctx, interval)
	c.ip.StartJanitor(ctx, interval)
}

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
