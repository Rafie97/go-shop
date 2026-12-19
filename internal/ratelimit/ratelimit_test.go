package ratelimit

import (
	"context"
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

func TestLimiterHardCapsEntries(t *testing.T) {
	limiter := New(5, time.Minute)
	limiter.maxEntries = 3
	for i := 0; i < 20; i++ {
		limiter.Allow(string(rune('a' + i)))
	}
	limiter.mu.Lock()
	n := len(limiter.buckets)
	limiter.mu.Unlock()
	if n > 3 {
		t.Fatalf("buckets = %d, want <= 3", n)
	}
}

func TestLimiterJanitorPrunesExpired(t *testing.T) {
	limiter := New(5, 20*time.Millisecond)
	limiter.Allow("k")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	limiter.StartJanitor(ctx, 10*time.Millisecond)

	deadline := time.Now().Add(time.Second)
	for {
		limiter.mu.Lock()
		n := len(limiter.buckets)
		limiter.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("janitor did not prune expired buckets (still %d)", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestComboJanitorPrunesBothLimiters(t *testing.T) {
	combo := NewCombo(5, 5, 20*time.Millisecond)
	combo.Allow("guest", "ip")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	combo.StartJanitor(ctx, 10*time.Millisecond)

	deadline := time.Now().Add(time.Second)
	for {
		combo.guest.mu.Lock()
		gn := len(combo.guest.buckets)
		combo.guest.mu.Unlock()
		combo.ip.mu.Lock()
		in := len(combo.ip.buckets)
		combo.ip.mu.Unlock()
		if gn == 0 && in == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("janitor left buckets behind: guest=%d ip=%d", gn, in)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestComboHTTPSharesIPv6SubnetBudget(t *testing.T) {
	combo := NewCombo(100, 1, time.Minute)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := reqinfo.Middleware(nil)(combo.HTTP(next))

	request := func(remoteAddr string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://shop.lan/partials/cart/render", nil)
		req.RemoteAddr = remoteAddr
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	if rec := request("[2001:db8:1:2::1]:1111"); rec.Code != http.StatusOK {
		t.Fatalf("first address status = %d, want 200", rec.Code)
	}
	// A different address in the same /64 shares the budget.
	if rec := request("[2001:db8:1:2:ffff::9]:2222"); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("same /64 status = %d, want 429", rec.Code)
	}
	// Another /64 has its own budget.
	if rec := request("[2001:db8:1:3::1]:3333"); rec.Code != http.StatusOK {
		t.Fatalf("different /64 status = %d, want 200", rec.Code)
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
