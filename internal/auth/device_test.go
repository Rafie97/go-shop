package auth

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/guestid"
)

func TestDeviceCookieRoundTripAndTamper(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	d := NewDeviceCookies(key, true)
	tok := DeviceToken{UserID: uuid.New(), DeviceID: NewDeviceID(), Epoch: 3}

	got, ok := d.Decode(d.Encode(tok))
	if !ok || got != tok {
		t.Fatalf("round trip = %+v, %v; want %+v", got, ok, tok)
	}

	enc := d.Encode(tok)
	for _, bad := range []string{
		strings.Replace(enc, ".3.", ".4.", 1), // epoch changed
		enc[:len(enc)-1] + "0",                // signature changed
		"",
		"d1.x.y.z",
	} {
		if _, ok := d.Decode(bad); ok && bad != enc {
			t.Fatalf("tampered value %q verified", bad)
		}
	}

	other := NewDeviceCookies([]byte("another-key-another-key-another-"), true)
	if _, ok := other.Decode(enc); ok {
		t.Fatal("cookie verified under a different key")
	}

	c := d.Cookie(tok)
	if c.Name != CookieName(tok.UserID) || c.Path != "/admin" || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.MaxAge <= 0 {
		t.Fatalf("cookie attributes = %+v", c)
	}
}

// A guest cookie and a device cookie are signed with different purposes, so
// neither can stand in for the other even though both derive from one key.
func TestDeviceAndGuestCookiesAreNotInterchangeable(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	d := NewDeviceCookies(key, false)
	g := guestid.New(key, false)

	if _, ok := d.Decode(g.Sign(g.NewID())); ok {
		t.Fatal("guest cookie verified as a device cookie")
	}
	devValue := d.Encode(DeviceToken{UserID: uuid.New(), DeviceID: NewDeviceID()})
	if _, ok := g.Verify(devValue); ok {
		t.Fatal("device cookie verified as a guest cookie")
	}
	// Even a guest signature over exactly the device payload must not verify.
	payload := devValue[:strings.LastIndexByte(devValue, '.')]
	if _, ok := d.Decode(g.Sign(payload)); ok {
		t.Fatal("guest signature over a device payload verified as a device cookie")
	}
}
