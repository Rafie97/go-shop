package admin

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/admin"
)

// Orders lists stored orders, newest first.
func (h *Handler) Orders(w http.ResponseWriter, r *http.Request) {
	const pageSize = services.OrdersPageSize
	// The upper bound keeps the offset arithmetic below from overflowing.
	page, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || page < 1 || page > 1_000_000 {
		page = 1
	}

	orders, total, err := h.Services.Orders.ListPage(r.Context(), pageSize, (page-1)*pageSize)
	totalPages := max((total+pageSize-1)/pageSize, 1)
	if err == nil && page > totalPages {
		page = totalPages
		orders, total, err = h.Services.Orders.ListPage(r.Context(), pageSize, (page-1)*pageSize)
	}
	if err != nil {
		log.Printf("admin: listing orders: %v", err)
		http.Error(w, "Failed to load orders", http.StatusInternalServerError)
		return
	}

	data := admin.OrdersPage{Orders: orders, Page: page, TotalPages: totalPages, Total: total}
	if r.Header.Get("HX-Request") == "true" {
		admin.OrdersContent(data).Render(r.Context(), w)
		return
	}
	admin.Orders(data, h.getAdminUser(r)).Render(r.Context(), w)
}

// Order shows one order with its lines.
func (h *Handler) Order(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	order, err := h.Services.Orders.Get(r.Context(), id)
	if err != nil {
		orderError(w, r, err)
		return
	}

	message := ""
	if r.URL.Query().Get("msg") == "closed" {
		message = "This order was already closed, so nothing was changed."
	}
	if r.Header.Get("HX-Request") == "true" {
		admin.OrderContent(order, message).Render(r.Context(), w)
		return
	}
	admin.Order(order, message, h.getAdminUser(r)).Render(r.Context(), w)
}

// OrderDone marks an open order done.
func (h *Handler) OrderDone(w http.ResponseWriter, r *http.Request) {
	h.closeOrder(w, r, services.OrderDone)
}

// OrderCancel marks an open order cancelled.
func (h *Handler) OrderCancel(w http.ResponseWriter, r *http.Request) {
	h.closeOrder(w, r, services.OrderCancelled)
}

func (h *Handler) closeOrder(w http.ResponseWriter, r *http.Request, status string) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	target := "/admin/orders/" + id.String()
	if err := h.Services.Orders.Close(r.Context(), id, status); err != nil {
		if !errors.Is(err, services.ErrOrderClosed) {
			orderError(w, r, err)
			return
		}
		target += "?msg=closed"
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func orderError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, pgx.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	log.Printf("admin: order: %v", err)
	http.Error(w, "Failed to load the order", http.StatusInternalServerError)
}
