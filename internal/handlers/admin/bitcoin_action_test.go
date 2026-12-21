package admin

import (
	"testing"

	"github.com/rafa/go-shop/internal/services"
)

// bitcoinAddressChange works when the previous settings could not be read
// (nil) as well as for a first save and a change.
func TestBitcoinAddressChangeHelper(t *testing.T) {
	action, old := bitcoinAddressChange(nil, "shop@example.org")
	if action != "bitcoin.address.set" || old != "" {
		t.Fatalf("nil previous = %q, %q", action, old)
	}
	action, old = bitcoinAddressChange(&services.BitcoinSettings{}, "shop@example.org")
	if action != "bitcoin.address.set" || old != "" {
		t.Fatalf("first save = %q, %q", action, old)
	}
	action, old = bitcoinAddressChange(&services.BitcoinSettings{Address: "a@example.org"}, "b@example.org")
	if action != "bitcoin.address.changed" || old != "a@example.org" {
		t.Fatalf("change = %q, %q", action, old)
	}
	action, old = bitcoinAddressChange(&services.BitcoinSettings{Address: "a@example.org"}, "a@example.org")
	if action != "bitcoin.address.set" || old != "a@example.org" {
		t.Fatalf("same = %q, %q", action, old)
	}
}
