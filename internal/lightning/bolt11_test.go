package lightning

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

type bolt11Vectors struct {
	Valid   []string `json:"valid"`
	Invalid []string `json:"invalid"`
}

func loadVectors(t *testing.T) bolt11Vectors {
	t.Helper()
	data, err := os.ReadFile("testdata/bolt11.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors bolt11Vectors
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors.Valid) < 10 || len(vectors.Invalid) < 10 {
		t.Fatalf("vectors = %d valid, %d invalid", len(vectors.Valid), len(vectors.Invalid))
	}
	return vectors
}

func TestBOLT11SpecVectors(t *testing.T) {
	vectors := loadVectors(t)
	for i, raw := range vectors.Valid {
		inv, err := DecodeInvoice(raw)
		if err != nil {
			t.Errorf("valid vector %d failed: %v", i, err)
			continue
		}
		if inv.PaymentHash == ([32]byte{}) || inv.Timestamp.IsZero() || inv.Expiry <= 0 {
			t.Errorf("valid vector %d decoded incomplete: %+v", i, inv)
		}
	}
	for i, raw := range vectors.Invalid {
		if _, err := DecodeInvoice(raw); err == nil {
			t.Errorf("invalid vector %d was accepted", i)
		}
	}
}

func findVector(t *testing.T, vectors []string, prefix string) string {
	t.Helper()
	for _, raw := range vectors {
		if strings.HasPrefix(raw, prefix) {
			return raw
		}
	}
	t.Fatalf("no vector starting with %q", prefix)
	return ""
}

func TestBOLT11KnownFieldsAndChecks(t *testing.T) {
	vectors := loadVectors(t)

	donation, err := DecodeInvoice(findVector(t, vectors.Valid, "lnbc1pvjluez"))
	if err != nil {
		t.Fatal(err)
	}
	if donation.Network != "lnbc" || donation.AmountMsat != 0 {
		t.Fatalf("donation invoice = %+v", donation)
	}
	if !donation.Timestamp.Equal(time.Unix(1496314658, 0)) || donation.Expiry != time.Hour {
		t.Fatalf("donation time = %v expiry %v", donation.Timestamp, donation.Expiry)
	}
	if donation.PaymentHash[0] != 0x00 || donation.PaymentHash[1] != 0x01 ||
		donation.PaymentHash[30] != 0x01 || donation.PaymentHash[31] != 0x02 {
		t.Fatalf("payment hash = %x", donation.PaymentHash)
	}
	if _, err := DecodeInvoice(strings.ToUpper(donation.Raw)); err != nil {
		t.Fatalf("uppercase invoice refused: %v", err)
	}
	if _, err := DecodeInvoice("lightning:" + donation.Raw); err != nil {
		t.Fatalf("lightning: prefix refused: %v", err)
	}

	coffee, err := DecodeInvoice(findVector(t, vectors.Valid, "lnbc2500u1pvjluez"))
	if err != nil {
		t.Fatal(err)
	}
	if coffee.AmountMsat != 250_000_000 || coffee.Expiry != 60*time.Second {
		t.Fatalf("coffee invoice = %+v", coffee)
	}
	if coffee.PaymentHash != donation.PaymentHash {
		t.Fatal("coffee invoice payment hash differs")
	}
	at := coffee.Timestamp.Add(30 * time.Second)
	if err := coffee.CheckForPayment(250_000, at); err != nil {
		t.Fatalf("coffee CheckForPayment: %v", err)
	}
	if err := coffee.CheckForPayment(249_999, at); !errors.Is(err, ErrWrongAmount) {
		t.Fatalf("wrong amount err = %v", err)
	}
	if err := coffee.CheckForPayment(250_000, coffee.Timestamp.Add(60*time.Second)); !errors.Is(err, ErrInvoiceExpired) {
		t.Fatalf("expired err = %v", err)
	}
	if err := donation.CheckForPayment(1000, at); !errors.Is(err, ErrWrongAmount) {
		t.Fatalf("no-amount invoice accepted for a payment: %v", err)
	}

	big, err := DecodeInvoice(findVector(t, vectors.Valid, "lnbc20m1pvjluez"))
	if err != nil || big.AmountMsat != 2_000_000_000 {
		t.Fatalf("20m invoice = %+v, %v", big, err)
	}
	testnet, err := DecodeInvoice(findVector(t, vectors.Valid, "lntb20m1pvjluez"))
	if err != nil || testnet.Network != "lntb" {
		t.Fatalf("testnet invoice = %+v, %v", testnet, err)
	}
	if err := testnet.CheckForPayment(2_000_000, testnet.Timestamp.Add(time.Minute)); !errors.Is(err, ErrUnsupportedNetwork) {
		t.Fatalf("testnet CheckForPayment err = %v", err)
	}
}

func TestParseHRPAmounts(t *testing.T) {
	for _, tc := range []struct {
		hrp  string
		net  string
		msat int64
		ok   bool
	}{
		{"lnbc", "lnbc", 0, true},
		{"lnbc1", "lnbc", 100_000_000_000, true},
		{"lnbc1m", "lnbc", 100_000_000, true},
		{"lnbc1u", "lnbc", 100_000, true},
		{"lnbc10n", "lnbc", 1_000, true},
		{"lnbc10p", "lnbc", 10, true},
		{"lntb5u", "lntb", 500_000, true},
		{"lntbs5u", "lntbs", 500_000, true},
		{"lnbcrt5u", "lnbcrt", 500_000, true},
		{"lnbc01", "", 0, false},
		{"lnbc25x", "", 0, false},
		{"lnbc25u1", "", 0, false},
		{"lnbc1p", "", 0, false},
		{"lnxx1", "", 0, false},
		{"lnbc99999999999999999999999999999999999999", "", 0, false},
	} {
		net, msat, err := parseHRP(tc.hrp)
		if (err == nil) != tc.ok || net != tc.net || msat != tc.msat {
			t.Errorf("parseHRP(%q) = %q, %d, %v; want %q, %d, ok=%v", tc.hrp, net, msat, err, tc.net, tc.msat, tc.ok)
		}
	}
}

func FuzzDecodeInvoice(f *testing.F) {
	vectors := bolt11Vectors{}
	if data, err := os.ReadFile("testdata/bolt11.json"); err == nil {
		_ = json.Unmarshal(data, &vectors)
		for i, raw := range vectors.Valid {
			if i < 4 {
				f.Add(raw)
			}
		}
	}
	f.Add("lnbc1pvjluez")
	f.Add("")
	f.Fuzz(func(t *testing.T, raw string) {
		inv, err := DecodeInvoice(raw)
		if err != nil {
			return
		}
		if inv.Network == "" || inv.AmountMsat < 0 || inv.Expiry <= 0 {
			t.Fatalf("decoded impossible invoice: %+v", inv)
		}
		if !inv.ExpiresAt().After(inv.Timestamp) {
			t.Fatalf("decoded invoice expires at %v, not after %v", inv.ExpiresAt(), inv.Timestamp)
		}
	})
}
