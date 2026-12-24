// Package price fetches the USD price of bitcoin from two public sources,
// caches it for 60 seconds, and converts dollars to satoshis rounded up.
package price

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rafa/go-shop/internal/safehttp"
)

const (
	DefaultCoinbaseURL = "https://api.coinbase.com/v2/prices/BTC-USD/spot"
	DefaultKrakenURL   = "https://api.kraken.com/0/public/Ticker?pair=XBTUSD"

	CacheTime = 60 * time.Second
	MaxAge    = 10 * time.Minute
	MaxDiff   = 0.02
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
	http        *safehttp.Client
	coinbaseURL string
	krakenURL   string
	now         func() time.Time
	mu          sync.Mutex
	cachedPrice float64
	cachedAt    time.Time
	hasCache    bool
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
// must answer with a positive number no older than 10 minutes and within 2%
// of each other; the newer one is used.
func (s *Service) USDPerBTC(ctx context.Context) (float64, error) {
	now := s.now()
	s.mu.Lock()
	if s.hasCache && now.Sub(s.cachedAt) < CacheTime {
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
		if r.at.Before(now.Add(-MaxAge)) {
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
	if results[1].at.After(chosen.at) {
		chosen = results[1]
	}
	s.mu.Lock()
	s.cachedPrice = chosen.price
	s.cachedAt = now
	s.hasCache = true
	s.mu.Unlock()
	return chosen.price, nil
}

func (s *Service) fetchSource(ctx context.Context, rawURL string, coinbase bool) (sourceResult, error) {
	data, header, err := s.http.GetWithHeader(ctx, rawURL)
	if err != nil {
		return sourceResult{}, err
	}
	at := s.now()
	if rawDate := header.Get("Date"); rawDate != "" {
		if parsed, err := http.ParseTime(rawDate); err == nil {
			at = parsed
		}
	}
	var amount string
	if coinbase {
		var body struct {
			Data struct {
				Amount string `json:"amount"`
			} `json:"data"`
		}
		if err := json.Unmarshal(data, &body); err != nil {
			return sourceResult{}, ErrPriceUnavailable
		}
		amount = body.Data.Amount
	} else {
		var body struct {
			Error  []string `json:"error"`
			Result map[string]struct {
				Close []string `json:"c"`
			} `json:"result"`
		}
		if err := json.Unmarshal(data, &body); err != nil || len(body.Error) > 0 {
			return sourceResult{}, ErrPriceUnavailable
		}
		for _, ticker := range body.Result {
			if len(ticker.Close) > 0 {
				amount = ticker.Close[0]
				break
			}
		}
	}
	value, err := parsePrice(amount)
	if err != nil {
		return sourceResult{}, err
	}
	return sourceResult{price: value, at: at}, nil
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
