package price

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/safehttp"
)

func TestSatsForCents(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cents int64
		price float64
		want  int64
		ok    bool
	}{
		{"dollar at 100k", 100, 100000, 1000, true},
		{"cent at 100k", 1, 100000, 10, true},
		{"zero cents", 0, 100000, 0, true},
		{"rounds up", 1, 30000, 34, true},
		{"rounds up larger", 1000, 123456, 8101, true},
		{"tiny cent", 1, 300000000, 1, true},
		{"extreme low price", 1, 0.01, 100_000_000, true},
		{"extreme high price", 1, 1e12, 1, true},
		{"million dollars", 100_000_000, 100000, 1_000_000_000, true},
		{"negative cents", -1, 100000, 0, false},
		{"zero price", 100, 0, 0, false},
		{"negative price", 100, -5, 0, false},
		{"NaN price", 100, math.NaN(), 0, false},
		{"Infinite price", 100, math.Inf(1), 0, false},
		{"overflow", 1, 1e-13, 0, false},
	} {
		got, err := SatsForCents(tc.cents, tc.price)
		if (err == nil) != tc.ok || (tc.ok && got != tc.want) {
			t.Errorf("%s: SatsForCents(%d, %v) = %d, %v; want %d ok=%v", tc.name, tc.cents, tc.price, got, err, tc.want, tc.ok)
		}
	}
}

func TestPriceServiceFakeFeedAndCache(t *testing.T) {
	feed := fakes.NewPriceFeed()
	defer feed.Close()
	svc := NewWithURLs(safehttp.ForTests(), feed.CoinbaseURL(), feed.KrakenURL())
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return base }
	feed.SetPrices("100000.00", base)
	ctx := context.Background()

	got, err := svc.USDPerBTC(ctx)
	if err != nil || got != 100000 {
		t.Fatalf("USDPerBTC = %v, %v", got, err)
	}
	sats, err := svc.Sats(ctx, 150)
	if err != nil || sats != 1500 {
		t.Fatalf("Sats(150) = %d, %v; want 1500", sats, err)
	}

	// Within 60 seconds the cached price is used even if the sources changed.
	feed.SetPrices("200000.00", base)
	if got, err := svc.USDPerBTC(ctx); err != nil || got != 100000 {
		t.Fatalf("cached price = %v, %v", got, err)
	}
	// After 60 seconds both sources are fetched again (their quotes are 61s
	// old, still under the 10-minute limit).
	svc.now = func() time.Time { return base.Add(61 * time.Second) }
	feed.SetPrices("200000.00", base.Add(61*time.Second))
	if got, err := svc.USDPerBTC(ctx); err != nil || got != 200000 {
		t.Fatalf("refreshed price = %v, %v", got, err)
	}
}

func TestPriceServiceRefetchesCachedQuotePastMaxAge(t *testing.T) {
	feed, svc := newFakeService(t, time.Time{})
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return base }
	old := base.Add(-(MaxAge - 30*time.Second))
	feed.SetCoinbase(200, fakes.CoinbaseBody("100000", old), base)
	feed.SetKraken(200, fakes.KrakenBody("100000", old), base)
	ctx := context.Background()

	if got, err := svc.USDPerBTC(ctx); err != nil || got != 100000 {
		t.Fatalf("first price = %v, %v", got, err)
	}
	// 31 seconds later the 60 s cache still holds, but the quote itself has
	// passed MaxAge, so both sources must be fetched again.
	svc.now = func() time.Time { return base.Add(31 * time.Second) }
	feed.SetCoinbase(200, fakes.CoinbaseBody("200000", base.Add(31*time.Second)), base.Add(31*time.Second))
	feed.SetKraken(200, fakes.KrakenBody("200000", base.Add(31*time.Second)), base.Add(31*time.Second))
	if got, err := svc.USDPerBTC(ctx); err != nil || got != 200000 {
		t.Fatalf("refetched price = %v, %v", got, err)
	}
}

func TestPriceServiceCacheExpiresAtOlderQuoteTime(t *testing.T) {
	feed, svc := newFakeService(t, time.Time{})
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc.now = func() time.Time { return base }
	old := base.Add(-(MaxAge - 30*time.Second))
	feed.SetCoinbase(200, fakes.CoinbaseBody("100000", old), old)
	feed.SetKraken(200, fakes.KrakenBody("100500", base), base)
	ctx := context.Background()

	got, err := svc.USDPerBTC(ctx)
	if err != nil || got != 100500 {
		t.Fatalf("first price = %v, %v; want the newer quote 100500", got, err)
	}
	// 31 seconds later the newer quote and the 60 s cache are still valid, but
	// the older provider quote has passed MaxAge, so both sources are fetched.
	svc.now = func() time.Time { return base.Add(31 * time.Second) }
	feed.SetCoinbase(200, fakes.CoinbaseBody("200000", base.Add(31*time.Second)), base.Add(31*time.Second))
	feed.SetKraken(200, fakes.KrakenBody("200000", base.Add(31*time.Second)), base.Add(31*time.Second))
	got, err = svc.USDPerBTC(ctx)
	if err != nil || got != 200000 {
		t.Fatalf("refetched price = %v, %v; want 200000 after the older quote expired", got, err)
	}
}

