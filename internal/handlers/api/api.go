package api

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/services"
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

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":  "ok",
		"service": "go-shop",
	})
}

func (h *Handler) ItemByBarcode(w http.ResponseWriter, r *http.Request) {
	barcode := chi.URLParam(r, "barcode")

	item, err := h.Services.Items.GetByBarcode(r.Context(), barcode)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"error": "Item not found"})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(item)
}

func (h *Handler) SetupStatus(w http.ResponseWriter, r *http.Request) {
	status, err := h.Services.Setup.GetStatus(r.Context())
	if err != nil {
		http.Error(w, "Failed to get status", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}
