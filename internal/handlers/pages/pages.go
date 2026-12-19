package pages

import (
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/internal/reqinfo"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/layouts"
	"github.com/rafa/go-shop/templates/pages"
	"github.com/skip2/go-qrcode"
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

// renderContent wraps a partial page body in the same .page container a full
// page render uses (see layouts.AppPage), so HTMX navigation keeps identical
// gutters, max-width and centring instead of a bare, left-aligned fragment.
func renderContent(w http.ResponseWriter, r *http.Request, body templ.Component) {
	layouts.PageWrapper().Render(templ.WithChildren(r.Context(), body), w)
}

func (h *Handler) Home(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, "/scan", http.StatusFound)
}

func (h *Handler) Scan(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.ScanContent())
		return
	}
	pages.Scan().Render(r.Context(), w)
}

func (h *Handler) Promo(w http.ResponseWriter, r *http.Request) {
	items, err := h.Services.Items.GetPromos(r.Context())
	if err != nil {
		http.Error(w, "Failed to load promos", http.StatusInternalServerError)
		return
	}

	recipeDetails, err := h.Services.Recipes.GetAll(r.Context())
	if err != nil {
		log.Printf("loading recipes for promo: %v", err)
	}
	recipes := promoRecipes(recipeDetails)

	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.PromoContent(items, recipes))
		return
	}
	pages.Promo(items, recipes).Render(r.Context(), w)
}

func promoRecipes(details []services.RecipeWithDetails) []pages.RecipeWithIngredients {
	var recipes []pages.RecipeWithIngredients
	for _, detail := range details {
		recipes = append(recipes, pages.RecipeWithIngredients{
			Recipe:      detail.Recipe,
			Ingredients: detail.Ingredients,
			TotalCost:   detail.TotalCost,
		})
	}
	return recipes
}

func (h *Handler) AllItems(w http.ResponseWriter, r *http.Request) {
	items, err := h.Services.Items.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load items", http.StatusInternalServerError)
		return
	}

	var filtered []models.Item
	for _, item := range items {
		if !item.IsRecipe {
			filtered = append(filtered, item)
		}
	}

	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.AllItemsContent(filtered))
		return
	}
	pages.AllItemsPage(filtered).Render(r.Context(), w)
}

func (h *Handler) Map(w http.ResponseWriter, r *http.Request) {
	mapData, err := h.Services.StoreMap.GetMap(r.Context(), "main")
	if err != nil {
		http.Error(w, "Failed to load map", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.StoreMapContent(mapData))
		return
	}
	pages.StoreMap(mapData).Render(r.Context(), w)
}

func (h *Handler) Cart(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.CartContent())
		return
	}
	pages.Cart().Render(r.Context(), w)
}

func (h *Handler) Item(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	item, err := h.Services.Items.GetByID(r.Context(), id)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "Failed to load item", http.StatusInternalServerError)
		return
	}

	activeTab := ""
	switch r.URL.Query().Get("from") {
	case "scan", "promo", "map", "cart", "account":
		activeTab = r.URL.Query().Get("from")
	}

	data := pages.ItemPageData{
		Item:      *item,
		ActiveTab: activeTab,
	}

	if item.IsRecipe {
		recipe, err := h.Services.Recipes.GetByItemID(r.Context(), id)
		if err == nil {
			data.Ingredients = recipe.Ingredients
			data.Feeds = recipe.Recipe.Feeds
			data.RecipeTotal = recipe.TotalCost
		} else if !errors.Is(err, pgx.ErrNoRows) {
			http.Error(w, "Failed to load recipe", http.StatusInternalServerError)
			return
		}
	}

	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.ItemContent(data))
		return
	}
	pages.ItemPage(data).Render(r.Context(), w)
}

func (h *Handler) Wishlists(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.WishlistsContent())
		return
	}
	pages.WishlistsPage().Render(r.Context(), w)
}

func (h *Handler) Wishlist(w http.ResponseWriter, r *http.Request) {
	wishlistID := chi.URLParam(r, "id")
	if _, err := uuid.Parse(wishlistID); err != nil {
		http.NotFound(w, r)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.WishlistContent(wishlistID))
		return
	}
	pages.WishlistPage(wishlistID).Render(r.Context(), w)
}

func (h *Handler) Receipts(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.ReceiptsContent())
		return
	}
	pages.ReceiptsPage().Render(r.Context(), w)
}

func (h *Handler) Receipt(w http.ResponseWriter, r *http.Request) {
	receiptID := chi.URLParam(r, "id")
	if _, err := uuid.Parse(receiptID); err != nil {
		http.NotFound(w, r)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.ReceiptContent(receiptID))
		return
	}
	pages.ReceiptPage(receiptID).Render(r.Context(), w)
}

func (h *Handler) Account(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		renderContent(w, r, pages.AccountContent())
		return
	}
	pages.Account().Render(r.Context(), w)
}

func (h *Handler) Connect(w http.ResponseWriter, r *http.Request) {
	appURL := h.Config.PublicURLString()
	if appURL == "" {
		info := reqinfo.Get(r.Context())
		appURL = info.Scheme + "://" + r.Host
	}

	qr, err := qrcode.Encode(appURL, qrcode.Medium, 256)
	if err != nil {
		http.Error(w, "Failed to generate QR code", http.StatusInternalServerError)
		return
	}

	qrDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(qr)
	pages.Connect(appURL, qrDataURL).Render(r.Context(), w)
}

func (h *Handler) Setup(w http.ResponseWriter, r *http.Request) {
	isComplete, err := h.Services.Setup.IsComplete(r.Context())
	if err != nil {
		http.Error(w, "Failed to check setup status", http.StatusInternalServerError)
		return
	}

	if isComplete {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	step := 1
	if r.URL.Query().Get("step") == "2" {
		step = 2
	}

	pages.Setup(step, "").Render(r.Context(), w)
}

// SetupCreateAdmin creates the first admin. It is rejected once an admin
// exists, and the one-time setup code printed in the server log is required.
// The database transaction re-checks the admin count, so two concurrent
// requests cannot both succeed.
func (h *Handler) SetupCreateAdmin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	isComplete, err := h.Services.Setup.IsComplete(ctx)
	if err != nil {
		http.Error(w, "Failed to check setup status", http.StatusInternalServerError)
		return
	}
	if isComplete {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}

	if err := r.ParseForm(); err != nil {
		pages.Setup(2, "Invalid form data").Render(ctx, w)
		return
	}

	if !h.Services.Setup.VerifyCode(r.FormValue("setup_code")) {
		pages.Setup(2, "Invalid setup code. Use the code printed in the server log.").Render(ctx, w)
		return
	}

	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	confirmPassword := r.FormValue("confirm_password")
	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.TrimSpace(r.FormValue("email"))

	if username == "" || len(username) > 100 {
		pages.Setup(2, "Enter a username (up to 100 characters)").Render(ctx, w)
		return
	}

	if password != confirmPassword {
		pages.Setup(2, "Passwords do not match").Render(ctx, w)
		return
	}

	if len(password) < 8 {
		pages.Setup(2, "Password must be at least 8 characters").Render(ctx, w)
		return
	}

	if len([]byte(password)) > auth.MaxPasswordBytes {
		pages.Setup(2, "Password must be at most 72 bytes").Render(ctx, w)
		return
	}

	err = h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{
		Username: username,
		Password: password,
		Name:     name,
		Email:    email,
	})
	if errors.Is(err, auth.ErrSetupComplete) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	if err != nil {
		log.Printf("setup: creating first admin: %v", err)
		pages.Setup(2, "Failed to create admin. Check the server log.").Render(ctx, w)
		return
	}

	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

