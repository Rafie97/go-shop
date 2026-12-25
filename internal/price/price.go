// Package price fetches the USD price of bitcoin from two public sources,
// caches it for 60 seconds, and converts dollars to satoshis rounded up.
package price

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rafa/go-shop/internal/safehttp"
)

const (
	DefaultCoinbaseURL = "https://api.exchange.coinbase.com/products/BTC-USD/ticker"
	DefaultKrakenURL   = "https://api.kraken.com/0/public/Trades?pair=XBTUSD&count=1"

	CacheTime = 60 * time.Second
	MaxAge    = 10 * time.Minute
	MaxAhead  = 2 * time.Minute
	MaxDiff   = 0.02

	maxQuoteUnix = 253402300799 // 9999-12-31T23:59:59Z
)

var (
	ErrPriceUnavailable = errors.New("bitcoin price is unavailable")
	ErrPriceDisagree    = errors.New("bitcoin price sources disagree")
	ErrPriceStale       = errors.New("bitcoin price is too old")
	ErrInvalidPrice     = errors.New("invalid bitcoin price")
	ErrNegativeAmount   = errors.New("amount cannot be negative")
	ErrAmountTooLarge   = errors.New("sat amount is too large")
)

// Service fetches and caches the price.
type Service struct {
	http          *safehttp.Client
	coinbaseURL   string
	krakenURL     string
	now           func() time.Time
	mu            sync.Mutex
	cachedPrice   float64
	cachedAt      time.Time
	cachedQuoteAt time.Time
	hasCache      bool
}

func New(httpClient *safehttp.Client) *Service {
	return NewWithURLs(httpClient, DefaultCoinbaseURL, DefaultKrakenURL)
}

// NewWithURLs lets tests point at the fake price feed.
func NewWithURLs(httpClient *safehttp.Client, coinbaseURL, krakenURL string) *Service {
	return &Service{http: httpClient, coinbaseURL: coinbaseURL, krakenURL: krakenURL, now: time.Now}
}

type sourceResult struct {
	price float64
	at    time.Time
}

// USDPerBTC returns the cached price or fetches both sources. Both sources
// must answer with a positive number and a quote time no older than 10
// minutes and no more than 2 minutes in the future, and within 2% of each
// other; the newer quote's price is used. The cache expires at the older
// source quote time or after 60 seconds, whichever comes first.
func (s *Service) USDPerBTC(ctx context.Context) (float64, error) {
	now := s.now()
	s.mu.Lock()
	if s.hasCache && now.Sub(s.cachedAt) < CacheTime && now.Sub(s.cachedQuoteAt) <= MaxAge {
		price := s.cachedPrice
		s.mu.Unlock()
		return price, nil
	}
	s.mu.Unlock()

	var wg sync.WaitGroup
	results := make([]sourceResult, 2)
	errs := make([]error, 2)
	fetch := func(i int, sourceURL string) {
		defer wg.Done()
		results[i], errs[i] = s.fetchSource(ctx, sourceURL, i == 0)
	}
	wg.Add(2)
	go fetch(0, s.coinbaseURL)
	go fetch(1, s.krakenURL)
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return 0, err
		}
	}
	for _, r := range results {
		age := now.Sub(r.at)
		if age > MaxAge || age < -MaxAhead {
			return 0, ErrPriceStale
		}
	}
	low, high := results[0].price, results[1].price
	if low > high {
		low, high = high, low
	}
	if (high-low)/low > MaxDiff {
		return 0, ErrPriceDisagree
	}
	chosen := results[0]
	oldest := results[0].at
	if results[1].at.After(chosen.at) {
		chosen = results[1]
	}
	if results[1].at.Before(oldest) {
		oldest = results[1].at
	}
	s.mu.Lock()
	s.cachedPrice = chosen.price
	s.cachedAt = now
	s.cachedQuoteAt = oldest
	s.hasCache = true
	s.mu.Unlock()
	return chosen.price, nil
}

