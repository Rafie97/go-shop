package partials

import (
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/pages"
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

func (h *Handler) CartAdd(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
		return
	}

	itemID, err := uuid.Parse(r.URL.Query().Get("item_id"))
	if err != nil {
		http.Error(w, "Invalid item ID", http.StatusBadRequest)
		return
	}

	if err := h.Services.Cart.AddToCart(r.Context(), session.UserID, itemID, 1); err != nil {
		http.Error(w, "Failed to add to cart", http.StatusInternalServerError)
		return
	}

	// Trigger toast notification
	w.Header().Set("HX-Trigger", `{"showToast": {"message": "Added to cart", "type": "success"}}`)
	w.WriteHeader(http.StatusOK)
}

func (h *Handler) CartUpdate(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
		return
	}

	itemID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid item ID", http.StatusBadRequest)
		return
	}

	quantity, err := strconv.Atoi(r.URL.Query().Get("quantity"))
	if err != nil {
		http.Error(w, "Invalid quantity", http.StatusBadRequest)
		return
	}

	if quantity <= 0 {
		// Remove item
		if err := h.Services.Cart.RemoveFromCart(r.Context(), session.UserID, itemID); err != nil {
			http.Error(w, "Failed to remove item", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
		return
	}

	if err := h.Services.Cart.UpdateQuantity(r.Context(), session.UserID, itemID, quantity); err != nil {
		http.Error(w, "Failed to update quantity", http.StatusInternalServerError)
		return
	}

	cartItem, err := h.Services.Cart.GetCartItem(r.Context(), session.UserID, itemID)
	if err != nil {
		http.Error(w, "Failed to get cart item", http.StatusInternalServerError)
		return
	}

	pages.CartItem(*cartItem).Render(r.Context(), w)
}

func (h *Handler) CartRemove(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
		return
	}

	itemID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid item ID", http.StatusBadRequest)
		return
	}

	if err := h.Services.Cart.RemoveFromCart(r.Context(), session.UserID, itemID); err != nil {
		http.Error(w, "Failed to remove item", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *Handler) CartClear(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
		return
	}

	if err := h.Services.Cart.ClearCart(r.Context(), session.UserID); err != nil {
		http.Error(w, "Failed to clear cart", http.StatusInternalServerError)
		return
	}

	pages.CartEmpty().Render(r.Context(), w)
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

func (h *Handler) ItemReviewSubmit(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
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

	rating, err := strconv.Atoi(r.FormValue("rating"))
	if err != nil || rating < 1 || rating > 5 {
		h.renderReviews(w, r, itemID, "Choose a rating from 1 to 5")
		return
	}

	text := strings.TrimSpace(r.FormValue("text"))
	if utf8.RuneCountInString(text) > 2000 {
		h.renderReviews(w, r, itemID, "Reviews can be up to 2000 characters")
		return
	}

	name := session.Name
	if name == "" {
		name = session.Username
	}

	if err := h.Services.Reviews.Upsert(r.Context(), itemID, session.UserID, name, rating, text); err != nil {
		http.Error(w, "Failed to save review", http.StatusInternalServerError)
		return
	}

	w.Header().Set("HX-Trigger", `{"showToast": {"message": "Review saved", "type": "success"}}`)
	h.renderReviews(w, r, itemID, "")
}

func (h *Handler) renderReviews(w http.ResponseWriter, r *http.Request, itemID uuid.UUID, formError string) {
	session := auth.GetSession(r.Context())
	userID := uuid.Nil
	signedIn := session != nil
	if session != nil {
		userID = session.UserID
	}

	summary, err := h.Services.Reviews.ForItem(r.Context(), itemID, userID)
	if err != nil {
		http.Error(w, "Failed to load reviews", http.StatusInternalServerError)
		return
	}

	pages.ReviewsSection(itemID.String(), summary, signedIn, formError).Render(r.Context(), w)
}
