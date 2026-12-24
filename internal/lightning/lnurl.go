package lightning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/rafa/go-shop/internal/safehttp"
)

var (
	ErrAddress          = errors.New("invalid Lightning address")
	ErrLNURLResponse    = errors.New("invalid wallet response")
	ErrAmountOutOfRange = errors.New("amount is outside the wallet's limits")
	ErrNoVerifyURL      = errors.New("wallet does not support payment verification")
)

// Client talks to wallets over LNURL-pay and LUD-21 using the checked client.
type Client struct {
	http   *safehttp.Client
	scheme string
	now    func() time.Time
}

// New returns a client for real wallets (HTTPS only).
func New(httpClient *safehttp.Client) *Client {
	return &Client{http: httpClient, scheme: "https", now: time.Now}
}

// ForTests returns a client that builds http URLs so it can call local fakes.
// It still enforces the response limits and invoice checks.
func ForTests(httpClient *safehttp.Client) *Client {
	return &Client{http: httpClient, scheme: "http", now: time.Now}
}

// WalletInvoice is the invoice a wallet returned for a request.
type WalletInvoice struct {
	Invoice   *Invoice
	PR        string
	VerifyURL string
}

// AddressURL turns user@domain into the LNURL-pay URL for that address.
func AddressURL(address, scheme string) (string, error) {
	address = strings.TrimSpace(address)
	at := strings.IndexByte(address, '@')
	if at <= 0 || at != strings.LastIndexByte(address, '@') || at == len(address)-1 {
		return "", ErrAddress
	}
	user := strings.ToLower(address[:at])
	domain := strings.ToLower(address[at+1:])
	for i := 0; i < len(user); i++ {
		c := user[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-') {
			return "", ErrAddress
		}
	}
	if strings.ContainsAny(domain, "/\\?#@ \t\r\n") {
		return "", ErrAddress
	}
	if strings.Contains(domain, ":") {
		h, port, err := net.SplitHostPort(domain)
		if err != nil || h == "" {
			return "", ErrAddress
		}
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "", ErrAddress
		}
	}
	return scheme + "://" + domain + "/.well-known/lnurlp/" + url.PathEscape(user), nil
}

func (c *Client) getJSON(ctx context.Context, rawURL string, out any) error {
	data, err := c.http.Get(ctx, rawURL)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%w: %v", ErrLNURLResponse, err)
	}
	return nil
}

type lnurlPayRequest struct {
	Tag         string `json:"tag"`
	Callback    string `json:"callback"`
	MinSendable *int64 `json:"minSendable"`
	MaxSendable *int64 `json:"maxSendable"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
}

type lnurlCallbackResponse struct {
	PR     string `json:"pr"`
	Verify string `json:"verify"`
	Status string `json:"status"`
	Reason string `json:"reason"`
}

// RequestInvoice asks the wallet at address for an invoice for exactly
// amountSat sats. It checks the LNURL limits, decodes the invoice and checks
// its network, amount and expiry.
func (c *Client) RequestInvoice(ctx context.Context, address string, amountSat int64) (*WalletInvoice, error) {
	if amountSat <= 0 || amountSat > (1<<63-1)/1000 {
		return nil, ErrAmountOutOfRange
	}
	msat := amountSat * 1000
	payURL, err := AddressURL(address, c.scheme)
	if err != nil {
		return nil, err
	}
	var pay lnurlPayRequest
	if err := c.getJSON(ctx, payURL, &pay); err != nil {
		return nil, err
	}
	if (pay.Status != "" && pay.Status != "OK") || pay.Tag != "payRequest" {
		return nil, fmt.Errorf("%w: %s", ErrLNURLResponse, pay.Reason)
	}
	if pay.MinSendable == nil || pay.MaxSendable == nil || *pay.MinSendable <= 0 ||
		*pay.MaxSendable < *pay.MinSendable || msat < *pay.MinSendable || msat > *pay.MaxSendable {
		return nil, ErrAmountOutOfRange
	}
	callback, err := url.Parse(pay.Callback)
	if err != nil || callback.Host == "" || callback.Scheme != c.scheme {
		return nil, ErrLNURLResponse
	}
	query := callback.Query()
	query.Set("amount", strconv.FormatInt(msat, 10))
	callback.RawQuery = query.Encode()

	var answer lnurlCallbackResponse
	if err := c.getJSON(ctx, callback.String(), &answer); err != nil {
		return nil, err
	}
	if answer.Status != "" && answer.Status != "OK" {
		return nil, fmt.Errorf("%w: %s", ErrLNURLResponse, answer.Reason)
	}
	if answer.PR == "" {
		return nil, ErrLNURLResponse
	}
	if answer.Verify == "" {
		return nil, ErrNoVerifyURL
	}
	verify, err := url.Parse(answer.Verify)
	if err != nil || verify.Host == "" || verify.Scheme != c.scheme {
		return nil, ErrNoVerifyURL
	}
	inv, err := DecodeInvoice(answer.PR)
	if err != nil {
		return nil, err
	}
	if err := inv.CheckForPayment(amountSat, c.now()); err != nil {
		return nil, err
	}
	return &WalletInvoice{Invoice: inv, PR: answer.PR, VerifyURL: answer.Verify}, nil
}
