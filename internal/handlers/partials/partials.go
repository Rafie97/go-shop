package partials

import (
	"net/http"
	"strconv"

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
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Not authenticated", http.StatusUnauthorized)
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
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Not authenticated", http.StatusUnauthorized)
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
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Not authenticated", http.StatusUnauthorized)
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
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Not authenticated", http.StatusUnauthorized)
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