func newFakeService(t *testing.T, base time.Time) (*fakes.PriceFeed, *Service) {
	t.Helper()
	feed := fakes.NewPriceFeed()
	t.Cleanup(feed.Close)
	svc := NewWithURLs(safehttp.ForTests(), feed.CoinbaseURL(), feed.KrakenURL())
	svc.now = func() time.Time { return base }
	return feed, svc
}

func TestPriceServiceRefusals(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	t.Run("source down", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base)
		feed.SetCoinbase(503, "down", base)
		if _, err := svc.USDPerBTC(ctx); err == nil {
			t.Fatal("source down gave a quote")
		}
	})
	t.Run("bad JSON", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetCoinbase(200, "garbage", base)
		if _, err := svc.USDPerBTC(ctx); !errors.Is(err, ErrPriceUnavailable) {
			t.Fatalf("bad JSON err = %v", err)
		}
	})
	t.Run("kraken error", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetKraken(200, `{"error":["bad"],"result":{}}`, base)
		if _, err := svc.USDPerBTC(ctx); !errors.Is(err, ErrPriceUnavailable) {
			t.Fatalf("kraken error err = %v", err)
		}
	})
	t.Run("sources disagree", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base)
		feed.SetKraken(200, fakes.KrakenBody("102001", base), base)
		if _, err := svc.USDPerBTC(ctx); !errors.Is(err, ErrPriceDisagree) {
			t.Fatalf("disagree err = %v", err)
		}
		feed.SetKraken(200, fakes.KrakenBody("102000", base), base)
		if _, err := svc.USDPerBTC(ctx); err != nil {
			t.Fatalf("2%% difference should be allowed: %v", err)
		}
	})
	t.Run("stale source", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base.Add(-11*time.Minute))
		if _, err := svc.USDPerBTC(ctx); !errors.Is(err, ErrPriceStale) {
			t.Fatalf("stale err = %v", err)
		}
	})
	t.Run("invalid prices", func(t *testing.T) {
		for _, raw := range []string{"0", "-5", "NaN", "not-a-number", ""} {
			feed, svc := newFakeService(t, base)
			feed.SetPrices(raw, base)
			if _, err := svc.USDPerBTC(ctx); !errors.Is(err, ErrInvalidPrice) {
				t.Errorf("price %q err = %v, want ErrInvalidPrice", raw, err)
			}
		}
	})
	t.Run("newest source chosen", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetCoinbase(200, fakes.CoinbaseBody("100000", base), base)
		feed.SetKraken(200, fakes.KrakenBody("101000", base.Add(time.Minute)), base.Add(time.Minute))
		if got, err := svc.USDPerBTC(ctx); err != nil || got != 101000 {
			t.Fatalf("newest price = %v, %v", got, err)
		}
	})
	t.Run("no stale fallback when refresh fails", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base)
		if _, err := svc.USDPerBTC(ctx); err != nil {
			t.Fatal(err)
		}
		feed.SetCoinbase(503, "down", base.Add(time.Minute))
		svc.now = func() time.Time { return base.Add(61 * time.Second) }
		if _, err := svc.USDPerBTC(ctx); err == nil {
			t.Fatal("stale cache was used when a source was down")
		}
	})
}

func formatUnix(t time.Time) string {
	return fmt.Sprintf("%d.%09d", t.Unix(), t.Nanosecond())
}

