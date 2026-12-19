package config

import (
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
