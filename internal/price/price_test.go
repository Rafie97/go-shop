package price

import (
	"context"
	"errors"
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
	// After 60 seconds both sources are fetched again (their Date is 61s old,
	// still under the 10-minute limit).
	svc.now = func() time.Time { return base.Add(61 * time.Second) }
	if got, err := svc.USDPerBTC(ctx); err != nil || got != 200000 {
		t.Fatalf("refreshed price = %v, %v", got, err)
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
		feed.SetKraken(200, `{"error":[],"result":{"XXBTZUSD":{"c":["102001"]}}}`, base)
		if _, err := svc.USDPerBTC(ctx); !errors.Is(err, ErrPriceDisagree) {
			t.Fatalf("disagree err = %v", err)
		}
		feed.SetKraken(200, `{"error":[],"result":{"XXBTZUSD":{"c":["102000"]}}}`, base)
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
		feed.SetCoinbase(200, `{"data":{"amount":"100000"}}`, base)
		feed.SetKraken(200, `{"error":[],"result":{"XXBTZUSD":{"c":["101000"]}}}`, base.Add(time.Minute))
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
