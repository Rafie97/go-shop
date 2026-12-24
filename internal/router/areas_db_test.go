package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/services"
)

func TestStoreMapAndMapSearch(t *testing.T) {
	h, _, strict, _ := newSweepRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)

	item, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Green Apples", Barcode: "9001", Price: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.Services.StoreMap.SaveMap(ctx, services.SaveMapInput{
		StoreID: "main", Width: 5, Height: 5,
		Walls:  []services.Coordinate{{X: 0, Y: 0}},
		Aisles: []services.AisleInput{{X: 1, Y: 1, ItemIDs: []uuid.UUID{item.ID}}},
	}); err != nil {
		t.Fatal(err)
	}
	mapData, err := h.Services.StoreMap.GetMap(ctx, "main")
	if err != nil || mapData.StoreMap == nil {
		t.Fatalf("map = %+v err=%v", mapData, err)
	}
	mapID := mapData.StoreMap.ID.String()

	rec := sweepRequest(strict, http.MethodGet, "/map", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `data-cols="5"`) || !strings.Contains(rec.Body.String(), "map-search") {
		t.Fatalf("GET /map = %d", rec.Code)
	}

	rec = sweepRequest(strict, http.MethodGet, "/admin/map", nil, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "map-editor") {
		t.Fatalf("GET /admin/map = %d", rec.Code)
	}

	rec = sweepRequest(strict, http.MethodGet, "/partials/map-legend?x=1&y=1&map_id="+mapID, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Green Apples") {
		t.Fatalf("aisle legend = %d body=%q", rec.Code, rec.Body.String())
	}
	rec = sweepRequest(strict, http.MethodGet, "/partials/map-legend?x=0&y=0&map_id="+mapID, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "No products in this aisle") {
		t.Fatalf("empty aisle legend = %d", rec.Code)
	}

	rec = sweepRequest(strict, http.MethodGet, "/partials/map-search?q=App&map_id="+mapID, nil, "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Green Apples") || !strings.Contains(body, `data-highlight="1,1"`) {
		t.Fatalf("map search = %d body=%q", rec.Code, body)
	}
	rec = sweepRequest(strict, http.MethodGet, "/partials/map-search?q=zzz&map_id="+mapID, nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "No products match") {
		t.Fatalf("map search no match = %d", rec.Code)
	}
	if rec := sweepRequest(strict, http.MethodGet, "/partials/map-search?q=App&map_id=bad", nil, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("map search bad id = %d, want 400", rec.Code)
	}
}

func TestScanItemSearchAndPromos(t *testing.T) {
	h, _, strict, _ := newSweepRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)

	apples, err := h.Services.Items.Create(ctx, services.CreateItemInput{
		Name: "Green Apples", Barcode: "9001", Price: 2, Promo: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Services.Recipes.Create(ctx, services.CreateRecipeInput{
		Name: "Apple Pie", Feeds: 2, Ingredients: []uuid.UUID{apples.ID},
	}); err != nil {
		t.Fatal(err)
	}

	rec := sweepRequest(strict, http.MethodGet, "/partials/scan-result?barcode=9001", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Green Apples") || !strings.Contains(rec.Body.String(), "Add to Cart") {
		t.Fatalf("scan result = %d body=%q", rec.Code, rec.Body.String())
	}
	rec = sweepRequest(strict, http.MethodGet, "/partials/scan-result?barcode="+url.QueryEscape("no<x>"), nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Item not found") || !strings.Contains(rec.Body.String(), "no&lt;x&gt;") {
		t.Fatalf("scan miss = %d body=%q", rec.Code, rec.Body.String())
	}

	rec = sweepRequest(strict, http.MethodGet, "/admin/inventory/search?search=Green", nil, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Green Apples") {
		t.Fatalf("inventory search = %d", rec.Code)
	}
	rec = sweepRequest(strict, http.MethodGet, "/admin/recipes/search-items?q=Green", nil, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Green Apples") {
		t.Fatalf("recipe item search = %d", rec.Code)
	}

	rec = sweepRequest(strict, http.MethodGet, "/promo", nil, "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Apple Pie") || !strings.Contains(body, "Green Apples") {
		t.Fatalf("GET /promo = %d", rec.Code)
	}
	rec = sweepRequest(strict, http.MethodGet, "/promo/all", nil, "")
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Green Apples") || strings.Contains(body, "Apple Pie") {
		t.Fatalf("GET /promo/all = %d", rec.Code)
	}

	rec = sweepRequest(strict, http.MethodPatch, "/admin/promos/"+apples.ID.String(), nil, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("promo toggle off = %d", rec.Code)
	}
	if toggled, err := h.Services.Items.GetByID(ctx, apples.ID); err != nil || toggled.Promo {
		t.Fatalf("promo after toggle = %+v err=%v, want false", toggled, err)
	}
	rec = sweepRequest(strict, http.MethodGet, "/admin/promos?filter=regular", nil, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Green Apples") {
		t.Fatalf("regular promos list = %d", rec.Code)
	}
	rec = sweepRequest(strict, http.MethodGet, "/admin/promos?filter=on_sale", nil, ownerToken)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "Green Apples") {
		t.Fatalf("on-sale promos list = %d", rec.Code)
	}
}

