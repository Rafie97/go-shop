package ratelimit

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/reqinfo"
)

func TestLimiterAllowsUpToLimit(t *testing.T) {
	limiter := New(2, time.Minute)
	if ok, _ := limiter.Allow("ip"); !ok {
		t.Fatal("first request should be allowed")
	}
	if ok, _ := limiter.Allow("ip"); !ok {
		t.Fatal("second request should be allowed")
	}
	ok, retry := limiter.Allow("ip")
	if ok {
		t.Fatal("third request should be limited")
	}
	if retry <= 0 {
		t.Fatalf("retry after = %v, want > 0", retry)
	}
	if ok, _ := limiter.Allow("other-ip"); !ok {
		t.Fatal("a different key should have its own budget")
	}
}

func TestLimiterWindowResets(t *testing.T) {
	limiter := New(1, 30*time.Millisecond)
	if ok, _ := limiter.Allow("ip"); !ok {
		t.Fatal("first request should be allowed")
	}
	if ok, _ := limiter.Allow("ip"); ok {
		t.Fatal("second request should be limited")
	}
	time.Sleep(50 * time.Millisecond)
	if ok, _ := limiter.Allow("ip"); !ok {
		t.Fatal("request after window reset should be allowed")
	}
}

func TestLimiterHTTPReturns429WithRetryAfter(t *testing.T) {
	limiter := New(1, time.Minute)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := reqinfo.Middleware([]netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")})(limiter.HTTP(next))

	makeReq := func(forwardedFor string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://shop.lan/partials/cart/render", nil)
		req.RemoteAddr = "127.0.0.1:1000"
		if forwardedFor != "" {
			req.Header.Set("X-Forwarded-For", forwardedFor)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if rec := makeReq("203.0.113.10"); rec.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200", rec.Code)
	}
	rec := makeReq("203.0.113.10")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second status = %d, want 429", rec.Code)
	}
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("429 response should carry Retry-After")
	}
	if rec := makeReq("203.0.113.11"); rec.Code != http.StatusOK {
		t.Fatalf("different client status = %d, want 200", rec.Code)
	}
}

func TestBackoffDelaysIncreaseAndReset(t *testing.T) {
	b := NewBackoff(10*time.Millisecond, 80*time.Millisecond)

	want := []time.Duration{0, 10 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond, 80 * time.Millisecond, 80 * time.Millisecond}
	for i, w := range want {
		if got := b.Begin("u:alice", "ip:1.2.3.4"); got != w {
			t.Fatalf("attempt %d delay = %v, want %v", i+1, got, w)
		}
	}

	b.Reset("u:alice", "ip:1.2.3.4")
	if got := b.Begin("u:alice", "ip:1.2.3.4"); got != 0 {
		t.Fatalf("after reset delay = %v, want 0", got)
	}
}

func TestBackoffUsesLongestDelayAcrossKeys(t *testing.T) {
	b := NewBackoff(10*time.Millisecond, time.Second)
	b.Begin("u:bob", "ip:1.1.1.1")
	b.Begin("u:bob", "ip:1.1.1.1")
	// bob has two failures (next delay 20ms); the IP key has one (10ms).
	if got := b.Begin("u:bob", "ip:1.1.1.1"); got != 20*time.Millisecond {
		t.Fatalf("delay = %v, want 20ms", got)
	}
	// A different username from the same IP still gets the IP delay.
	if got := b.Begin("u:carol", "ip:1.1.1.1"); got != 40*time.Millisecond {
		t.Fatalf("delay = %v, want 40ms", got)
	}
	if got := b.Begin("u:dave", "ip:2.2.2.2"); got != 0 {
		t.Fatalf("fresh keys delay = %v, want 0", got)
	}
}
