// Package lightning talks to Lightning wallets: decoding BOLT11 invoices,
// LNURL-pay and LUD-21 payment verification.
package lightning

import (
	"errors"
	"math"
	"math/big"
	"strings"
	"time"
	"unicode/utf8"
)

const DefaultExpiry = 3600 * time.Second

var (
	ErrInvalidInvoice     = errors.New("invalid Lightning invoice")
	ErrUnsupportedNetwork = errors.New("invoice is not for Bitcoin mainnet")
	ErrWrongAmount        = errors.New("invoice amount does not match")
	ErrInvoiceExpired     = errors.New("invoice has expired")
)

// Invoice is the part of a BOLT11 invoice this shop needs.
type Invoice struct {
	Raw         string
	Network     string
	AmountMsat  int64
	PaymentHash [32]byte
	Timestamp   time.Time
	Expiry      time.Duration
	Description string
}

func (inv *Invoice) ExpiresAt() time.Time {
	return inv.Timestamp.Add(inv.Expiry)
}

// CheckForPayment checks that the invoice is for Bitcoin mainnet, asks for
// exactly amountSat sats and has not expired at now.
func (inv *Invoice) CheckForPayment(amountSat int64, now time.Time) error {
	if inv.Network != "lnbc" {
		return ErrUnsupportedNetwork
	}
	if inv.AmountMsat <= 0 || inv.AmountMsat != amountSat*1000 {
		return ErrWrongAmount
	}
	if !now.Before(inv.ExpiresAt()) {
		return ErrInvoiceExpired
	}
	return nil
}

type bitReader struct {
	words []byte
	pos   int
	end   int
}

func newBitReader(words []byte) *bitReader {
	return &bitReader{words: words, end: len(words) * 5}
}

func (r *bitReader) remaining() int { return r.end - r.pos }

func (r *bitReader) readBits(n int) (uint64, error) {
	if n < 0 || n > 64 || n > r.remaining() {
		return 0, ErrInvalidInvoice
	}
	var v uint64
	for i := 0; i < n; i++ {
		word := r.words[r.pos/5]
		off := uint(r.pos % 5)
		bit := (word >> (4 - off)) & 1
		v = v<<1 | uint64(bit)
		r.pos++
	}
	return v, nil
}

func (r *bitReader) readBytes(n int) ([]byte, error) {
	out := make([]byte, n)
	for i := range out {
		v, err := r.readBits(8)
		if err != nil {
			return nil, err
		}
		out[i] = byte(v)
	}
	return out, nil
}

// takeField returns a reader over the next dataBits and moves past them.
func (r *bitReader) takeField(dataBits int) (*bitReader, error) {
	if dataBits < 0 || dataBits > r.remaining() {
		return nil, ErrInvalidInvoice
	}
	field := &bitReader{words: r.words, pos: r.pos, end: r.pos + dataBits}
	r.pos += dataBits
	return field, nil
}

// DecodeInvoice decodes a BOLT11 invoice. It checks the bech32 checksum, the
// amount, network, payment hash, expiry, field lengths, feature bits and the
// cheap signature rules (recovery id and low-S when a public key is present).
func DecodeInvoice(raw string) (*Invoice, error) {
	text := strings.TrimSpace(raw)
	if len(text) >= 10 && strings.EqualFold(text[:10], "lightning:") {
		text = text[10:]
	}
	hrp, words, err := bech32Decode(text)
	if err != nil {
		return nil, ErrInvalidInvoice
	}
	network, amountMsat, err := parseHRP(hrp)
	if err != nil {
		return nil, err
	}

	br := newBitReader(words)
	ts, err := br.readBits(35)
	if err != nil {
		return nil, ErrInvalidInvoice
	}
	inv := &Invoice{
		Raw:        text,
		Network:    network,
		AmountMsat: amountMsat,
		Timestamp:  time.Unix(int64(ts), 0).UTC(),
		Expiry:     DefaultExpiry,
	}

	var hashCount, secretCount, descCount, hashDescCount, expiryCount, pubkeyCount int
	var signature [65]byte

	for br.remaining() > 520 {
		tag, err := br.readBits(5)
		if err != nil {
			return nil, ErrInvalidInvoice
		}
		length, err := br.readBits(10)
		if err != nil || length > 2048 {
			return nil, ErrInvalidInvoice
		}
		dataBits := int(length) * 5
		if br.remaining()-dataBits < 520 {
			return nil, ErrInvalidInvoice
		}
		switch tag {
		case 1, 16, 23: // p payment hash, s payment secret, h hashed description
			if length != 52 {
				return nil, ErrInvalidInvoice
			}
			field, err := br.takeField(dataBits)
			if err != nil {
				return nil, err
			}
			b, err := field.readBytes(32)
			if err != nil {
				return nil, ErrInvalidInvoice
			}
			switch tag {
			case 1:
				hashCount++
				copy(inv.PaymentHash[:], b)
			case 16:
				secretCount++
			case 23:
				hashDescCount++
			}
		case 13: // d description
			field, err := br.takeField(dataBits)
			if err != nil {
				return nil, err
			}
			b, err := field.readBytes(dataBits / 8)
			if err != nil || !utf8.Valid(b) {
				return nil, ErrInvalidInvoice
			}
			descCount++
			inv.Description = string(b)
		case 6: // x expiry
			if dataBits == 0 || dataBits > 64 {
				return nil, ErrInvalidInvoice
			}
			field, err := br.takeField(dataBits)
			if err != nil {
				return nil, err
			}
			seconds, err := field.readBits(dataBits)
			if err != nil || seconds == 0 || seconds > uint64(math.MaxInt64/int64(time.Second)) {
				return nil, ErrInvalidInvoice
			}
			expiryCount++
			inv.Expiry = time.Duration(seconds) * time.Second
		case 19: // n public key
			if length != 53 {
				return nil, ErrInvalidInvoice
			}
			if _, err := br.takeField(dataBits); err != nil {
				return nil, err
			}
			pubkeyCount++
		case 5: // features
			field, err := br.takeField(dataBits)
			if err != nil {
				return nil, err
			}
			features, err := readFeatureBits(field)
			if err != nil || checkFeatures(features) != nil {
				return nil, ErrInvalidInvoice
			}
		default:
			if _, err := br.takeField(dataBits); err != nil {
				return nil, err
			}
		}
	}
	if br.remaining() != 520 {
		return nil, ErrInvalidInvoice
	}
	sig, err := br.readBytes(65)
	if err != nil {
		return nil, ErrInvalidInvoice
	}
	copy(signature[:], sig)
	if hashCount != 1 || secretCount != 1 || descCount+hashDescCount != 1 || expiryCount > 1 || pubkeyCount > 1 {
		return nil, ErrInvalidInvoice
	}
	if signature[64] > 3 {
		return nil, ErrInvalidInvoice
	}
	r := new(big.Int).SetBytes(signature[:32])
	s := new(big.Int).SetBytes(signature[32:64])
	if r.Sign() == 0 || s.Sign() == 0 || r.Cmp(fieldPrime) >= 0 || s.Cmp(curveOrder) >= 0 {
		return nil, ErrInvalidInvoice
	}
	if pubkeyCount == 1 && s.Cmp(curveHalf) > 0 {
		return nil, ErrInvalidInvoice
	}
	if !signatureRecoverable(r, signature[64]) {
		return nil, ErrInvalidInvoice
	}
	return inv, nil
}
