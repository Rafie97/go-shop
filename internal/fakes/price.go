package fakes

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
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

// SetPrices makes both sources quote usd at the given time (in their Date
// headers and in the quote bodies). An empty usd is written as a string that
// is not a number.
func (p *PriceFeed) SetPrices(usd string, at time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cb = sourceReply{status: http.StatusOK, body: CoinbaseBody(usd, at), at: at}
	p.kr = sourceReply{status: http.StatusOK, body: KrakenBody(usd, at), at: at}
}

// CoinbaseBody is a Coinbase Exchange ticker reply quoting usd at at.
func CoinbaseBody(usd string, at time.Time) string {
	body, _ := json.Marshal(map[string]any{
		"price": usd,
		"time":  at.UTC().Format(time.RFC3339Nano),
	})
	return string(body)
}

// KrakenBody is a Kraken recent-trades reply with one trade quoting usd at at.
func KrakenBody(usd string, at time.Time) string {
	frac := ""
	if nsec := at.Nanosecond(); nsec != 0 {
		frac = "." + strings.TrimRight(fmt.Sprintf("%09d", nsec), "0")
	}
	stamp := strconv.FormatInt(at.Unix(), 10) + frac
	trade := []any{usd, "0.1", json.RawMessage(stamp), "s", "l", "", 123383534}
	body, _ := json.Marshal(map[string]any{
		"error": []any{},
		"result": map[string]any{
			"XXBTZUSD": []any{trade},
			"last":     stamp,
		},
	})
	return string(body)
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
