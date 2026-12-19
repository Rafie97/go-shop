package reqinfo

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func captureInfo(t *testing.T, trusted []netip.Prefix, remoteAddr string, headers map[string]string) Info {
	t.Helper()
	var got Info
	handler := Middleware(trusted)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = Get(r.Context())
	}))
	req := httptest.NewRequest(http.MethodGet, "http://shop.lan/", nil)
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	handler.ServeHTTP(httptest.NewRecorder(), req)
	return got
}

func TestForwardedHeadersIgnoredFromUntrustedPeer(t *testing.T) {
	info := captureInfo(t, nil, "192.168.1.50:1234", map[string]string{
		"X-Forwarded-For":   "10.9.9.9",
		"X-Forwarded-Proto": "https",
	})
	if info.ClientIP != netip.MustParseAddr("192.168.1.50") {
		t.Fatalf("ClientIP = %v, want direct peer", info.ClientIP)
	}
	if info.Scheme != "http" {
		t.Fatalf("Scheme = %q, want http", info.Scheme)
	}
}

func TestForwardedHeadersUsedFromTrustedProxy(t *testing.T) {
	trusted := []netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("10.0.0.0/8"),
	}
	info := captureInfo(t, trusted, "127.0.0.1:5555", map[string]string{
		// The client-supplied leftmost entries are ignored; walking from the
		// right the first untrusted hop is the real client.
		"X-Forwarded-For":   "198.51.100.7, 203.0.113.9, 10.0.0.2",
		"X-Forwarded-Proto": "https",
	})
	if info.ClientIP != netip.MustParseAddr("203.0.113.9") {
		t.Fatalf("ClientIP = %v, want 203.0.113.9", info.ClientIP)
	}
	if info.Scheme != "https" {
		t.Fatalf("Scheme = %q, want https", info.Scheme)
	}
}

func TestIPKeyGroupsIPv6BySixtyFour(t *testing.T) {
	a := IPKey(netip.MustParseAddr("2001:db8:1:2::1"))
	b := IPKey(netip.MustParseAddr("2001:db8:1:2:ffff:ffff:ffff:9"))
	if a != b {
		t.Fatalf("same /64 should share a key: %q vs %q", a, b)
	}
	c := IPKey(netip.MustParseAddr("2001:db8:1:3::1"))
	if a == c {
		t.Fatalf("different /64 should not share a key: %q", a)
	}

	if got := IPKey(netip.MustParseAddr("192.168.1.5")); got != "192.168.1.5" {
		t.Fatalf("IPv4 key = %q", got)
	}
	if got := IPKey(netip.MustParseAddr("::ffff:192.168.1.5")); got != "192.168.1.5" {
		t.Fatalf("IPv4-mapped key = %q, want unmapped IPv4", got)
	}
	if got := IPKey(netip.Addr{}); got != "unknown" {
		t.Fatalf("invalid address key = %q", got)
	}
}

func TestForwardedForTrimsIPv4MappedAddresses(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	info := captureInfo(t, trusted, "[::ffff:127.0.0.1]:4444", map[string]string{
		"X-Forwarded-For": "::ffff:192.168.5.6",
	})
	if info.ClientIP != netip.MustParseAddr("192.168.5.6") {
		t.Fatalf("ClientIP = %v, want unmapped 192.168.5.6", info.ClientIP)
	}
}
