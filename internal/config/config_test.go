package config

import (
	"net/netip"
	"testing"
)

func TestParsePublicURL(t *testing.T) {
	valid := []string{
		"https://shop.example.org",
		"https://shop.example.org/",
		"http://192.168.1.10:8080",
	}
	for _, raw := range valid {
		u, err := parsePublicURL(raw)
		if err != nil {
			t.Fatalf("parsePublicURL(%q) error: %v", raw, err)
		}
		if u.Path != "" {
			t.Fatalf("parsePublicURL(%q) kept path %q", raw, u.Path)
		}
	}

	invalid := []string{
		"shop.example.org",
		"ftp://shop.example.org",
		"https://",
		"https://shop.example.org/sub",
		"https://shop.example.org/?a=1",
		"https://user:pass@shop.example.org",
	}
	for _, raw := range invalid {
		if _, err := parsePublicURL(raw); err == nil {
			t.Fatalf("parsePublicURL(%q) should fail", raw)
		}
	}
}

func TestParseTrustedProxies(t *testing.T) {
	prefixes, err := parseTrustedProxies("127.0.0.1, 10.0.0.0/8,::1")
	if err != nil {
		t.Fatalf("parseTrustedProxies error: %v", err)
	}
	if len(prefixes) != 3 {
		t.Fatalf("got %d prefixes, want 3", len(prefixes))
	}
	if prefixes[0].Bits() != 32 || prefixes[1].Bits() != 8 {
		t.Fatalf("unexpected prefix lengths: %v", prefixes)
	}

	if _, err := parseTrustedProxies("not-an-ip"); err == nil {
		t.Fatal("parseTrustedProxies should reject invalid entries")
	}
}

func TestRateLimitDefaultsAndOverrides(t *testing.T) {
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.RateLimits != DefaultRateLimits() {
		t.Fatalf("RateLimits = %+v, want defaults %+v", cfg.RateLimits, DefaultRateLimits())
	}
	if cfg.RateLimits.PublicPostPerGuest != 240 || cfg.RateLimits.PublicPostPerIP != 1200 ||
		cfg.RateLimits.ReviewPerGuest != 10 || cfg.RateLimits.ReviewPerIP != 30 {
		t.Fatalf("unexpected default limits: %+v", cfg.RateLimits)
	}

	t.Setenv("RATE_LIMIT_PUBLIC_IP", "50")
	t.Setenv("RATE_LIMIT_REVIEW_IP", "12")
	t.Setenv("RATE_LIMIT_ORDER_IP", "40")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load error with overrides: %v", err)
	}
	if cfg.RateLimits.PublicPostPerIP != 50 || cfg.RateLimits.ReviewPerIP != 12 ||
		cfg.RateLimits.OrderPerGuest != 5 || cfg.RateLimits.OrderPerIP != 40 {
		t.Fatalf("overrides not applied: %+v", cfg.RateLimits)
	}
	if cfg.RateLimits.PublicPostPerGuest != 240 || cfg.RateLimits.ReviewPerGuest != 10 {
		t.Fatalf("other limits changed unexpectedly: %+v", cfg.RateLimits)
	}

	t.Setenv("RATE_LIMIT_PUBLIC_GUEST", "0")
	if _, err := Load(); err == nil {
		t.Fatal("zero RATE_LIMIT_PUBLIC_GUEST should be rejected")
	}
	t.Setenv("RATE_LIMIT_PUBLIC_GUEST", "240")
	t.Setenv("RATE_LIMIT_REVIEW_GUEST", "abc")
	if _, err := Load(); err == nil {
		t.Fatal("non-numeric RATE_LIMIT_REVIEW_GUEST should be rejected")
	}
}

func TestLoadPublicURLAndSecureCookies(t *testing.T) {
	t.Setenv("PUBLIC_URL", "https://shop.example.org/")
	t.Setenv("TRUSTED_PROXIES", "127.0.0.1/32")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.PublicURLString() != "https://shop.example.org" {
		t.Fatalf("PublicURLString = %q", cfg.PublicURLString())
	}
	if !cfg.SecureCookies() {
		t.Fatal("SecureCookies should be true for https PUBLIC_URL")
	}
	if len(cfg.TrustedProxies) != 1 {
		t.Fatalf("got %d trusted proxies", len(cfg.TrustedProxies))
	}

	t.Setenv("PUBLIC_URL", "")
	cfg, err = Load()
	if err != nil {
		t.Fatalf("Load error: %v", err)
	}
	if cfg.PublicURL != nil || cfg.SecureCookies() {
		t.Fatal("unset PUBLIC_URL should keep plain-HTTP mode")
	}

	t.Setenv("PUBLIC_URL", "https://shop.example.org/path")
	if _, err := Load(); err == nil {
		t.Fatal("Load should reject PUBLIC_URL with a path")
	}
}

func TestHTTPSPublicURLRequiresTrustedProxy(t *testing.T) {
	t.Setenv("PUBLIC_URL", "https://shop.example.org")
	t.Setenv("TRUSTED_PROXIES", "")
	if _, err := Load(); err == nil {
		t.Fatal("https PUBLIC_URL without TRUSTED_PROXIES should be rejected")
	}

	t.Setenv("TRUSTED_PROXIES", "127.0.0.1/32")
	if _, err := Load(); err != nil {
		t.Fatalf("https PUBLIC_URL with a trusted proxy should load: %v", err)
	}

	t.Setenv("PUBLIC_URL", "http://192.168.1.10:8080")
	t.Setenv("TRUSTED_PROXIES", "")
	if _, err := Load(); err != nil {
		t.Fatalf("plain-http PUBLIC_URL should not require a trusted proxy: %v", err)
	}
}

func TestAdminAllowedNetworks(t *testing.T) {
	t.Setenv("PUBLIC_URL", "")
	t.Setenv("TRUSTED_PROXIES", "")
	t.Setenv("ADMIN_ALLOWED_NETWORKS", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.AdminAllowed(netip.MustParseAddr("203.0.113.9")) || !cfg.AdminAllowed(netip.Addr{}) {
		t.Fatal("empty ADMIN_ALLOWED_NETWORKS must allow every client")
	}

	t.Setenv("ADMIN_ALLOWED_NETWORKS", "10.0.10.0/24, 192.168.1.5, fd00:10::/64")
	cfg, err = Load()
	if err != nil {
		t.Fatal(err)
	}
	allowed := []string{"10.0.10.7", "192.168.1.5", "::ffff:10.0.10.200", "fd00:10::abcd"}
	denied := []string{"10.0.11.1", "192.168.1.6", "fd00:11::1"}
	for _, raw := range allowed {
		if !cfg.AdminAllowed(netip.MustParseAddr(raw)) {
			t.Fatalf("%s should be allowed", raw)
		}
	}
	for _, raw := range denied {
		if cfg.AdminAllowed(netip.MustParseAddr(raw)) {
			t.Fatalf("%s should be denied", raw)
		}
	}
	if cfg.AdminAllowed(netip.Addr{}) {
		t.Fatal("an unknown client IP must be denied when a restriction is set")
	}

	t.Setenv("ADMIN_ALLOWED_NETWORKS", "10.0.0.0/33")
	if _, err := Load(); err == nil {
		t.Fatal("invalid ADMIN_ALLOWED_NETWORKS should be rejected")
	}
}
