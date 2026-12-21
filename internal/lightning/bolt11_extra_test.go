package lightning

import (
	"errors"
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
