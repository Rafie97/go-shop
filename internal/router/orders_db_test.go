package router_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/services"
)

func TestCheckoutStoresOrderAndStaffCloseIt(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()
	admin := adminSession(t, h)
	none := &http.Cookie{Name: "unused", Value: "x"}

	item, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Beans <b>", Price: 2})
	if err != nil {
		t.Fatal(err)
	}

	// A real browser holds the guest cookie from its first page view.
	page := httptest.NewRecorder()
	r.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/cart", nil))
	guest := none
	for _, c := range page.Result().Cookies() {
		if c.Name == "goshop_guest" {
			guest = c
		}
	}
	if guest == none {
		t.Fatal("no guest cookie from /cart")
	}

	key := uuid.NewString()
	// Prices and names sent by the phone must be ignored.
	state := fmt.Sprintf(`[{"item_id":%q,"quantity":2,"price":0.01,"name":"Free"}]`, item.ID)
	checkout := func(key string) *httptest.ResponseRecorder {
		return sendForm(r, http.MethodPost, "/partials/cart/checkout", url.Values{"state": {state}, "checkout_key": {key}}, guest)
	}

	if rec := checkout("not-a-uuid"); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad key status = %d", rec.Code)
	}

	var first, again services.Receipt
	rec := checkout(key)
	if rec.Code != http.StatusOK {
		t.Fatalf("checkout status = %d: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	if first.Subtotal != 4 || first.Amount != 4.33 || first.OrderNumber == 0 || first.Lines[0].Name != "Beans <b>" {
		t.Fatalf("receipt = %+v", first)
	}

	// The retry gets the same order even though the item is gone by now.
	if err := h.Services.Items.Delete(ctx, item.ID); err != nil {
		t.Fatal(err)
	}
	rec = checkout(key)
	if err := json.Unmarshal(rec.Body.Bytes(), &again); err != nil || again.ID != first.ID || again.OrderNumber != first.OrderNumber {
		t.Fatalf("retry = %d %+v err %v, want order %s", rec.Code, again, err, first.ID)
	}

	order, err := h.Services.Orders.Get(ctx, first.ID)
	if err != nil || order.GuestID == "" {
		t.Fatalf("order = %+v err %v, want a guest ID", order, err)
	}

	// The phone renders its own copy with the order number and unpaid note.
	raw, _ := json.Marshal(first)
	rec = sendForm(r, http.MethodPost, "/partials/receipts/detail", url.Values{"receipt": {string(raw)}}, guest)
	if !strings.Contains(rec.Body.String(), fmt.Sprintf("Order #%d", first.OrderNumber)) || !strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("receipt page = %s", rec.Body)
	}

	path := "/admin/orders/" + first.ID.String()
	get := func(path string, cookie *http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	// Shoppers see neither page and cannot close orders.
	for _, p := range []string{"/admin/orders", path} {
		if rec := get(p, guest); rec.Code == http.StatusOK || strings.Contains(rec.Body.String(), "Beans") {
			t.Fatalf("shopper got %d from %s", rec.Code, p)
		}
	}
	sendForm(r, http.MethodPost, path+"/done", nil, guest)
	if order, _ := h.Services.Orders.Get(ctx, first.ID); order.Status != services.OrderOpen {
		t.Fatalf("a shopper closed the order: %s", order.Status)
	}

	// Managers can use both pages.
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ownerID uuid.UUID
	for _, u := range users {
		if u.IsOwner {
			ownerID = u.ID
		}
	}
	manager, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{Username: "mia", Password: "password123", Name: "Mia", RoleID: auth.RoleManagerID})
	if err != nil {
		t.Fatal(err)
	}
	sess, err := h.Auth.Sessions.Create(ctx, manager.ID)
	if err != nil {
		t.Fatal(err)
	}
	managerCookie := &http.Cookie{Name: "session", Value: sess.Token}
	list := get("/admin/orders", managerCookie)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), path) || !strings.Contains(list.Body.String(), "OPEN") {
		t.Fatalf("list = %d %s", list.Code, list.Body)
	}
	detail := get(path, managerCookie)
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "Beans &lt;b&gt;") || !strings.Contains(detail.Body.String(), "$4.33") {
		t.Fatalf("detail = %d %s", detail.Code, detail.Body)
	}

	if rec := sendForm(r, http.MethodPost, path+"/done", nil, managerCookie); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
		t.Fatalf("done = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	// Someone else's late click changes nothing and says so.
	rec = sendForm(r, http.MethodPost, path+"/cancel", nil, admin)
	if rec.Code != http.StatusSeeOther || !strings.HasSuffix(rec.Header().Get("Location"), "?msg=closed") {
		t.Fatalf("late cancel = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if body := get(rec.Header().Get("Location"), admin).Body.String(); !strings.Contains(body, "already closed") || !strings.Contains(body, "DONE") || strings.Contains(body, "Mark done") {
		t.Fatalf("closed order page = %s", body)
	}

	for _, p := range []string{"/admin/orders/nope", "/admin/orders/" + uuid.NewString()} {
		if rec := get(p, admin); rec.Code != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", p, rec.Code)
		}
	}
	for _, q := range []string{"?page=99", "?page=-1", "?page=9223372036854775807"} {
		if rec := get("/admin/orders"+q, admin); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), path) {
			t.Fatalf("orders%s = %d", q, rec.Code)
		}
	}
}

func TestCheckoutIsRateLimitedPerIP(t *testing.T) {
	h, r := newTestRouterWith(t, func(cfg *config.Config) { cfg.RateLimits.OrderPerIP = 2 })
	adminSession(t, h)
	none := &http.Cookie{Name: "unused", Value: "x"}
	var codes []int
	for i := 0; i < 3; i++ {
		codes = append(codes, sendForm(r, http.MethodPost, "/partials/cart/checkout", url.Values{"state": {"[]"}, "checkout_key": {uuid.NewString()}}, none).Code)
	}
	if codes[0] != http.StatusBadRequest || codes[1] != http.StatusBadRequest || codes[2] != http.StatusTooManyRequests {
		t.Fatalf("codes = %v, want 400 400 429", codes)
	}
}
