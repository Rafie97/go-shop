package admin

import (
	"log"
	"net/http"
	"strconv"

	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/admin"
)

// Activity shows the append-only activity log, newest first.
func (h *Handler) Activity(w http.ResponseWriter, r *http.Request) {
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 1_000_000 {
			page = parsed
		}
	}

	pageSize := services.ActivityPageSize
	entries, total, err := h.Services.Activity.ListPage(r.Context(), pageSize, (page-1)*pageSize)
	totalPages := max((total+pageSize-1)/pageSize, 1)
	if err == nil && page > totalPages {
		page = totalPages
		entries, total, err = h.Services.Activity.ListPage(r.Context(), pageSize, (page-1)*pageSize)
	}
	if err != nil {
		log.Printf("admin: listing activity: %v", err)
		http.Error(w, "Failed to load the activity log", http.StatusInternalServerError)
		return
	}

	data := admin.ActivityPageData{
		Entries:    entries,
		Page:       page,
		TotalPages: totalPages,
		Total:      total,
	}
	if r.Header.Get("HX-Request") == "true" {
		admin.ActivityContent(data).Render(r.Context(), w)
		return
	}
	admin.Activity(data, h.getAdminUser(r)).Render(r.Context(), w)
}
