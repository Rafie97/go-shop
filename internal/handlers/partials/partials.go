package partials

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/internal/reqinfo"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/pages"
)

// Limits for the JSON state the browser sends from localStorage. They keep a
// malformed or hostile request from turning into unbounded work.
const (
	maxCartLines       = 200
	maxCartQuantity    = 999
	maxWishlists       = 100
	maxWishlistItems   = 500
	maxReceipts        = 100
	maxReceiptLines    = 500
	maxReviewNameLen   = 100
	maxWishlistNameLen = 100
)

type Handler struct {
	Services *services.Services
	Auth     *auth.Auth
	Config   *config.Config
}

func New(svc *services.Services, authHandler *auth.Auth, cfg *config.Config) *Handler {
	return &Handler{
		Services: svc,
		Auth:     authHandler,
		Config:   cfg,
	}
}

func (h *Handler) ScanResult(w http.ResponseWriter, r *http.Request) {
	barcode := r.URL.Query().Get("barcode")
	if barcode == "" {
		pages.ScanHint().Render(r.Context(), w)
		return
	}

	item, err := h.Services.Items.GetByBarcode(r.Context(), barcode)
	if err != nil {
		pages.ScanNotFound(barcode).Render(r.Context(), w)
		return
	}

	pages.ScanResultItem(*item).Render(r.Context(), w)
}

// parseCartLines reads the browser-local cart JSON and normalises it: invalid
// IDs are dropped, quantities are clamped, and duplicate IDs are merged.
func parseCartLines(raw string) []services.CartLine {
	var input []struct {
		ItemID   string `json:"item_id"`
		Quantity int    `json:"quantity"`
	}
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		return nil
	}
	if len(input) > maxCartLines {
		input = input[:maxCartLines]
	}

	lines := make([]services.CartLine, 0, len(input))
	index := make(map[uuid.UUID]int, len(input))
	for _, line := range input {
		itemID, err := uuid.Parse(line.ItemID)
		if err != nil || line.Quantity < 1 {
			continue
		}
		quantity := line.Quantity
		if quantity > maxCartQuantity {
			quantity = maxCartQuantity
		}
		if i, ok := index[itemID]; ok {
			lines[i].Quantity += quantity
			if lines[i].Quantity > maxCartQuantity {
				lines[i].Quantity = maxCartQuantity
			}
			continue
		}
		index[itemID] = len(lines)
		lines = append(lines, services.CartLine{ItemID: itemID, Quantity: quantity})
	}
	return lines
}

// loadCartItems fetches the catalog items for lines. It writes the response and
// returns ok=false when the query fails.
func (h *Handler) loadCartItems(w http.ResponseWriter, r *http.Request, lines []services.CartLine) ([]models.Item, bool) {
	if len(lines) == 0 {
		return nil, true
	}
	ids := make([]uuid.UUID, 0, len(lines))
	for _, line := range lines {
		ids = append(ids, line.ItemID)
	}
	items, err := h.Services.Items.GetByIDs(r.Context(), ids)
	if err != nil {
		http.Error(w, "Failed to load cart items", http.StatusInternalServerError)
		return nil, false
	}
	return items, true
}

// CartRender prices the browser-local cart and renders the cart body. The
// X-Cart-Item-Ids header lists the IDs that still exist so the browser can
// prune deleted items from localStorage.
func (h *Handler) CartRender(w http.ResponseWriter, r *http.Request) {
	lines := parseCartLines(r.FormValue("state"))
	items, ok := h.loadCartItems(w, r, lines)
	if !ok {
		return
	}

	summary := h.Services.Cart.Quote(items, lines)
	found := make([]string, 0, len(summary.Items))
	for _, item := range summary.Items {
		found = append(found, item.ItemID.String())
	}
	w.Header().Set("X-Cart-Item-Ids", strings.Join(found, ","))
	w.Header().Set("Cache-Control", "no-store")
	pages.CartBody(summary).Render(r.Context(), w)
}

