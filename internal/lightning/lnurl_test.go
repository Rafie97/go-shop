package lightning

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/safehttp"
)

func testClient() *Client {
	return ForTests(safehttp.ForTests())
}

func TestAddressURL(t *testing.T) {
	for _, tc := range []struct {
		address, scheme, want string
		ok                    bool
	}{
		{"alice@example.com", "https", "https://example.com/.well-known/lnurlp/alice", true},
		{"Alice@Example.COM", "https", "https://example.com/.well-known/lnurlp/alice", true},
		{"a.b_c-1@shop.test:8443", "http", "http://shop.test:8443/.well-known/lnurlp/a.b_c-1", true},
		{"", "https", "", false},
		{"alice", "https", "", false},
		{"@example.com", "https", "", false},
		{"alice@", "https", "", false},
		{"a@b@c", "https", "", false},
		{"bad user@example.com", "https", "", false},
		{"alice@example.com/path", "https", "", false},
		{"alice@example.com?x=1", "https", "", false},
		{"alice@example.com:abc", "https", "", false},
		{"alice@example.com:0", "https", "", false},
		{"alice@example.com:70000", "https", "", false},
	} {
		got, err := AddressURL(tc.address, tc.scheme)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("AddressURL(%q, %q) = %q, %v; want %q ok=%v", tc.address, tc.scheme, got, err, tc.want, tc.ok)
		}
	}
}

func TestRequestInvoiceAndCheckPaymentWithFakeWallet(t *testing.T) {
	wallet := fakes.NewWallet()
	defer wallet.Close()
	c := testClient()
	ctx := context.Background()

	got, err := c.RequestInvoice(ctx, wallet.Address("alice"), 250_000)
	if err != nil {
		t.Fatalf("RequestInvoice: %v", err)
	}
	if got.Invoice.AmountMsat != 250_000_000 || got.VerifyURL == "" || got.PR == "" {
		t.Fatalf("invoice = %+v", got)
	}

	paid, err := c.CheckPayment(ctx, got.VerifyURL, got.Invoice.PaymentHash)
	if err != nil || paid {
		t.Fatalf("before settling: paid=%v err=%v", paid, err)
	}
	wallet.Set(func(w *fakes.Wallet) { w.Settled = true })
	paid, err = c.CheckPayment(ctx, got.VerifyURL, got.Invoice.PaymentHash)
	if err != nil || !paid {
		t.Fatalf("after settling: paid=%v err=%v", paid, err)
	}
	other := sha256.Sum256([]byte("another order"))
	paid, err = c.CheckPayment(ctx, got.VerifyURL, other)
	if err == nil || paid {
		t.Fatalf("wrong payment hash: paid=%v err=%v, want error", paid, err)
	}

	for mode, wantErr := range map[string]bool{"settled-only": true, "wrong": true, "error": true} {
		wallet.Set(func(w *fakes.Wallet) { w.VerifyMode = mode })
		paid, err := c.CheckPayment(ctx, got.VerifyURL, got.Invoice.PaymentHash)
		if paid || (err != nil) != wantErr {
			t.Errorf("mode %s: paid=%v err=%v, want error=%v", mode, paid, err, wantErr)
		}
	}
	if calls := wallet.Calls(); calls < 5 {
		t.Fatalf("verify calls = %d", calls)
	}
}

func TestRequestInvoiceRefusals(t *testing.T) {
	wallet := fakes.NewWallet()
	defer wallet.Close()
	c := testClient()
	ctx := context.Background()
	address := wallet.Address("alice")

	if _, err := c.RequestInvoice(ctx, address, 0); !errors.Is(err, ErrAmountOutOfRange) {
		t.Fatalf("zero amount err = %v", err)
	}
	if _, err := c.RequestInvoice(ctx, address, -5); !errors.Is(err, ErrAmountOutOfRange) {
		t.Fatalf("negative amount err = %v", err)
	}
	if _, err := c.RequestInvoice(ctx, "bad", 1000); !errors.Is(err, ErrAddress) {
		t.Fatalf("bad address err = %v", err)
	}
	wallet.Set(func(w *fakes.Wallet) { w.MinMsat = 2000 })
	if _, err := c.RequestInvoice(ctx, address, 1); !errors.Is(err, ErrAmountOutOfRange) {
		t.Fatalf("below min err = %v", err)
	}
	wallet.Set(func(w *fakes.Wallet) { w.MinMsat = 1000; w.MaxMsat = 5000 })
	if _, err := c.RequestInvoice(ctx, address, 10); !errors.Is(err, ErrAmountOutOfRange) {
		t.Fatalf("above max err = %v", err)
	}
	wallet.Set(func(w *fakes.Wallet) { w.MaxMsat = 1_000_000_000_000 })

	wallet.Set(func(w *fakes.Wallet) { w.Down = true })
	if _, err := c.RequestInvoice(ctx, address, 1000); err == nil {
		t.Fatal("down wallet succeeded")
	}
	wallet.Set(func(w *fakes.Wallet) { w.Down = false; w.BadData = true })
	if _, err := c.RequestInvoice(ctx, address, 1000); !errors.Is(err, ErrLNURLResponse) {
		t.Fatalf("bad data err = %v", err)
	}
	wallet.Set(func(w *fakes.Wallet) { w.BadData = false; w.WrongAmount = true })
	if _, err := c.RequestInvoice(ctx, address, 1000); !errors.Is(err, ErrWrongAmount) {
		t.Fatalf("wrong amount err = %v", err)
	}
	wallet.Set(func(w *fakes.Wallet) { w.WrongAmount = false; w.NoVerify = true })
	if _, err := c.RequestInvoice(ctx, address, 1000); !errors.Is(err, ErrNoVerifyURL) {
		t.Fatalf("no verify URL err = %v", err)
	}
	wallet.Set(func(w *fakes.Wallet) { w.NoVerify = false; w.Twice = true })
	if _, err := c.RequestInvoice(ctx, address, 1000); !errors.Is(err, ErrLNURLResponse) {
		t.Fatalf("twice answer err = %v", err)
	}
	wallet.Set(func(w *fakes.Wallet) { w.Twice = false })

	c.now = func() time.Time { return time.Now().Add(time.Hour) }
	if _, err := c.RequestInvoice(ctx, address, 1000); !errors.Is(err, ErrInvoiceExpired) {
		t.Fatalf("expired invoice err = %v", err)
	}
	c.now = time.Now
	wallet.Set(func(w *fakes.Wallet) { w.Slow = 5 * time.Millisecond })
	if _, err := c.RequestInvoice(ctx, address, 1000); err != nil {
		t.Fatalf("slow but allowed wallet: %v", err)
	}
}
