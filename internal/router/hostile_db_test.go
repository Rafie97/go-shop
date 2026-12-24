package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
)

const (
	hostileText = `<script>alert("h")</script>`
	hostileAttr = `"'><img src=x onerror=alert(1)>`
)

var rawHostile = []string{hostileText, hostileAttr, `<img src=x onerror=alert(1)>`}

func checkNoRawHostile(t *testing.T, label, body string) {
	t.Helper()
	for _, bad := range rawHostile {
		if strings.Contains(body, bad) {
			t.Errorf("%s echoed hostile text unescaped: %q", label, bad)
		}
	}
}

func sweepFormRequest(r http.Handler, method, path string, form url.Values, token, guestID string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "session", Value: token})
	}
	if guestID != "" {
		req.Header.Set("X-Guest-Id", guestID)
	}
	req.RemoteAddr = "192.168.1.50:4000"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// TestHostileTextIsEscapedEverywhere fills every text field a shopper or
// staff member can fill with script tags and quote characters, then opens
// every page and fails if any of it comes back unescaped.
func TestHostileTextIsEscapedEverywhere(t *testing.T) {
	h, _, strict, _ := newSweepRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)

	// Staff fill item, recipe, user and role forms with hostile text.
	rec := sweepFormRequest(strict, http.MethodPost, "/admin/inventory", url.Values{
		"name": {hostileText}, "barcode": {"b" + hostileAttr}, "category": {hostileAttr},
		"image_link": {"https://example.org/x.png"}, "price": {"2"}, "stock": {"1"},
	}, ownerToken, "")
	checkNoRawHostile(t, "item create", rec.Body.String())
	if rec.Code >= 400 {
		t.Fatalf("creating hostile item = %d", rec.Code)
	}
	items, err := h.Services.Items.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var itemID, recipeID uuid.UUID
	var barcode string
	for _, item := range items {
		if item.Name == hostileText {
			itemID = item.ID
			barcode = item.Barcode.String
		}
	}
	if itemID == uuid.Nil {
		t.Fatal("item with hostile name was not created")
	}

	rec = sweepFormRequest(strict, http.MethodPost, "/admin/recipes", url.Values{
		"name": {"R " + hostileText}, "feeds": {"2"}, "image_link": {"https://example.org/r.png"},
		"ingredients[]": {itemID.String()},
	}, ownerToken, "")
	checkNoRawHostile(t, "recipe create", rec.Body.String())
	recipes, err := h.Services.Recipes.GetAll(ctx)
	if err != nil || len(recipes) == 0 {
		t.Fatalf("recipes = %v err=%v", recipes, err)
	}
	recipeID = recipes[0].Recipe.ID

	rec = sweepFormRequest(strict, http.MethodPost, "/admin/users", url.Values{
		"username": {"user" + hostileAttr}, "name": {hostileText},
		"email": {hostileAttr + "@example.org"}, "password": {"password123"},
		"role_id": {auth.RoleManagerID.String()},
	}, ownerToken, "")
	checkNoRawHostile(t, "user create", rec.Body.String())

	rec = sweepFormRequest(strict, http.MethodPost, "/admin/roles", url.Values{
		"name": {"Role " + hostileText}, "permissions": {auth.PermOrders},
	}, ownerToken, "")
	checkNoRawHostile(t, "role create", rec.Body.String())

	// A shopper leaves a review.
	guestID := uuid.NewString()
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/item/"+itemID.String()+"/reviews", url.Values{
		"rating": {"5"}, "name": {hostileText}, "text": {hostileAttr},
	}, "", guestID)
	if rec.Code != http.StatusOK {
		t.Fatalf("review submit = %d", rec.Code)
	}
	checkNoRawHostile(t, "review submit", rec.Body.String())
	// Wishlist, cart and receipt fragments come from localStorage.
	wishlistJSON, err := json.Marshal([]map[string]any{{
		"id": uuid.NewString(), "name": hostileText, "items": []string{itemID.String()}, "item_count": 1,
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/partials/wishlists/render", "/partials/wishlists/picker"} {
		rec = sweepFormRequest(strict, http.MethodPost, path, url.Values{
			"lists": {string(wishlistJSON)}, "item_id": {itemID.String()},
		}, "", "")
		checkNoRawHostile(t, path, rec.Body.String())
	}
	detailJSON, err := json.Marshal(map[string]any{
		"id": uuid.NewString(), "name": hostileText, "items": []string{itemID.String()}, "item_count": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/wishlists/detail", url.Values{"list": {string(detailJSON)}}, "", "")
	checkNoRawHostile(t, "wishlist detail", rec.Body.String())

	cartState := `[{"item_id":"` + itemID.String() + `","quantity":1}]`
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/cart/render", url.Values{"state": {cartState}}, "", "")
	checkNoRawHostile(t, "cart render", rec.Body.String())

	receiptJSON, err := json.Marshal(map[string]any{
		"id": uuid.NewString(), "order_number": 7, "amount": 2.17, "subtotal": 2.0, "tax": 0.17,
		"item_count": 1, "created_at": "2026-01-01T00:00:00Z",
		"lines": []map[string]any{{
			"item_id": itemID.String(), "name": hostileText, "image_link": "https://example.org/x.png",
			"quantity": 1, "price_at_purchase": 2.0,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/receipts/render",
		url.Values{"receipts": {"[" + string(receiptJSON) + "]"}}, "", "")
	checkNoRawHostile(t, "receipts render", rec.Body.String())
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/receipts/detail",
		url.Values{"receipt": {string(receiptJSON)}}, "", "")
	checkNoRawHostile(t, "receipt detail", rec.Body.String())

	// Checkout stores the hostile item name in an order.
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/cart/checkout", url.Values{
		"state": {cartState}, "checkout_key": {uuid.NewString()},
	}, "", guestID)
	if rec.Code != http.StatusOK {
		t.Fatalf("checkout = %d %s", rec.Code, rec.Body.String())
	}
	checkNoRawHostile(t, "checkout", rec.Body.String())
	var receipt services.Receipt
	if err := json.Unmarshal(rec.Body.Bytes(), &receipt); err != nil {
		t.Fatal(err)
	}
	orderID := receipt.ID
	// Every page shows the hostile text escaped or not at all.
	pages := []struct{ path, token, guest string }{
		{"/", "", ""}, {"/scan", "", ""}, {"/promo", "", ""}, {"/promo/all", "", ""},
		{"/map", "", ""}, {"/cart", "", ""}, {"/account", "", ""},
		{"/account/wishlists", "", ""}, {"/account/receipts", "", ""},
		{"/item/" + itemID.String(), "", guestID}, {"/connect", "", ""},
		{"/admin", ownerToken, ""}, {"/admin/dashboard", ownerToken, ""},
		{"/admin/inventory", ownerToken, ""}, {"/admin/inventory/" + itemID.String(), ownerToken, ""},
		{"/admin/promos", ownerToken, ""}, {"/admin/map", ownerToken, ""},
		{"/admin/recipes", ownerToken, ""}, {"/admin/recipes/" + recipeID.String(), ownerToken, ""},
		{"/admin/preview", ownerToken, ""}, {"/admin/orders", ownerToken, ""},
		{"/admin/orders/" + orderID.String(), ownerToken, ""}, {"/admin/reviews", ownerToken, ""},
		{"/admin/users", ownerToken, ""}, {"/admin/roles", ownerToken, ""},
		{"/admin/activity", ownerToken, ""}, {"/admin/password", ownerToken, ""},
	}
	wantEscaped := map[string]bool{
		"/promo": true, "/item/" + itemID.String(): true,
		"/admin/inventory": true, "/admin/inventory/" + itemID.String(): true,
		"/admin/recipes": true, "/admin/recipes/" + recipeID.String(): true,
		"/admin/orders/" + orderID.String(): true, "/admin/reviews": true,
		"/admin/users": true, "/admin/roles": true,
	}
	for _, p := range pages {
		req := httptest.NewRequest(http.MethodGet, p.path, nil)
		if p.token != "" {
			req.AddCookie(&http.Cookie{Name: "session", Value: p.token})
		}
		if p.guest != "" {
			req.Header.Set("X-Guest-Id", p.guest)
		}
		req.RemoteAddr = "192.168.1.50:4000"
		rec := httptest.NewRecorder()
		strict.ServeHTTP(rec, req)
		if rec.Code >= 500 {
			t.Errorf("GET %s returned %d", p.path, rec.Code)
		}
		body := rec.Body.String()
		checkNoRawHostile(t, "GET "+p.path, body)
		if wantEscaped[p.path] && !strings.Contains(body, "&lt;script") {
			t.Errorf("GET %s does not show the escaped hostile text", p.path)
		}
	}

	// Fragments with hostile query input and the pending review.
	fragments := []struct{ path, guest string }{
		{"/partials/scan-result?barcode=" + url.QueryEscape(barcode), ""},
		{"/partials/scan-result?barcode=" + url.QueryEscape("no " + hostileText), ""},
		{"/partials/item/" + itemID.String() + "/reviews", guestID},
		{"/partials/item/" + itemID.String() + "/price-history", ""},
		{"/partials/map-legend-default", ""},
	}
	for _, f := range fragments {
		req := httptest.NewRequest(http.MethodGet, f.path, nil)
		if f.guest != "" {
			req.Header.Set("X-Guest-Id", f.guest)
		}
		req.RemoteAddr = "192.168.1.50:4000"
		rec := httptest.NewRecorder()
		strict.ServeHTTP(rec, req)
		if rec.Code >= 500 {
			t.Errorf("GET %s returned %d", f.path, rec.Code)
		}
		body := rec.Body.String()
		checkNoRawHostile(t, "GET "+f.path, body)
		if strings.HasPrefix(f.path, "/partials/item/") && strings.HasSuffix(f.path, "/reviews") && !strings.Contains(body, "&lt;script") {
			t.Errorf("GET %s does not show the escaped hostile review", f.path)
		}
	}
}