func TestPriceServiceQuoteFreshness(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	freshCB := fakes.CoinbaseBody("100000", base)
	freshKR := fakes.KrakenBody("100000", base)

	for _, tc := range []struct {
		name    string
		cb      string
		kr      string
		wantErr error
	}{
		{
			"coinbase stale quote with fresh header",
			fakes.CoinbaseBody("100000", base.Add(-11*time.Minute)),
			freshKR,
			ErrPriceStale,
		},
		{
			"kraken stale quote with fresh header",
			freshCB,
			fakes.KrakenBody("100000", base.Add(-11*time.Minute)),
			ErrPriceStale,
		},
		{
			"coinbase missing time",
			`{"price":"100000"}`,
			freshKR,
			ErrPriceUnavailable,
		},
		{
			"coinbase bad time",
			`{"price":"100000","time":"not-a-time"}`,
			freshKR,
			ErrPriceUnavailable,
		},
		{
			"coinbase zero time",
			`{"price":"100000","time":"0001-01-01T00:00:00Z"}`,
			freshKR,
			ErrPriceUnavailable,
		},
		{
			"coinbase epoch time",
			`{"price":"100000","time":"1970-01-01T00:00:00Z"}`,
			freshKR,
			ErrPriceUnavailable,
		},
		{
			"coinbase 3 minutes ahead",
			fakes.CoinbaseBody("100000", base.Add(3*time.Minute)),
			freshKR,
			ErrPriceStale,
		},
		{
			"kraken missing row",
			freshCB,
			`{"error":[],"result":{"XXBTZUSD":[]}}`,
			ErrPriceUnavailable,
		},
		{
			"kraken short row",
			freshCB,
			`{"error":[],"result":{"XXBTZUSD":[["100000","0.1"]]}}`,
			ErrPriceUnavailable,
		},
		{
			"kraken bad time",
			freshCB,
			`{"error":[],"result":{"XXBTZUSD":[["100000","0.1","not-a-time","s","l","",1]]}}`,
			ErrPriceUnavailable,
		},
		{
			"kraken non-finite time",
			freshCB,
			`{"error":[],"result":{"XXBTZUSD":[["100000","0.1",NaN,"s","l","",1]]}}`,
			ErrPriceUnavailable,
		},
		{
			"kraken out of range time",
			freshCB,
			`{"error":[],"result":{"XXBTZUSD":[["100000","0.1",1e300,"s","l","",1]]}}`,
			ErrPriceUnavailable,
		},
		{
			"kraken zero time",
			freshCB,
			`{"error":[],"result":{"XXBTZUSD":[["100000","0.1",0,"s","l","",1]]}}`,
			ErrPriceUnavailable,
		},
		{
			"kraken non-string price",
			freshCB,
			`{"error":[],"result":{"XXBTZUSD":[[100000,"0.1",` + `1796000000` + `,"s","l","",1]]}}`,
			ErrPriceUnavailable,
		},
		{
			"kraken 3 minutes ahead",
			freshCB,
			fakes.KrakenBody("100000", base.Add(3*time.Minute)),
			ErrPriceStale,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			feed, svc := newFakeService(t, base)
			feed.SetCoinbase(200, tc.cb, base)
			feed.SetKraken(200, tc.kr, base)
			_, err := svc.USDPerBTC(ctx)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
		})
	}

	t.Run("kraken uses last trade row", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		body := `{"error":[],"result":{"XXBTZUSD":[["100000","0.1",` +
			formatUnix(base.Add(-20*time.Minute)) + `,"s","l","",1],["101000","0.1",` +
			formatUnix(base) + `,"s","l","",2]],"last":"1"}}`
		feed.SetCoinbase(200, fakes.CoinbaseBody("100000", base.Add(-time.Minute)), base)
		feed.SetKraken(200, body, base)
		if got, err := svc.USDPerBTC(ctx); err != nil || got != 101000 {
			t.Fatalf("last trade price = %v, %v", got, err)
		}
	})
	t.Run("1 minute ahead accepted", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base.Add(time.Minute))
		if got, err := svc.USDPerBTC(ctx); err != nil || got != 100000 {
			t.Fatalf("price = %v, %v", got, err)
		}
	})
	t.Run("exact MaxAge accepted", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base.Add(-MaxAge))
		if got, err := svc.USDPerBTC(ctx); err != nil || got != 100000 {
			t.Fatalf("price = %v, %v", got, err)
		}
	})
	t.Run("one second past MaxAge refused", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base.Add(-MaxAge-time.Second))
		if _, err := svc.USDPerBTC(ctx); !errors.Is(err, ErrPriceStale) {
			t.Fatalf("err = %v, want ErrPriceStale", err)
		}
	})
	t.Run("2 minutes ahead accepted", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base.Add(2*time.Minute))
		if got, err := svc.USDPerBTC(ctx); err != nil || got != 100000 {
			t.Fatalf("price = %v, %v", got, err)
		}
	})
	t.Run("more than 2 minutes ahead refused", func(t *testing.T) {
		feed, svc := newFakeService(t, base)
		feed.SetPrices("100000", base.Add(2*time.Minute+time.Second))
		if _, err := svc.USDPerBTC(ctx); !errors.Is(err, ErrPriceStale) {
			t.Fatalf("err = %v, want ErrPriceStale", err)
		}
	})
}
