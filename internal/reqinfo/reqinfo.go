// Package reqinfo derives the client address and external scheme from a
// request. X-Forwarded-* headers are honoured only when the immediate peer is
// one of the configured trusted proxies, so a LAN client cannot spoof them.
package reqinfo

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

type contextKey struct{}

// Info is the request metadata attached to every request context.
type Info struct {
	// ClientIP is the address of the originating client (never a trusted
	// proxy when forwarding headers were present and valid).
	ClientIP netip.Addr
	// Scheme is "http" or "https" as seen by the client.
	Scheme string
	// Host is the Host header sent by the client.
	Host string
	// GuestID is the server-signed browser identifier from the guest cookie,
	// present only when the request carried a valid cookie. It is used for
	// rate limiting only (never for identity or authorization).
	GuestID string
}

// WithGuestID returns a copy of ctx whose Info carries the guest ID.
func WithGuestID(ctx context.Context, guestID string) context.Context {
	info := Get(ctx)
	info.GuestID = guestID
	return context.WithValue(ctx, contextKey{}, info)
}

// IPKey returns the rate-limit key for an address: IPv4 addresses are used
// as-is and IPv6 addresses are grouped by their /64 prefix, so one client
// cannot rotate through addresses inside its subnet to evade a limit.
func IPKey(ip netip.Addr) string {
	if !ip.IsValid() {
		return "unknown"
	}
	ip = ip.Unmap()
	if ip.Is4() {
		return ip.String()
	}
	return netip.PrefixFrom(ip, 64).Masked().String()
}

// Middleware attaches Info to the request context.
func Middleware(trusted []netip.Prefix) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			info := Info{Scheme: "http", Host: r.Host}
			if r.TLS != nil {
				info.Scheme = "https"
			}

			peer := remoteIP(r.RemoteAddr)
			info.ClientIP = peer

			if isTrusted(peer, trusted) {
				if proto := forwardedProto(r.Header.Values("X-Forwarded-Proto")); proto != "" {
					info.Scheme = proto
				}
				if ip := forwardedClient(peer, r.Header.Values("X-Forwarded-For"), trusted); ip.IsValid() {
					info.ClientIP = ip
				}
			}

			ctx := context.WithValue(r.Context(), contextKey{}, info)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// Get returns the request Info attached by Middleware.
func Get(ctx context.Context) Info {
	info, _ := ctx.Value(contextKey{}).(Info)
	return info
}

func remoteIP(remoteAddr string) netip.Addr {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil {
		return netip.Addr{}
	}
	return ip.Unmap()
}

func isTrusted(ip netip.Addr, trusted []netip.Prefix) bool {
	if !ip.IsValid() {
		return false
	}
	for _, prefix := range trusted {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func forwardedProto(values []string) string {
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			switch strings.ToLower(strings.TrimSpace(part)) {
			case "http":
				return "http"
			case "https":
				return "https"
			}
		}
	}
	return ""
}

// forwardedClient walks X-Forwarded-For right to left while the current hop is
// a trusted proxy, so an attacker-supplied leftmost entry cannot be used unless
// every proxy in front of the app is itself trusted.
func forwardedClient(peer netip.Addr, values []string, trusted []netip.Prefix) netip.Addr {
	var chain []string
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				chain = append(chain, part)
			}
		}
	}

	client := peer
	for i := len(chain) - 1; i >= 0; i-- {
		if !isTrusted(client, trusted) {
			break
		}
		ip, err := netip.ParseAddr(chain[i])
		if err != nil {
			break
		}
		client = ip.Unmap()
	}
	return client
}