// CartCheckout stores the cart as an unpaid order at current catalog prices and
// returns the receipt as JSON for the browser's localStorage. checkout_key is a
// random UUID the browser reuses for retries of the same checkout, so a double
// tap or a lost response never creates a second order.
func (h *Handler) CartCheckout(w http.ResponseWriter, r *http.Request) {
	key, err := uuid.Parse(r.FormValue("checkout_key"))
	if err != nil || key == uuid.Nil {
		writeJSONError(w, http.StatusBadRequest, "Please reload the page and try again")
		return
	}
	// Answer retries before pricing: the items may have changed since.
	existing, err := h.Services.Orders.FindByCheckoutKey(r.Context(), key)
	if err == nil {
		writeReceipt(w, existing)
		return
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		log.Printf("checkout: looking up order: %v", err)
		writeJSONError(w, http.StatusInternalServerError, "Could not place the order")
		return
	}

	lines := parseCartLines(r.FormValue("state"))
	items, ok := h.loadCartItems(w, r, lines)
	if !ok {
		return
	}

	receipt, err := h.Services.Receipts.Checkout(items, lines)
	if err != nil {
		if errors.Is(err, services.ErrEmptyCart) {
			writeJSONError(w, http.StatusBadRequest, "Your cart is empty")
			return
		}
		writeJSONError(w, http.StatusInternalServerError, "Could not place the order")
		return
	}

	placed, err := h.Services.Orders.Place(r.Context(), reqinfo.Get(r.Context()).GuestID, key, receipt)
	switch {
	case errors.Is(err, services.ErrTooManyGuestOrders):
		writeJSONError(w, http.StatusTooManyRequests, "You already have several open orders. Please pay for those at the till first.")
	case errors.Is(err, services.ErrTooManyOrders):
		writeJSONError(w, http.StatusTooManyRequests, "The shop has too many open orders right now. Please ask at the till.")
	case err != nil:
		log.Printf("checkout: storing order: %v", err)
		writeJSONError(w, http.StatusInternalServerError, "Could not place the order")
	default:
		writeReceipt(w, placed)
	}
}

func writeReceipt(w http.ResponseWriter, receipt *services.Receipt) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(receipt)
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func (h *Handler) MapLegend(w http.ResponseWriter, r *http.Request) {
	x, _ := strconv.Atoi(r.URL.Query().Get("x"))
	y, _ := strconv.Atoi(r.URL.Query().Get("y"))
	mapID, _ := uuid.Parse(r.URL.Query().Get("map_id"))

	items, err := h.Services.StoreMap.GetAisleProducts(r.Context(), mapID, x, y)
	if err != nil {
		pages.MapLegendDefault().Render(r.Context(), w)
		return
	}

	pages.MapLegendAisle(x, y, items).Render(r.Context(), w)
}

func (h *Handler) MapLegendDefault(w http.ResponseWriter, r *http.Request) {
	pages.MapLegendDefault().Render(r.Context(), w)
}

func (h *Handler) MapSearch(w http.ResponseWriter, r *http.Request) {
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		pages.MapSearchResults(nil, "").Render(r.Context(), w)
		return
	}

	mapID, err := uuid.Parse(r.URL.Query().Get("map_id"))
	if err != nil {
		http.Error(w, "Invalid map ID", http.StatusBadRequest)
		return
	}

	results, err := h.Services.StoreMap.SearchProducts(r.Context(), mapID, query)
	if err != nil {
		http.Error(w, "Failed to search products", http.StatusInternalServerError)
		return
	}

	pages.MapSearchResults(results, query).Render(r.Context(), w)
}

func (h *Handler) ItemPriceHistory(w http.ResponseWriter, r *http.Request) {
	itemID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid item ID", http.StatusBadRequest)
		return
	}

	points, err := h.Services.Items.PriceHistory(r.Context(), itemID)
	if err != nil {
		http.Error(w, "Failed to load price history", http.StatusInternalServerError)
		return
	}

	converted := make([]pages.PricePoint, len(points))
	for i, point := range points {
		converted[i] = pages.PricePoint{Price: point.Price, RecordedAt: point.RecordedAt}
	}

	pages.PriceChart(converted).Render(r.Context(), w)
}

func (h *Handler) ItemReviews(w http.ResponseWriter, r *http.Request) {
	itemID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid item ID", http.StatusBadRequest)
		return
	}
	h.renderReviews(w, r, itemID, "")
}

// parseReviewFields validates the review form. It returns the fields and a
// message for the shopper when something is wrong.
func parseReviewFields(ratingRaw, nameRaw, textRaw string) (rating int, name, text, errMsg string) {
	rating, err := strconv.Atoi(ratingRaw)
	if err != nil || rating < 1 || rating > 5 {
		return 0, "", "", "Choose a rating from 1 to 5"
	}

	text = strings.TrimSpace(textRaw)
	if utf8.RuneCountInString(text) > 2000 {
		return 0, "", "", "Reviews can be up to 2000 characters"
	}

	name = strings.TrimSpace(nameRaw)
	if utf8.RuneCountInString(name) > maxReviewNameLen {
		return 0, "", "", "Names can be up to 100 characters"
	}
	if name == "" {
		name = "Guest"
	}
	return rating, name, text, ""
}

