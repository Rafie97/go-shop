// Package fakes holds fake wallet, price and relay services for tests. Each
// can be told to be slow, go down, send bad data or lie about payments.
package fakes

import (
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

const testCharset = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"

var testGenerator = [5]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}

func testPolymod(values []byte) uint32 {
	chk := uint32(1)
	for _, v := range values {
		top := chk >> 25
		chk = (chk&0x1ffffff)<<5 ^ uint32(v)
		for i := 0; i < 5; i++ {
			if (top>>uint(i))&1 == 1 {
				chk ^= testGenerator[i]
			}
		}
	}
	return chk
}

func testHRPExpand(hrp string) []byte {
	out := make([]byte, 0, len(hrp)*2+1)
	for i := 0; i < len(hrp); i++ {
		out = append(out, hrp[i]>>5)
	}
	out = append(out, 0)
	for i := 0; i < len(hrp); i++ {
		out = append(out, hrp[i]&31)
	}
	return out
}

func bech32Encode(hrp string, words []byte) string {
	values := append(testHRPExpand(hrp), words...)
	check := testPolymod(append(append([]byte{}, values...), 0, 0, 0, 0, 0, 0)) ^ 1
	for i := 0; i < 6; i++ {
		words = append(words, byte((check>>uint(5*(5-i)))&31))
	}
	var b strings.Builder
	b.WriteString(hrp)
	b.WriteByte('1')
	for _, w := range words {
		b.WriteByte(testCharset[w])
	}
	return b.String()
}

type bitWriter struct{ bits []byte }

func (b *bitWriter) writeBits(v uint64, n int) {
	for i := n - 1; i >= 0; i-- {
		b.bits = append(b.bits, byte((v>>uint(i))&1))
	}
}

func (b *bitWriter) writeBytes(data []byte) {
	for _, x := range data {
		b.writeBits(uint64(x), 8)
	}
}

func (b *bitWriter) words() []byte {
	for len(b.bits)%5 != 0 {
		b.bits = append(b.bits, 0)
	}
	out := make([]byte, 0, len(b.bits)/5)
	for i := 0; i < len(b.bits); i += 5 {
		var v byte
		for j := 0; j < 5; j++ {
			v = v<<1 | b.bits[i+j]
		}
		out = append(out, v)
	}
	return out
}

func hrpForMsat(msat int64) string {
	switch {
	case msat%100_000_000_000 == 0:
		return "lnbc" + strconv.FormatInt(msat/100_000_000_000, 10)
	case msat%100_000_000 == 0:
		return "lnbc" + strconv.FormatInt(msat/100_000_000, 10) + "m"
	case msat%100_000 == 0:
		return "lnbc" + strconv.FormatInt(msat/100_000, 10) + "u"
	case msat%100 == 0:
		return "lnbc" + strconv.FormatInt(msat/100, 10) + "n"
	default:
		return "lnbc" + strconv.FormatInt(msat, 10) + "p"
	}
}

// TestInvoice builds a structurally valid BOLT11 invoice for amountMsat
// millisatoshis that the decoder accepts.
func TestInvoice(amountMsat int64, paymentHash [32]byte, expiry time.Duration, now time.Time) string {
	return TestInvoiceSeconds(amountMsat, paymentHash, uint64(expiry/time.Second), now)
}

// TestInvoiceSeconds is TestInvoice with the expiry given in whole seconds.
func TestInvoiceSeconds(amountMsat int64, paymentHash [32]byte, secs uint64, now time.Time) string {
	w := &bitWriter{}
	w.writeBits(uint64(now.Unix()), 35)
	w.writeBits(1, 5) // p
	w.writeBits(52, 10)
	w.writeBytes(paymentHash[:])
	w.writeBits(0, 4)
	desc := []byte("go-shop test")
	descWords := (len(desc)*8 + 4) / 5
	w.writeBits(13, 5) // d
	w.writeBits(uint64(descWords), 10)
	w.writeBytes(desc)
	w.writeBits(0, descWords*5-len(desc)*8)
	w.writeBits(16, 5) // s
	w.writeBits(52, 10)
	w.writeBytes(bytesRepeat(0x11, 32))
	w.writeBits(0, 4)
	w.writeBits(6, 5) // x
	nbits := 5
	for nbits < 64 && (uint64(1)<<uint(nbits))-1 < secs {
		nbits += 5
	}
	w.writeBits(uint64(nbits/5), 10)
	w.writeBits(secs, nbits)
	gx, _ := hex.DecodeString("79BE667EF9DCBBAC55A06295CE870B07029BFCDB2DCE28D959F2815B16F81798")
	sig := make([]byte, 64)
	copy(sig[:32], gx)
	sig[63] = 1
	w.writeBytes(sig)
	w.writeBits(0, 8) // recovery id 0
	return bech32Encode(hrpForMsat(amountMsat), w.words())
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}
