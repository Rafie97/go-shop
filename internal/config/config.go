package config

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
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
}

func Load() (*Config, error) {
	cfg := &Config{
		ListenAddr:    getEnv("LISTEN_ADDR", ":8080"),
		DatabaseURL:   getEnv("DATABASE_URL", "host=/run/postgresql dbname=goshop sslmode=disable"),
		StaticDir:     getEnv("STATIC_DIR", "static"),
		SessionExpiry: 7 * 24 * time.Hour,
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

	return cfg, nil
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
