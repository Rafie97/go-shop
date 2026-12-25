package lightning

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/fakes"
)

func TestDecodeInvoiceRejectsBadExpiryEncoding(t *testing.T) {
	pr := fakes.TestInvoice(1000, [32]byte{1}, -time.Second, time.Now())
	if _, err := DecodeInvoice(pr); !errors.Is(err, ErrInvalidInvoice) {
		t.Fatalf("bad expiry encoding err = %v, want ErrInvalidInvoice", err)
	}
}

func TestDecodeInvoiceExpiryBounds(t *testing.T) {
	now := time.Unix(1700000000, 0).UTC()
	maxSecs := uint64(math.MaxInt64 / int64(time.Second))

	inv, err := DecodeInvoice(fakes.TestInvoiceSeconds(1000, [32]byte{1}, maxSecs, now))
	if err != nil {
		t.Fatalf("largest expiry failed: %v", err)
	}
	if inv.Expiry <= 0 {
		t.Fatalf("largest expiry decoded to %v", inv.Expiry)
	}
	if !inv.ExpiresAt().After(inv.Timestamp) {
		t.Fatalf("ExpiresAt %v is not after Timestamp %v", inv.ExpiresAt(), inv.Timestamp)
	}

	if _, err := DecodeInvoice(fakes.TestInvoiceSeconds(1000, [32]byte{1}, maxSecs+1, now)); !errors.Is(err, ErrInvalidInvoice) {
		t.Fatalf("expiry one second over the limit err = %v, want ErrInvalidInvoice", err)
	}
	if _, err := DecodeInvoice(fakes.TestInvoiceSeconds(1000, [32]byte{1}, 0, now)); !errors.Is(err, ErrInvalidInvoice) {
		t.Fatalf("zero expiry err = %v, want ErrInvalidInvoice", err)
	}
}
