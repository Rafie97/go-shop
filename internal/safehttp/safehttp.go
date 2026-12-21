// Package safehttp is the one HTTP client used for outside URLs. It allows
// only HTTPS to public IP addresses, checks every redirect the same way,
// gives up after 5 seconds, and reads at most 64 KiB.
package safehttp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

const (
	// Timeout is the whole-request limit for outside calls.
	Timeout = 5 * time.Second
	// MaxResponseBytes is the most body bytes accepted from an outside URL.
	MaxResponseBytes = 64 << 10
	maxRedirects     = 5
)

var (
	ErrBlockedScheme    = errors.New("only https URLs are allowed")
	ErrBlockedAddress   = errors.New("the URL resolves to a non-public IP address")
	ErrTooLarge         = errors.New("the response is larger than 64 KiB")
	ErrTooManyRedirects = errors.New("too many redirects")
)

// StatusError is returned for a non-2xx answer.
type StatusError struct{ Code int }

func (e *StatusError) Error() string { return fmt.Sprintf("outside URL returned HTTP %d", e.Code) }

// Client fetches outside URLs with the checks above.
type Client struct {
	http      *http.Client
	timeout   time.Duration
	maxBytes  int64
	allowHTTP bool
}

type options struct {
	allowHTTP    bool
	allowPrivate bool
	timeout      time.Duration
	maxBytes     int64
	lookup       func(ctx context.Context, host string) ([]netip.Addr, error)
	dial         func(ctx context.Context, network, addr string) (net.Conn, error)
	tlsConfig    *tls.Config
}

// New returns the production client: HTTPS to public IPs only.
func New() *Client {
	return newClient(options{timeout: Timeout, maxBytes: MaxResponseBytes})
}

// ForTests returns a client that also allows HTTP and private addresses, so
// tests can call fakes on 127.0.0.1:0. The size and time limits still apply.
func ForTests() *Client {
	return newClient(options{allowHTTP: true, allowPrivate: true, timeout: Timeout, maxBytes: MaxResponseBytes})
}

func newClient(opts options) *Client {
	if opts.timeout <= 0 {
		opts.timeout = Timeout
	}
	if opts.maxBytes <= 0 {
		opts.maxBytes = MaxResponseBytes
	}
	dialer := &net.Dialer{Timeout: opts.timeout}
	baseDial := dialer.DialContext
	if opts.dial != nil {
		baseDial = opts.dial
	}
	lookup := func(ctx context.Context, host string) ([]netip.Addr, error) {
		if opts.lookup != nil {
			return opts.lookup(ctx, host)
		}
		return defaultLookup(ctx, host)
	}

	transport := &http.Transport{
		Proxy:                 nil, // an environment proxy must not bypass these checks
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   opts.timeout,
		ResponseHeaderTimeout: opts.timeout,
		TLSClientConfig:       opts.tlsConfig,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := lookup(ctx, host)
			if err != nil {
				return nil, err
			}
			if len(ips) == 0 {
				return nil, ErrBlockedAddress
			}
			if !opts.allowPrivate {
				for _, ip := range ips {
					if !IsPublicAddr(ip) {
						return nil, ErrBlockedAddress
					}
				}
			}
			var lastErr error
			for _, ip := range ips {
				conn, err := baseDial(ctx, network, net.JoinHostPort(ip.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}

	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return ErrTooManyRedirects
			}
			if !opts.allowHTTP && req.URL.Scheme != "https" {
				return ErrBlockedScheme
			}
			return nil
		},
	}
	return &Client{http: client, timeout: opts.timeout, maxBytes: opts.maxBytes, allowHTTP: opts.allowHTTP}
}

// lookupIPAddr is swapped in tests so name resolution never touches the network.
var lookupIPAddr = func(ctx context.Context, host string) ([]net.IPAddr, error) {
	return net.DefaultResolver.LookupIPAddr(ctx, host)
}

func defaultLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{addr}, nil
	}
	addrs, err := lookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if ip, ok := netip.AddrFromSlice(a.IP); ok {
			out = append(out, ip.Unmap())
		}
	}
	return out, nil
}

var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"),
	// IPv6 forms that can carry an IPv4 address, including private ones.
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}

// IsPublicAddr reports whether addr is a public unicast address. Private,
// loopback, link-local, multicast, unspecified, reserved and IPv6-mapped
// private addresses are refused.
func IsPublicAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() ||
		addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, prefix := range blockedPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

// Get fetches rawURL and returns at most MaxResponseBytes. Only 2xx answers
// count as success.
func (c *Client) Get(ctx context.Context, rawURL string) ([]byte, error) {
	data, _, err := c.GetWithHeader(ctx, rawURL)
	return data, err
}

// GetWithHeader is Get and also returns the response headers (for example the
// Date a price source reports).
func (c *Client) GetWithHeader(ctx context.Context, rawURL string) ([]byte, http.Header, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, nil, err
	}
	if u.Host == "" || (u.Scheme != "https" && !(c.allowHTTP && u.Scheme == "http")) {
		return nil, nil, ErrBlockedScheme
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "go-shop")
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil, &StatusError{Code: resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, c.maxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if int64(len(data)) > c.maxBytes {
		return nil, nil, ErrTooLarge
	}
	return data, resp.Header, nil
}
