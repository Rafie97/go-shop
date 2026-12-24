package safehttp

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
)

func TestPublicAddressAndRedirectChecks(t *testing.T) {
	var dialled atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			_, _ = w.Write([]byte("public ok"))
		case "/private":
			http.Redirect(w, r, "https://private.test/ok", http.StatusFound)
		case "/insecure":
			http.Redirect(w, r, "http://private.test/ok", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	opts := options{
		timeout:  2 * time.Second,
		maxBytes: MaxResponseBytes,
		lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			if host == "private.test" {
				return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
		},
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dialled.Store(true)
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
		tlsConfig: &tls.Config{InsecureSkipVerify: true}, // test server certificate only
	}
	c := newClient(opts)
	ctx := context.Background()

	data, err := c.Get(ctx, "https://public.test/ok")
	if err != nil || string(data) != "public ok" {
		t.Fatalf("public Get = %q, %v", data, err)
	}
	if _, err := c.Get(ctx, "https://public.test/private"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("redirect to private IP err = %v, want ErrBlockedAddress", err)
	}
	if _, err := c.Get(ctx, "https://public.test/insecure"); !errors.Is(err, ErrBlockedScheme) {
		t.Fatalf("redirect to http err = %v, want ErrBlockedScheme", err)
	}

	// A name that resolves to a public address first and a private one second
	// is refused before any connection is made.
	dialled.Store(false)
	mixed := opts
	mixed.lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("10.0.0.1")}, nil
	}
	if _, err := newClient(mixed).Get(ctx, "https://mixed.test/ok"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("mixed public/private resolution err = %v, want ErrBlockedAddress", err)
	}
	if dialled.Load() {
		t.Fatal("mixed resolution reached the dialer")
	}
	if _, err := newClient(options{lookup: func(context.Context, string) ([]netip.Addr, error) {
		return nil, nil
	}}).Get(ctx, "https://empty.test/"); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("empty resolution err = %v, want ErrBlockedAddress", err)
	}
	if _, err := newClient(options{lookup: func(context.Context, string) ([]netip.Addr, error) {
		return nil, errors.New("dns down")
	}}).Get(ctx, "https://down.test/"); err == nil {
		t.Fatal("lookup failure succeeded")
	}
}
