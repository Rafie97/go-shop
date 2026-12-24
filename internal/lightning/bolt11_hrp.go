package lightning

import (
	"math/big"
	"strings"
)

var (
	// secp256k1 group order and half of it, for the low-S rule.
	curveOrder = mustBigInt("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEBAAEDCE6AF48A03BBFD25E8CD0364141")
	curveHalf  = new(big.Int).Rsh(curveOrder, 1)

	msatPerUnit = map[byte]*big.Int{
		'm': big.NewInt(100_000_000),
		'u': big.NewInt(100_000),
		'n': big.NewInt(100),
		'p': big.NewInt(1),
	}
	msatNoMultiplier = big.NewInt(100_000_000_000)

	// Feature bits this shop knows. An unknown even feature bit means the
	// reader cannot understand a required feature, so the invoice is refused.
	knownEvenFeatures = map[int]bool{
		0: true, 2: true, 4: true, 6: true, 8: true, 10: true,
		12: true, 14: true, 16: true, 18: true, 20: true, 22: true,
		24: true, 48: true,
	}
	// secp256k1 field prime, for basic signature bounds.
	fieldPrime = mustBigInt("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFEFFFFFC2F")
)

func mustBigInt(hex string) *big.Int {
	v, ok := new(big.Int).SetString(hex, 16)
	if !ok {
		panic("bad constant " + hex)
	}
	return v
}

// signatureRecoverable reports whether r and the recovery id point at a valid
// point on secp256k1 (its x coordinate must have a square root y). It is the
// cheap part of public-key recovery and catches random or broken signatures.
func signatureRecoverable(r *big.Int, recoveryID byte) bool {
	x := new(big.Int).Set(r)
	if recoveryID >= 2 {
		x.Add(x, curveOrder)
	}
	if x.Cmp(fieldPrime) >= 0 {
		return false
	}
	// y^2 = x^3 + 7 mod p; p = 3 mod 4 so a square root exists iff
	// rhs^((p-1)/2) == 1 (or rhs == 0).
	rhs := new(big.Int).Exp(x, big.NewInt(3), fieldPrime)
	rhs.Add(rhs, big.NewInt(7))
	rhs.Mod(rhs, fieldPrime)
	if rhs.Sign() == 0 {
		return true
	}
	exp := new(big.Int).Sub(fieldPrime, big.NewInt(1))
	exp.Rsh(exp, 1)
	leg := new(big.Int).Exp(rhs, exp, fieldPrime)
	return leg.Cmp(big.NewInt(1)) == 0
}

// readFeatureBits reads a feature field bit by bit into a big.Int where bit N
// is feature N.
func readFeatureBits(r *bitReader) (*big.Int, error) {
	v := new(big.Int)
	for r.remaining() > 0 {
		bit, err := r.readBits(1)
		if err != nil {
			return nil, err
		}
		v.Lsh(v, 1)
		if bit == 1 {
			v.Or(v, big.NewInt(1))
		}
	}
	return v, nil
}

func checkFeatures(v *big.Int) error {
	for i := 0; i < v.BitLen(); i++ {
		if v.Bit(i) == 1 && i%2 == 0 && !knownEvenFeatures[i] {
			return ErrInvalidInvoice
		}
	}
	return nil
}

func parseHRP(hrp string) (string, int64, error) {
	network, rest := "", ""
	for _, prefix := range []string{"lnbcrt", "lnbc", "lntbs", "lntb"} {
		if strings.HasPrefix(hrp, prefix) {
			network = prefix
			rest = hrp[len(prefix):]
			break
		}
	}
	if network == "" {
		return "", 0, ErrInvalidInvoice
	}
	if rest == "" {
		return network, 0, nil
	}
	multiplier := byte(0)
	if strings.ContainsRune("munp", rune(rest[len(rest)-1])) {
		multiplier = rest[len(rest)-1]
		rest = rest[:len(rest)-1]
	}
	if rest == "" || (len(rest) > 1 && rest[0] == '0') {
		return "", 0, ErrInvalidInvoice
	}
	for i := 0; i < len(rest); i++ {
		if rest[i] < '0' || rest[i] > '9' {
			return "", 0, ErrInvalidInvoice
		}
	}
	if multiplier == 'p' && rest[len(rest)-1] != '0' {
		return "", 0, ErrInvalidInvoice
	}
	amount, ok := new(big.Int).SetString(rest, 10)
	if !ok || amount.Sign() <= 0 {
		return "", 0, ErrInvalidInvoice
	}
	factor := msatNoMultiplier
	if multiplier != 0 {
		factor = msatPerUnit[multiplier]
	}
	total := new(big.Int).Mul(amount, factor)
	if !total.IsInt64() || total.Int64() <= 0 {
		return "", 0, ErrInvalidInvoice
	}
	return network, total.Int64(), nil
}
