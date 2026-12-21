package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/fakes"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/lightning"
	"github.com/rafa/go-shop/internal/price"
	"github.com/rafa/go-shop/internal/safehttp"
	"github.com/rafa/go-shop/internal/services"
)

var paymentIDPattern = regexp.MustCompile(`payment_id=([0-9a-f-]{36})`)

type bitcoinFixture struct {
	h      *handlers.Handlers
	r      http.Handler
	pool   *pgxpool.Pool
	wallet *fakes.Wallet
	feed   *fakes.PriceFeed
}

func newBitcoinFixture(t *testing.T) *bitcoinFixture {
	t.Helper()
	h, r, pool := newPermRouter(t)
	wallet := fakes.NewWallet()
	t.Cleanup(wallet.Close)
	feed := fakes.NewPriceFeed()
	t.Cleanup(feed.Close)
	feed.SetPrices("100000.00", time.Now())
	hc := safehttp.ForTests()
	h.Services.Payments.Wallet = lightning.ForTests(hc)
	h.Services.Payments.Prices = price.NewWithURLs(hc, feed.CoinbaseURL(), feed.KrakenURL())
	return &bitcoinFixture{h: h, r: r, pool: pool, wallet: wallet, feed: feed}
}

// confirmed submits a sensitive owner action with a password code and a
// one-time recovery code.
func confirmed(form map[string]string, password, code string) map[string]string {
	if form == nil {
		form = map[string]string{}
	}
	form["reauth"] = "yes"
	form["confirm_password"] = password
	form["confirm_code"] = code
	return form
}

func postValues(r http.Handler, path string, form map[string]string, token string) *httptest.ResponseRecorder {
	values := url.Values{}
	for k, v := range form {
		values.Set(k, v)
	}
	return postForm(r, path, values, token)
}

// placeOrder stores an open order and returns its ID.
func placeOrder(t *testing.T, h *handlers.Handlers, amount float64) uuid.UUID {
	t.Helper()
	receipt := &services.Receipt{
		ID: uuid.New(), Amount: amount, Subtotal: amount, ItemCount: 1, CreatedAt: time.Now(),
	}
	placed, err := h.Services.Orders.Place(context.Background(), "guest", uuid.New(), receipt)
	if err != nil {
		t.Fatal(err)
	}
	return placed.ID
}

func receiptDetailForm(orderID uuid.UUID, orderNumber int64, amount float64) url.Values {
	created := time.Now().UTC().Format(time.RFC3339)
	payload := `{"id":"` + orderID.String() + `","order_number":` + itoa(orderNumber) +
		`,"amount":` + ftoa(amount) + `,"subtotal":` + ftoa(amount) + `,"tax":0,"item_count":1,"created_at":"` +
		created + `","lines":[]}`
	return url.Values{"receipt": {payload}}
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	return digits
}

func ftoa(f float64) string {
	whole := int64(f)
	return itoa(whole) + ".00"
}
