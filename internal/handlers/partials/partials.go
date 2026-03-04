package partials

import (
	"fmt"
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
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte(`<div class="scan-not-found">
			<p>Item not found</p>
			<p class="barcode">` + barcode + `</p>
		</div>`))
		return
	}

	// Render item card with add to cart button
	w.Header().Set("Content-Type", "text/html")
	imageHTML := ""
	if item.ImageLink.Valid && item.ImageLink.String != "" {
		imageHTML = `<img src="` + item.ImageLink.String + `" alt="` + item.Name + `"/>`
	} else {
		imageHTML = `<div class="item-placeholder"></div>`
	}

	promoHTML := ""
	if item.Promo {
		promoHTML = `<span class="badge badge-promo">ON SALE</span>`
	}

	categoryHTML := ""
	if item.Category.Valid {
		categoryHTML = `<span class="item-category">` + item.Category.String + `</span>`
	}

	html := fmt.Sprintf(`
		<div class="scan-result-item">
			<div class="scan-item-image">
				%s
				%s
			</div>
			<div class="scan-item-info">
				<h3 class="scan-item-name">%s</h3>
				%s
				<span class="scan-item-price">$%.2f</span>
			</div>
			<button
				class="btn btn-primary btn-block"
				hx-post="/partials/cart/add?item_id=%s"
				hx-swap="none"
			>
				Add to Cart
			</button>
		</div>
	`, imageHTML, promoHTML, item.Name, categoryHTML, item.Price, item.ID.String())

	w.Write([]byte(html))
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