func (h *Handler) ItemReviewSubmit(w http.ResponseWriter, r *http.Request) {
	authorID := guestIDFromRequest(r)
	if authorID == uuid.Nil {
		http.Error(w, "Missing browser id", http.StatusBadRequest)
		return
	}

	itemID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid item ID", http.StatusBadRequest)
		return
	}

	if err := r.ParseForm(); err != nil {
		h.renderReviews(w, r, itemID, "Invalid form data")
		return
	}

	rating, name, text, errMsg := parseReviewFields(
		r.FormValue("rating"), r.FormValue("name"), r.FormValue("text"))
	if errMsg != "" {
		h.renderReviews(w, r, itemID, errMsg)
		return
	}

	if err := h.Services.Reviews.Upsert(r.Context(), itemID, authorID, name, rating, text); err != nil {
		if errors.Is(err, services.ErrTooManyPending) {
			h.renderReviews(w, r, itemID, "Reviews are full right now. Please try again later.")
			return
		}
		http.Error(w, "Failed to save review", http.StatusInternalServerError)
		return
	}

	h.toast(w, "Review submitted for approval", "success")
	h.renderReviews(w, r, itemID, "")
}

// guestIDFromRequest reads the browser-local id that app.js sends with every
// HTMX request. It identifies the review author without any server session.
func guestIDFromRequest(r *http.Request) uuid.UUID {
	id, err := uuid.Parse(r.Header.Get("X-Guest-Id"))
	if err != nil {
		return uuid.Nil
	}
	return id
}

func (h *Handler) renderReviews(w http.ResponseWriter, r *http.Request, itemID uuid.UUID, formError string) {
	summary, err := h.Services.Reviews.ForItem(r.Context(), itemID, guestIDFromRequest(r))
	if err != nil {
		http.Error(w, "Failed to load reviews", http.StatusInternalServerError)
		return
	}

	pages.ReviewsSection(itemID.String(), summary, formError).Render(r.Context(), w)
}

func (h *Handler) toast(w http.ResponseWriter, message, kind string) {
	payload, err := json.Marshal(map[string]any{
		"showToast": map[string]string{"message": message, "type": kind},
	})
	if err == nil {
		w.Header().Set("HX-Trigger", string(payload))
	}
}

// wishlistInput mirrors one browser-local wishlist.
type wishlistInput struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Items     []string `json:"items"`
	ItemCount int      `json:"item_count"`
}

func parseWishlistSummaries(raw string) []pages.WishlistSummary {
	var input []wishlistInput
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		return nil
	}
	if len(input) > maxWishlists {
		input = input[:maxWishlists]
	}

	lists := make([]pages.WishlistSummary, 0, len(input))
	for _, list := range input {
		if _, err := uuid.Parse(list.ID); err != nil {
			continue
		}
		name := strings.TrimSpace(list.Name)
		if name == "" || utf8.RuneCountInString(name) > maxWishlistNameLen {
			continue
		}
		count := list.ItemCount
		if count < 0 {
			count = 0
		}
		lists = append(lists, pages.WishlistSummary{ID: list.ID, Name: name, ItemCount: count})
	}
	return lists
}

