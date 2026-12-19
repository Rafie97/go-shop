package keys

import (
	"bytes"
	"testing"
)

func TestDeriveKeyPurposesDiffer(t *testing.T) {
	base := []byte("0123456789abcdef0123456789abcdef")
	g := DeriveKey(base, PurposeGuestCookie)
	d := DeriveKey(base, PurposeStaffDevice)
	if bytes.Equal(g, d) || bytes.Equal(g, base) || bytes.Equal(d, base) {
		t.Fatal("derived keys must differ from each other and from the base key")
	}
	if !bytes.Equal(g, DeriveKey(base, PurposeGuestCookie)) {
		t.Fatal("derivation must be deterministic")
	}
}
