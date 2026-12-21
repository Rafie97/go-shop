package lightning

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"strings"
)

type lnurlVerifyResponse struct {
	Status   string  `json:"status"`
	Settled  bool    `json:"settled"`
	Preimage *string `json:"preimage"`
	PR       string  `json:"pr"`
	Reason   string  `json:"reason"`
}

// CheckPayment asks the wallet's LUD-21 verify URL whether the invoice with
// paymentHash was paid. It reports paid only when the answer carries a secret
// whose SHA-256 equals paymentHash; settled:true alone is ignored.
func (c *Client) CheckPayment(ctx context.Context, verifyURL string, paymentHash [32]byte) (bool, error) {
	var answer lnurlVerifyResponse
	if err := c.getJSON(ctx, verifyURL, &answer); err != nil {
		return false, err
	}
	if answer.Status == "ERROR" {
		return false, fmt.Errorf("%w: %s", ErrLNURLResponse, answer.Reason)
	}
	if answer.Status != "OK" {
		return false, ErrLNURLResponse
	}
	if !answer.Settled || answer.Preimage == nil {
		return false, nil
	}
	pre, err := hex.DecodeString(strings.TrimSpace(*answer.Preimage))
	if err != nil || len(pre) != 32 {
		return false, nil
	}
	sum := sha256.Sum256(pre)
	if subtle.ConstantTimeCompare(sum[:], paymentHash[:]) != 1 {
		return false, nil
	}
	return true, nil
}