func parseItemIDs(values []string) []uuid.UUID {
	if len(values) > maxWishlistItems {
		values = values[:maxWishlistItems]
	}
	ids := make([]uuid.UUID, 0, len(values))
	seen := make(map[uuid.UUID]bool, len(values))
	for _, value := range values {
		id, err := uuid.Parse(value)
		if err != nil || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

func (h *Handler) WishlistsRender(w http.ResponseWriter, r *http.Request) {
	pages.WishlistsBody(parseWishlistSummaries(r.FormValue("lists"))).Render(r.Context(), w)
}

func (h *Handler) WishlistDetailRender(w http.ResponseWriter, r *http.Request) {
	var input wishlistInput
	if err := json.Unmarshal([]byte(r.FormValue("list")), &input); err != nil {
		http.Error(w, "Invalid wishlist", http.StatusBadRequest)
		return
	}
	if _, err := uuid.Parse(input.ID); err != nil {
		http.Error(w, "Invalid wishlist", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || utf8.RuneCountInString(name) > maxWishlistNameLen {
		http.Error(w, "Invalid wishlist name", http.StatusBadRequest)
		return
	}

	ids := parseItemIDs(input.Items)
	items, err := h.Services.Items.GetByIDs(r.Context(), ids)
	if err != nil {
		http.Error(w, "Failed to load wishlist items", http.StatusInternalServerError)
		return
	}

	// Keep the order the items were added in, and drop items that no longer
	// exist in the catalog.
	byID := make(map[uuid.UUID]models.Item, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	ordered := make([]models.Item, 0, len(items))
	for _, id := range ids {
		if item, ok := byID[id]; ok {
			ordered = append(ordered, item)
		}
	}

	pages.WishlistBody(pages.WishlistDetailView{ID: input.ID, Name: name, Items: ordered}).Render(r.Context(), w)
}

func (h *Handler) WishlistPickerRender(w http.ResponseWriter, r *http.Request) {
	itemID, err := uuid.Parse(r.FormValue("item_id"))
	if err != nil {
		http.Error(w, "Invalid item ID", http.StatusBadRequest)
		return
	}

	if r.FormValue("cancel") == "1" {
		pages.WishlistButton(itemID.String()).Render(r.Context(), w)
		return
	}

	pages.WishlistPicker(itemID.String(), parseWishlistSummaries(r.FormValue("lists"))).Render(r.Context(), w)
}

// receiptInput mirrors one receipt snapshot from localStorage.
type receiptInput struct {
	ID          string             `json:"id"`
	OrderNumber int64              `json:"order_number"`
	Amount      float64            `json:"amount"`
	Subtotal    float64            `json:"subtotal"`
	Tax         float64            `json:"tax"`
	ItemCount   int                `json:"item_count"`
	CreatedAt   string             `json:"created_at"`
	Lines       []receiptLineInput `json:"lines"`
}

type receiptLineInput struct {
	ItemID          string  `json:"item_id"`
	Name            string  `json:"name"`
	ImageLink       string  `json:"image_link"`
	Quantity        int     `json:"quantity"`
	PriceAtPurchase float64 `json:"price_at_purchase"`
}

func parseReceipt(input receiptInput) (*services.Receipt, bool) {
	id, err := uuid.Parse(input.ID)
	if err != nil {
		return nil, false
	}
	createdAt, err := time.Parse(time.RFC3339, input.CreatedAt)
	if err != nil {
		return nil, false
	}

	lines := make([]services.ReceiptLine, 0, len(input.Lines))
	for _, line := range input.Lines {
		if len(lines) >= maxReceiptLines {
			break
		}
		itemID, err := uuid.Parse(line.ItemID)
		if err != nil || line.Quantity < 1 {
			continue
		}
		lines = append(lines, services.ReceiptLine{
			ItemID:          itemID,
			Name:            line.Name,
			ImageLink:       line.ImageLink,
			Quantity:        line.Quantity,
			PriceAtPurchase: line.PriceAtPurchase,
		})
	}

	return &services.Receipt{
		ID:          id,
		OrderNumber: max(input.OrderNumber, 0),
		Amount:      input.Amount,
		Subtotal:    input.Subtotal,
		Tax:         input.Tax,
		ItemCount:   input.ItemCount,
		CreatedAt:   createdAt,
		Lines:       lines,
	}, true
}

func (h *Handler) ReceiptsRender(w http.ResponseWriter, r *http.Request) {
	var input []receiptInput
	if err := json.Unmarshal([]byte(r.FormValue("receipts")), &input); err != nil {
		http.Error(w, "Invalid receipts", http.StatusBadRequest)
		return
	}
	if len(input) > maxReceipts {
		input = input[:maxReceipts]
	}

	receipts := make([]services.Receipt, 0, len(input))
	for _, item := range input {
		if receipt, ok := parseReceipt(item); ok {
			receipts = append(receipts, *receipt)
		}
	}

	pages.ReceiptsBody(receipts).Render(r.Context(), w)
}

func (h *Handler) ReceiptDetailRender(w http.ResponseWriter, r *http.Request) {
	var input receiptInput
	if err := json.Unmarshal([]byte(r.FormValue("receipt")), &input); err != nil {
		http.Error(w, "Invalid receipt", http.StatusBadRequest)
		return
	}
	receipt, ok := parseReceipt(input)
	if !ok {
		http.Error(w, "Invalid receipt", http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	paid := false
	if order, err := h.Services.Orders.Get(ctx, receipt.ID); err == nil {
		paid = order.PaidAt != nil
	}
	canPay := false
	if !paid && h.Services.Bitcoin.Ready(ctx) {
		priceCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err := h.Services.Payments.Prices.USDPerBTC(priceCtx)
		cancel()
		canPay = err == nil
	}
	pages.ReceiptBody(receipt, paid, canPay).Render(ctx, w)
}
