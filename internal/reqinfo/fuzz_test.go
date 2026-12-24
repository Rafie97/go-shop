package reqinfo

import (
	"net/netip"
	"testing"
)

func FuzzForwardedClient(f *testing.F) {
	f.Add("127.0.0.1:80", "10.0.0.1")
	f.Add("10.0.0.2:80", "198.51.100.7, 10.0.0.1")
	f.Add("10.0.0.2:80", "not-an-ip, , 10.0.0.1")
	f.Add("", "")
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	f.Fuzz(func(t *testing.T, remote, header string) {
		peer := remoteIP(remote)
		got := forwardedClient(peer, []string{header}, trusted)
		if !isTrusted(peer, trusted) && got != peer {
			t.Fatalf("untrusted peer %v changed to %v", peer, got)
		}
		if got.IsValid() && got != got.Unmap() {
			t.Fatalf("result %v is not unmapped", got)
		}
		proto := forwardedProto([]string{header})
		if proto != "" && proto != "http" && proto != "https" {
			t.Fatalf("proto = %q", proto)
		}
	})
}