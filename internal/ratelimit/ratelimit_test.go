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

func TestComboAppliesGuestAndIPBudget(t *testing.T) {
	combo := NewCombo(2, 3, time.Minute)

	// Guest a uses its own 2/min budget; the third request is denied by the
	// guest limit without consuming the shared IP budget.
	if ok, _ := combo.Allow("guest-a", "ip1"); !ok {
		t.Fatal("guest-a request 1 should pass")
	}
	if ok, _ := combo.Allow("guest-a", "ip1"); !ok {
		t.Fatal("guest-a request 2 should pass")
	}
	if ok, _ := combo.Allow("guest-a", "ip1"); ok {
		t.Fatal("guest-a request 3 should hit the guest limit")
	}

	// Guest b on the same IP has one IP slot left.
	if ok, _ := combo.Allow("guest-b", "ip1"); !ok {
		t.Fatal("guest-b first request should use the last IP slot")
	}
	if ok, _ := combo.Allow("guest-b", "ip1"); ok {
		t.Fatal("guest-b second request should hit the IP cap")
	}

	// A request with no valid guest cookie counts only against the IP cap.
	if ok, _ := combo.Allow("", "ip1"); ok {
		t.Fatal("anonymous request on a full IP should be denied")
	}
	if ok, _ := combo.Allow("", "ip2"); !ok {
		t.Fatal("another IP should have its own budget")
	}
}

func TestComboAnonymousRequestsOnlyUseIPLimit(t *testing.T) {
	combo := NewCombo(1, 2, time.Minute)
	if ok, _ := combo.Allow("", "ip1"); !ok {
		t.Fatal("anonymous request 1 should pass")
	}
	if ok, _ := combo.Allow("", "ip1"); !ok {
		t.Fatal("anonymous request 2 should pass")
	}
	if ok, _ := combo.Allow("", "ip1"); ok {
		t.Fatal("anonymous request 3 should hit the IP cap")
	}
}

func TestComboHTTPUsesGuestFromContext(t *testing.T) {
	combo := NewCombo(1, 10, time.Minute)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	// Stand-in for the guest cookie middleware: runs after reqinfo and adds a
	// guest ID to the request context.
	guestSetter := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if guest := r.Header.Get("X-Test-Guest"); guest != "" {
				r = r.WithContext(reqinfo.WithGuestID(r.Context(), guest))
			}
			next.ServeHTTP(w, r)
		})
	}
	handler := reqinfo.Middleware(nil)(guestSetter(combo.HTTP(next)))

	makeReq := func(guest string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://shop.lan/partials/cart/render", nil)
		req.RemoteAddr = "192.168.1.30:4567"
		if guest != "" {
			req.Header.Set("X-Test-Guest", guest)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if rec := makeReq("g1"); rec.Code != http.StatusOK {
		t.Fatalf("first g1 status = %d, want 200", rec.Code)
	}
	if rec := makeReq("g1"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("second g1 status = %d, want 429", rec.Code)
	}
	if rec := makeReq("g2"); rec.Code != http.StatusOK {
		t.Fatalf("g2 status = %d, want 200", rec.Code)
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
