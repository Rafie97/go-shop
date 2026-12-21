package safehttp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func TestIsPublicAddr(t *testing.T) {
	public := []string{"93.184.216.34", "1.1.1.1", "2606:4700:4700::1111", "8.8.8.8"}
	for _, raw := range public {
		if !IsPublicAddr(netip.MustParseAddr(raw)) {
			t.Errorf("IsPublicAddr(%s) = false, want true", raw)
		}
	}
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "169.254.169.254",
		"100.64.0.1", "192.0.2.1", "198.51.100.1", "203.0.113.1", "198.18.0.1",
		"240.0.0.1", "224.0.0.1", "0.0.0.0", "::1", "fe80::1", "fc00::1",
		"ff02::1", "::", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "2001:db8::1",
		"64:ff9b::1", "64:ff9b::7f00:1", "64:ff9b:1::1", "2002::1", "2002:7f00:1::1",
	}
	for _, raw := range blocked {
		if IsPublicAddr(netip.MustParseAddr(raw)) {
			t.Errorf("IsPublicAddr(%s) = true, want false", raw)
		}
	}
	if IsPublicAddr(netip.Addr{}) {
		t.Error("invalid address accepted")
	}
}

func TestNewRefusesBadSchemesAndAddresses(t *testing.T) {
	c := New()
	if c.timeout != Timeout || c.maxBytes != MaxResponseBytes || c.allowHTTP {
		t.Fatalf("production client settings = %v %v %v", c.timeout, c.maxBytes, c.allowHTTP)
	}
	ctx := context.Background()
	for _, raw := range []string{"http://example.com/", "example.com", "https://", "::bad"} {
		if _, err := c.Get(ctx, raw); err == nil {
			t.Errorf("Get(%q) succeeded, want scheme/URL error", raw)
		}
	}
	if _, err := c.Get(ctx, "http://example.com/"); !errors.Is(err, ErrBlockedScheme) {
		t.Errorf("http scheme err = %v, want ErrBlockedScheme", err)
	}
	for _, raw := range []string{
		"https://127.0.0.1:1/", "https://10.0.0.1/", "https://192.168.1.1/",
		"https://169.254.169.254/", "https://[::1]/", "https://[::ffff:127.0.0.1]/",
		"https://100.64.0.1/",
	} {
		_, err := c.Get(ctx, raw)
		if !errors.Is(err, ErrBlockedAddress) {
			t.Errorf("Get(%s) err = %v, want ErrBlockedAddress", raw, err)
		}
	}
}

func TestForTestsFetchLimits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/big":
			_, _ = w.Write([]byte(make([]byte, MaxResponseBytes+100)))
		case "/status":
			w.WriteHeader(http.StatusBadGateway)
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	c := ForTests()
	ctx := context.Background()

	data, err := c.Get(ctx, server.URL+"/ok")
	if err != nil || string(data) != `{"ok":true}` {
		t.Fatalf("Get ok = %q, %v", data, err)
	}
	if _, err := c.Get(ctx, server.URL+"/big"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized reply err = %v, want ErrTooLarge", err)
	}
	_, err = c.Get(ctx, server.URL+"/status")
	var statusErr *StatusError
	if !errors.As(err, &statusErr) || statusErr.Code != http.StatusBadGateway {
		t.Fatalf("status err = %v, want StatusError 502", err)
	}
	if _, err := c.Get(ctx, server.URL+"/redirect"); err != nil {
		t.Fatalf("allowed redirect: %v", err)
	}
	if _, err := c.Get(ctx, server.URL+"/loop"); !errors.Is(err, ErrTooManyRedirects) {
		t.Fatalf("redirect loop err = %v, want ErrTooManyRedirects", err)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(150 * time.Millisecond)
		_, _ = w.Write([]byte("late"))
	}))
	defer slow.Close()
	quick := newClient(options{allowHTTP: true, allowPrivate: true, timeout: 30 * time.Millisecond})
	start := time.Now()
	if _, err := quick.Get(ctx, slow.URL+"/"); err == nil {
		t.Fatal("slow reply succeeded")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("slow reply took %v, want a quick timeout", elapsed)
	}
}
