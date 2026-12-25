package fakes

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type walletInvoice struct {
	preimage [32]byte
	pr       string
}

// Wallet is a fake LNURL-pay wallet with LUD-21 verification.
type Wallet struct {
	server *httptest.Server
	mu     sync.Mutex

	Down        bool
	Slow        time.Duration
	BadData     bool
	WrongAmount bool
	NoVerify    bool
	Twice       bool
	MinMsat     int64
	MaxMsat     int64
	Expiry      time.Duration
	Settled     bool
	VerifyMode  string // "ok" (default), "settled-only", "wrong", "error"
	VerifyCalls int
	// Now optionally sets the clock used for invoice timestamps (tests).
	Now          func() time.Time
	InvoiceCalls int
	// OnInvoice runs without the wallet mutex just before /callback answers,
	// so a test can change settings while an invoice is being made.
	OnInvoice func()
	// HoldVerify optionally returns a channel that /verify waits on before it
	// answers, or the request's context ends.
	HoldVerify func(hashHex string) <-chan struct{}

	invoices map[string]*walletInvoice
}

// Invoices reports how many invoices the fake wallet issued.
func (w *Wallet) Invoices() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.InvoiceCalls
}

func NewWallet() *Wallet {
	w := &Wallet{
		MinMsat: 1000, MaxMsat: 1_000_000_000_000, Expiry: 10 * time.Minute,
		VerifyMode: "ok", invoices: map[string]*walletInvoice{},
	}
	w.server = httptest.NewServer(http.HandlerFunc(w.handle))
	return w
}

func (w *Wallet) Close() { w.server.Close() }

// Address returns a Lightning address for user pointing at this fake.
func (w *Wallet) Address(user string) string {
	u, _ := url.Parse(w.server.URL)
	return user + "@" + u.Host
}

func (w *Wallet) URL(path string) string { return w.server.URL + path }

// Set changes fields under the lock.
func (w *Wallet) Set(fn func(*Wallet)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	fn(w)
}

func (w *Wallet) Calls() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.VerifyCalls
}

func (w *Wallet) writeJSON(rw http.ResponseWriter, v any) {
	data, _ := json.Marshal(v)
	rw.Header().Set("Content-Type", "application/json")
	_, _ = rw.Write(data)
	w.mu.Lock()
	twice := w.Twice
	w.mu.Unlock()
	if twice {
		_, _ = rw.Write(data)
	}
}

func (w *Wallet) handle(rw http.ResponseWriter, r *http.Request) {
	w.mu.Lock()
	slow, down, bad := w.Slow, w.Down, w.BadData
	w.mu.Unlock()
	if slow > 0 {
		time.Sleep(slow)
	}
	if down {
		http.Error(rw, "wallet is down", http.StatusServiceUnavailable)
		return
	}
	if bad {
		_, _ = rw.Write([]byte("not json"))
		return
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/.well-known/lnurlp/"):
		w.mu.Lock()
		resp := map[string]any{
			"tag": "payRequest", "callback": w.server.URL + "/callback",
			"minSendable": w.MinMsat, "maxSendable": w.MaxMsat,
		}
		w.mu.Unlock()
		w.writeJSON(rw, resp)
	case r.URL.Path == "/callback":
		amount, err := strconv.ParseInt(r.URL.Query().Get("amount"), 10, 64)
		if err != nil || amount <= 0 {
			http.Error(rw, "bad amount", http.StatusBadRequest)
			return
		}
		w.mu.Lock()
		if w.WrongAmount {
			amount += 1000
		}
		expiry, noVerify, nowFn := w.Expiry, w.NoVerify, w.Now
		w.mu.Unlock()
		now := time.Now()
		if nowFn != nil {
			now = nowFn()
		}
		var preimage [32]byte
		_, _ = rand.Read(preimage[:])
		hash := sha256.Sum256(preimage[:])
		pr := TestInvoice(amount, hash, expiry, now)
		hashHex := hex.EncodeToString(hash[:])
		w.mu.Lock()
		w.invoices[hashHex] = &walletInvoice{preimage: preimage, pr: pr}
		w.InvoiceCalls++
		onInvoice := w.OnInvoice
		w.mu.Unlock()
		resp := map[string]any{"status": "OK", "pr": pr, "routes": []any{}}
		if !noVerify {
			resp["verify"] = w.server.URL + "/verify/" + hashHex
		}
		if onInvoice != nil {
			onInvoice()
		}
		w.writeJSON(rw, resp)
	case strings.HasPrefix(r.URL.Path, "/verify/"):
		hashHex := strings.TrimPrefix(r.URL.Path, "/verify/")
		w.mu.Lock()
		inv := w.invoices[hashHex]
		mode, settled := w.VerifyMode, w.Settled
		hold := w.HoldVerify
		w.VerifyCalls++
		w.mu.Unlock()
		if hold != nil {
			if ch := hold(hashHex); ch != nil {
				select {
				case <-ch:
				case <-r.Context().Done():
					return
				}
			}
		}
		if inv == nil || mode == "error" {
			w.writeJSON(rw, map[string]any{"status": "ERROR", "reason": "Not found"})
			return
		}
		resp := map[string]any{"status": "OK", "settled": settled, "pr": inv.pr}
		if settled {
			switch mode {
			case "settled-only":
				resp["preimage"] = nil
			case "wrong":
				wrong := sha256.Sum256([]byte("wrong preimage"))
				resp["preimage"] = hex.EncodeToString(wrong[:])
			default:
				resp["preimage"] = hex.EncodeToString(inv.preimage[:])
			}
		} else {
			resp["preimage"] = nil
		}
		w.writeJSON(rw, resp)
	default:
		http.NotFound(rw, r)
	}
}