func (s *Service) fetchSource(ctx context.Context, rawURL string, coinbase bool) (sourceResult, error) {
	data, err := s.http.Get(ctx, rawURL)
	if err != nil {
		return sourceResult{}, err
	}
	var amount string
	var at time.Time
	if coinbase {
		var body struct {
			Price string `json:"price"`
			Time  string `json:"time"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			return sourceResult{}, ErrPriceUnavailable
		}
		at, err = parseCoinbaseTime(body.Time)
		if err != nil {
			return sourceResult{}, err
		}
		amount = body.Price
	} else {
		var body struct {
			Error  []string                   `json:"error"`
			Result map[string]json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(data, &body); err != nil || len(body.Error) > 0 {
			return sourceResult{}, ErrPriceUnavailable
		}
		var row []json.RawMessage
		for pair, raw := range body.Result {
			if pair == "last" {
				continue
			}
			var rows [][]json.RawMessage
			if err := json.Unmarshal(raw, &rows); err != nil || len(rows) == 0 {
				return sourceResult{}, ErrPriceUnavailable
			}
			row = rows[len(rows)-1]
		}
		if len(row) < 3 {
			return sourceResult{}, ErrPriceUnavailable
		}
		if err := json.Unmarshal(row[0], &amount); err != nil {
			return sourceResult{}, ErrPriceUnavailable
		}
		at, err = parseTradeTime(row[2])
		if err != nil {
			return sourceResult{}, err
		}
	}
	value, err := parsePrice(amount)
	if err != nil {
		return sourceResult{}, err
	}
	return sourceResult{price: value, at: at}, nil
}

func parseCoinbaseTime(raw string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil || t.Unix() <= 0 {
		return time.Time{}, ErrPriceUnavailable
	}
	return t.UTC(), nil
}

func parseTradeTime(raw json.RawMessage) (time.Time, error) {
	var secs float64
	if err := json.Unmarshal(raw, &secs); err != nil || secs <= 0 || secs > maxQuoteUnix {
		return time.Time{}, ErrPriceUnavailable
	}
	whole, frac := math.Modf(secs)
	nsec := int64(math.Round(frac * 1e9))
	if nsec >= int64(time.Second) {
		whole++
		nsec -= int64(time.Second)
	}
	return time.Unix(int64(whole), nsec).UTC(), nil
}

func parsePrice(raw string) (float64, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, ErrInvalidPrice
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0, ErrInvalidPrice
	}
	return v, nil
}

// SatsForCents converts whole US cents to satoshis at usdPerBTC, rounding up
// so the shop never asks for less than the dollar amount. It uses exact
// rational arithmetic so extreme prices stay correct.
func SatsForCents(usdCents int64, usdPerBTC float64) (int64, error) {
	if usdCents < 0 {
		return 0, ErrNegativeAmount
	}
	if usdCents == 0 {
		return 0, nil
	}
	if math.IsNaN(usdPerBTC) || math.IsInf(usdPerBTC, 0) || usdPerBTC <= 0 {
		return 0, ErrInvalidPrice
	}
	rate := new(big.Rat).SetFloat64(usdPerBTC)
	if rate == nil || rate.Sign() <= 0 {
		return 0, ErrInvalidPrice
	}
	// sats = cents * 1e6 / (USD per BTC)
	value := new(big.Rat).SetInt64(usdCents)
	value.Mul(value, new(big.Rat).SetInt64(1_000_000))
	value.Quo(value, rate)
	q := new(big.Int).Quo(value.Num(), value.Denom())
	rem := new(big.Int).Rem(value.Num(), value.Denom())
	if rem.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() {
		return 0, ErrAmountTooLarge
	}
	return q.Int64(), nil
}

// Sats converts usdCents to satoshis at the current price, rounded up.
func (s *Service) Sats(ctx context.Context, usdCents int64) (int64, error) {
	perBTC, err := s.USDPerBTC(ctx)
	if err != nil {
		return 0, err
	}
	return SatsForCents(usdCents, perBTC)
}
