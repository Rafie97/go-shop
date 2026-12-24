package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	ListenAddr    string
	DatabaseURL   string
	StaticDir     string
	SessionExpiry time.Duration

	// PublicURL is the canonical origin (for example https://shop.example.org)
	// when the app is served over HTTPS. Nil keeps plain-HTTP development mode.
	PublicURL *url.URL

	// TrustedProxies are the addresses whose X-Forwarded-* headers are believed.
	TrustedProxies []netip.Prefix

	// AdminAllowedNetworks, when non-empty, restricts /admin and /setup to
	// client IPs inside these prefixes (everyone else gets 404). Empty means
	// no restriction.
	AdminAllowedNetworks []netip.Prefix

	// RateLimits holds the per-minute budgets for unauthenticated POST routes.
	RateLimits RateLimits
}

// RateLimits are per-minute request budgets (see ratelimit).
type RateLimits struct {
	PublicPostPerGuest int
	PublicPostPerIP    int
	ReviewPerGuest     int
	ReviewPerIP        int
	OrderPerGuest      int
	OrderPerIP         int
}

// DefaultRateLimits returns the built-in budgets before env overrides.
func DefaultRateLimits() RateLimits {
	return RateLimits{
		PublicPostPerGuest: 240,
		PublicPostPerIP:    1200,
		ReviewPerGuest:     10,
		ReviewPerIP:        30,
		OrderPerGuest:      5,
		OrderPerIP:         10,
	}
}

func Load() (*Config, error) {
	cfg := &Config{
		ListenAddr:    getEnv("LISTEN_ADDR", ":8080"),
		DatabaseURL:   getEnv("DATABASE_URL", "host=/run/postgresql dbname=goshop sslmode=disable"),
		StaticDir:     getEnv("STATIC_DIR", "static"),
		SessionExpiry: 7 * 24 * time.Hour,
		RateLimits:    DefaultRateLimits(),
	}

	if raw := strings.TrimSpace(os.Getenv("PUBLIC_URL")); raw != "" {
		publicURL, err := parsePublicURL(raw)
		if err != nil {
			return nil, fmt.Errorf("PUBLIC_URL: %w", err)
		}
		cfg.PublicURL = publicURL
	}

	proxies, err := parseTrustedProxies(os.Getenv("TRUSTED_PROXIES"))
	if err != nil {
		return nil, fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}
	cfg.TrustedProxies = proxies

	adminNets, err := parseTrustedProxies(os.Getenv("ADMIN_ALLOWED_NETWORKS"))
	if err != nil {
		return nil, fmt.Errorf("ADMIN_ALLOWED_NETWORKS: %w", err)
	}
	cfg.AdminAllowedNetworks = adminNets

	if cfg.PublicURL != nil && strings.EqualFold(cfg.PublicURL.Scheme, "https") && len(cfg.TrustedProxies) == 0 {
		return nil, fmt.Errorf("PUBLIC_URL is https but TRUSTED_PROXIES is empty: set TRUSTED_PROXIES to the reverse proxy address(es) or every request will redirect in a loop")
	}

	limits := []struct {
		key    string
		target *int
	}{
		{"RATE_LIMIT_PUBLIC_GUEST", &cfg.RateLimits.PublicPostPerGuest},
		{"RATE_LIMIT_PUBLIC_IP", &cfg.RateLimits.PublicPostPerIP},
		{"RATE_LIMIT_REVIEW_GUEST", &cfg.RateLimits.ReviewPerGuest},
		{"RATE_LIMIT_REVIEW_IP", &cfg.RateLimits.ReviewPerIP},
		{"RATE_LIMIT_ORDER_GUEST", &cfg.RateLimits.OrderPerGuest},
		{"RATE_LIMIT_ORDER_IP", &cfg.RateLimits.OrderPerIP},
	}
	for _, limit := range limits {
		value, err := getEnvPositiveInt(limit.key, *limit.target)
		if err != nil {
			return nil, err
		}
		*limit.target = value
	}

	return cfg, nil
}

func getEnvPositiveInt(key string, fallback int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 {
		return 0, fmt.Errorf("%s must be a positive integer", key)
	}
	return value, nil
}

func parsePublicURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("scheme must be http or https")
	}
	if u.Host == "" {
		return nil, fmt.Errorf("missing host")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("must not contain credentials, query or fragment")
	}
	if u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("must not contain a path")
	}
	u.Path = ""
	return u, nil
}

// parseTrustedProxies parses a comma-separated list of IPs and CIDRs (used for
// TRUSTED_PROXIES and ADMIN_ALLOWED_NETWORKS).
func parseTrustedProxies(raw string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if strings.Contains(part, "/") {
			prefix, err := netip.ParsePrefix(part)
			if err != nil {
				return nil, err
			}
			out = append(out, prefix.Masked())
			continue
		}
		ip, err := netip.ParseAddr(part)
		if err != nil {
			return nil, err
		}
		out = append(out, netip.PrefixFrom(ip, ip.BitLen()))
	}
	return out, nil
}

// AdminAllowed reports whether a client IP may reach /admin and /setup.
// With no ADMIN_ALLOWED_NETWORKS configured every client is allowed.
func (c *Config) AdminAllowed(ip netip.Addr) bool {
	if len(c.AdminAllowedNetworks) == 0 {
		return true
	}
	if !ip.IsValid() {
		return false
	}
	ip = ip.Unmap()
	for _, prefix := range c.AdminAllowedNetworks {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// SecureCookies reports whether session cookies should carry the Secure flag:
// always when the canonical public URL is HTTPS, never in plain-HTTP mode.
func (c *Config) SecureCookies() bool {
	return c.PublicURL != nil && strings.EqualFold(c.PublicURL.Scheme, "https")
}

// PublicURLString returns the configured public origin without a trailing
// slash, or "" when PUBLIC_URL is unset.
func (c *Config) PublicURLString() string {
	if c.PublicURL == nil {
		return ""
	}
	return c.PublicURL.String()
}

func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
