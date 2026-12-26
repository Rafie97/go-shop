package lightning

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/fakes"
)

func runPayServer(t *testing.T, c *Client, pay string, callback func(serverURL string, w http.ResponseWriter, r *http.Request), wantErr error) {
	t.Helper()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/.well-known/lnurlp/") {
			_, _ = w.Write([]byte(strings.ReplaceAll(pay, "SERVER", server.URL)))
			return
		}
		callback(server.URL, w, r)
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	_, err := c.RequestInvoice(context.Background(), "alice@"+host, 1000)
	if wantErr == nil && err != nil {
		t.Errorf("want success, got %v", err)
	}
	if wantErr != nil && !errors.Is(err, wantErr) {
		t.Errorf("err = %v, want %v", err, wantErr)
	}
}

func TestRequestInvoiceRejectsHostileLNURLReplies(t *testing.T) {
	c := testClient()
	validPR := fakes.TestInvoice(1_000_000, [32]byte{1}, time.Hour, time.Now())
	goodPay := `{"tag":"payRequest","callback":"SERVER/callback","minSendable":1000,"maxSendable":100000000}`
	write := func(body string) func(string, http.ResponseWriter, *http.Request) {
		return func(_ string, w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }
	}

	runPayServer(t, c, goodPay, write(`{"status":"ERROR","reason":"no"}`), ErrLNURLResponse)
	runPayServer(t, c, `{"tag":"other","callback":"SERVER/callback","minSendable":1000,"maxSendable":100000000}`,
		func(string, http.ResponseWriter, *http.Request) {}, ErrLNURLResponse)
	runPayServer(t, c, `{"tag":"payRequest","minSendable":1000,"maxSendable":100000000}`,
		func(string, http.ResponseWriter, *http.Request) {}, ErrLNURLResponse)
	runPayServer(t, c, `{"tag":"payRequest","callback":"https://other.example/callback","minSendable":1000,"maxSendable":100000000}`,
		func(string, http.ResponseWriter, *http.Request) {}, ErrLNURLResponse)
	runPayServer(t, c, `not json`, func(string, http.ResponseWriter, *http.Request) {}, ErrLNURLResponse)
	runPayServer(t, c, `{"tag":"payRequest","callback":"SERVER/callback","minSendable":0,"maxSendable":100000000}`,
		func(string, http.ResponseWriter, *http.Request) {}, ErrAmountOutOfRange)
	runPayServer(t, c, goodPay, write(`{"status":"OK","pr":"`+validPR+`"}`), ErrNoVerifyURL)
	runPayServer(t, c, goodPay, write(`{"status":"OK","pr":"`+validPR+`","verify":"ftp://x/y"}`), ErrNoVerifyURL)
	runPayServer(t, c, goodPay, func(serverURL string, w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"status":"OK","pr":"lnbcbad","verify":"` + serverURL + `/verify/x"}`))
	}, ErrInvalidInvoice)
	runPayServer(t, c, goodPay, write(`{"status":"OK","pr":"`+validPR+`","verify":"https://other.example/v"}`), ErrNoVerifyURL)
}

func TestCheckPaymentRejectsHostileReplies(t *testing.T) {
	c := testClient()
	hash := [32]byte{7}
	cases := []struct {
		body    string
		paid    bool
		wantErr bool
	}{
		{`{"status":"OK","settled":false,"preimage":null}`, false, false},
		{`{"status":"OK","settled":true}`, false, true},
		{`{"status":"OK","settled":true,"preimage":null}`, false, true},
		{`{"status":"OK","settled":true,"preimage":"zz"}`, false, true},
		{`{"status":"OK","settled":true,"preimage":"00"}`, false, true},
		{`{"status":"OK","settled":true,"preimage":"0000000000000000000000000000000000000000000000000000000000000000"}`, false, true},
		{`{"status":"ERROR","reason":"Not found"}`, false, true},
		{`{"settled":true}`, false, true},
		{`not json`, false, true},
	}
	for _, tc := range cases {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(tc.body))
		}))
		paid, err := c.CheckPayment(context.Background(), server.URL+"/verify", hash)
		server.Close()
		if paid != tc.paid || (err != nil) != tc.wantErr {
			t.Errorf("body %q: paid=%v err=%v; want paid=%v err=%v", tc.body, paid, err, tc.paid, tc.wantErr)
		}
	}
}
