package fakes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"time"
)

type sourceReply struct {
	status int
	body   string
	at     time.Time
}

// PriceFeed is a fake pair of price sources in the Coinbase and Kraken shapes.
type PriceFeed struct {
	server *httptest.Server
	mu     sync.Mutex
	cb     sourceReply
	kr     sourceReply
	slow   time.Duration
}

func NewPriceFeed() *PriceFeed {
	p := &PriceFeed{}
	p.SetPrices("100000.00", time.Now())
	p.server = httptest.NewServer(http.HandlerFunc(p.handle))
	return p
}

func (p *PriceFeed) Close() { p.server.Close() }

func (p *PriceFeed) CoinbaseURL() string { return p.server.URL + "/coinbase" }
func (p *PriceFeed) KrakenURL() string   { return p.server.URL + "/kraken" }

// SetPrices makes both sources quote usd with the given time (in their Date
// headers). An empty usd is written as a string that is not a number.
func (p *PriceFeed) SetPrices(usd string, at time.Time) {
	cb, _ := json.Marshal(map[string]any{"data": map[string]any{"amount": usd, "base": "BTC", "currency": "USD"}})
	kr, _ := json.Marshal(map[string]any{
		"error": []any{},
		"result": map[string]any{
			"XXBTZUSD": map[string]any{"c": []string{usd, "0.1"}},
		},
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cb = sourceReply{status: http.StatusOK, body: string(cb), at: at}
	p.kr = sourceReply{status: http.StatusOK, body: string(kr), at: at}
}

func (p *PriceFeed) SetCoinbase(status int, body string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cb = sourceReply{status: status, body: body, at: at}
}

func (p *PriceFeed) SetKraken(status int, body string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.kr = sourceReply{status: status, body: body, at: at}
}

func (p *PriceFeed) SetSlow(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.slow = d
}

func (p *PriceFeed) handle(rw http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	slow := p.slow
	var reply sourceReply
	switch r.URL.Path {
	case "/coinbase":
		reply = p.cb
	case "/kraken":
		reply = p.kr
	default:
		p.mu.Unlock()
		http.NotFound(rw, r)
		return
	}
	p.mu.Unlock()
	if slow > 0 {
		time.Sleep(slow)
	}
	if !reply.at.IsZero() {
		rw.Header().Set("Date", reply.at.UTC().Format(http.TimeFormat))
	}
	if reply.status == 0 {
		reply.status = http.StatusOK
	}
	rw.Header().Set("Content-Type", "application/json")
	rw.WriteHeader(reply.status)
	_, _ = rw.Write([]byte(reply.body))
}