func TestAccountReceiptWishlistAndConnectPages(t *testing.T) {
	h, _, strict, _ := newSweepRouter(t)
	ctx := context.Background()
	seedOwner(t, h)

	item, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Green Apples", Barcode: "9002", Price: 2})
	if err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"/account", "/account/receipts", "/account/wishlists"} {
		rec := sweepRequest(strict, http.MethodGet, path, nil, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
	}

	receiptJSON, err := json.Marshal(map[string]any{
		"id": uuid.NewString(), "order_number": 7, "amount": 2.17, "subtotal": 2.0, "tax": 0.17,
		"item_count": 1, "created_at": "2026-01-01T00:00:00Z",
		"lines": []map[string]any{{
			"item_id": item.ID.String(), "name": "Green Apples", "image_link": "",
			"quantity": 1, "price_at_purchase": 2.0,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := sweepFormRequest(strict, http.MethodPost, "/partials/receipts/render",
		url.Values{"receipts": {"[" + string(receiptJSON) + "]"}}, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "#7") || !strings.Contains(rec.Body.String(), "$2.17") {
		t.Fatalf("receipts render = %d", rec.Code)
	}
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/receipts/detail",
		url.Values{"receipt": {string(receiptJSON)}}, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Order #7") || !strings.Contains(rec.Body.String(), "Not paid, pay at the till") {
		t.Fatalf("receipt detail = %d", rec.Code)
	}
	if rec := sweepFormRequest(strict, http.MethodPost, "/partials/receipts/render", url.Values{"receipts": {"{bad"}}, "", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("receipts render invalid = %d, want 400", rec.Code)
	}
	if rec := sweepFormRequest(strict, http.MethodPost, "/partials/receipts/detail", url.Values{"receipt": {"{bad"}}, "", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("receipt detail invalid = %d, want 400", rec.Code)
	}

	wishlistJSON, err := json.Marshal([]map[string]any{{
		"id": uuid.NewString(), "name": "Weekly shop", "items": []string{item.ID.String()}, "item_count": 2,
	}})
	if err != nil {
		t.Fatal(err)
	}
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/wishlists/render", url.Values{"lists": {string(wishlistJSON)}}, "", "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Weekly shop") || !strings.Contains(body, "2 items") {
		t.Fatalf("wishlists render = %d body=%q", rec.Code, body)
	}
	detailJSON, err := json.Marshal(map[string]any{
		"id": uuid.NewString(), "name": "Weekly shop", "items": []string{item.ID.String()}, "item_count": 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/wishlists/detail", url.Values{"list": {string(detailJSON)}}, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Weekly shop") || !strings.Contains(rec.Body.String(), "Green Apples") {
		t.Fatalf("wishlist detail = %d", rec.Code)
	}
	if rec := sweepFormRequest(strict, http.MethodPost, "/partials/wishlists/detail", url.Values{"list": {"{bad"}}, "", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("wishlist detail invalid = %d, want 400", rec.Code)
	}
	rec = sweepFormRequest(strict, http.MethodPost, "/partials/wishlists/picker",
		url.Values{"item_id": {item.ID.String()}, "lists": {string(wishlistJSON)}}, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Weekly shop") {
		t.Fatalf("wishlist picker = %d", rec.Code)
	}

	rec = sweepRequest(strict, http.MethodGet, "/connect", nil, "")
	body = rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "data:image/png;base64,") || !strings.Contains(body, "http://example.com") {
		t.Fatalf("GET /connect = %d", rec.Code)
	}
}

func TestJSONAPIAndPriceHistory(t *testing.T) {
	h, _, strict, _ := newSweepRouter(t)
	ctx := context.Background()
	seedOwner(t, h)

	rec := sweepRequest(strict, http.MethodGet, "/api/health", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), `"status":"ok"`) {
		t.Fatalf("GET /api/health = %d %q", rec.Code, rec.Body.String())
	}
	rec = sweepRequest(strict, http.MethodGet, "/api/setup/status", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"setup_complete":true`) {
		t.Fatalf("GET /api/setup/status = %d %q", rec.Code, rec.Body.String())
	}

	item, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Green Apples", Barcode: "9003", Price: 2})
	if err != nil {
		t.Fatal(err)
	}
	rec = sweepRequest(strict, http.MethodGet, "/api/items/barcode/9003", nil, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Green Apples") {
		t.Fatalf("GET /api/items/barcode = %d", rec.Code)
	}
	rec = sweepRequest(strict, http.MethodGet, "/api/items/barcode/nope", nil, "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "Item not found") {
		t.Fatalf("GET /api/items/barcode miss = %d", rec.Code)
	}

	price := 3.0
	if _, err := h.Services.Items.Update(ctx, item.ID, services.UpdateItemInput{Price: &price}); err != nil {
		t.Fatal(err)
	}
	price = 2.5
	if _, err := h.Services.Items.Update(ctx, item.ID, services.UpdateItemInput{Price: &price}); err != nil {
		t.Fatal(err)
	}
	rec = sweepRequest(strict, http.MethodGet, "/partials/item/"+item.ID.String()+"/price-history", nil, "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "<polyline") || !strings.Contains(body, "Low: $2.00") || !strings.Contains(body, "High: $3.00") || !strings.Contains(body, "Current: $2.50") {
		t.Fatalf("price history = %d body=%q", rec.Code, body)
	}
	if rec := sweepRequest(strict, http.MethodGet, "/partials/item/bad/price-history", nil, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("price history bad id = %d, want 400", rec.Code)
	}
}

