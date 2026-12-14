package pages

import (
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/internal/services"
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

func (h *Handler) Home(w http.ResponseWriter, r *http.Request) {
	pages.Home().Render(r.Context(), w)
}

func (h *Handler) Scan(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		pages.ScanContent().Render(r.Context(), w)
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
		pages.PromoContent(items, recipes).Render(r.Context(), w)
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
		pages.AllItemsContent(filtered).Render(r.Context(), w)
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
		pages.StoreMapContent(mapData).Render(r.Context(), w)
		return
	}
	pages.StoreMap(mapData).Render(r.Context(), w)
}

func (h *Handler) Cart(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())

	var summary *models.CartSummary
	if session != nil {
		var err error
		summary, err = h.Services.Cart.GetCart(r.Context(), session.UserID)
		if err != nil {
			http.Error(w, "Failed to load cart", http.StatusInternalServerError)
			return
		}
	}

	if r.Header.Get("HX-Request") == "true" {
		pages.CartContent(summary).Render(r.Context(), w)
		return
	}
	pages.Cart(summary).Render(r.Context(), w)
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
		pages.ItemContent(data).Render(r.Context(), w)
		return
	}
	pages.ItemPage(data).Render(r.Context(), w)
}

func (h *Handler) Wishlists(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
		return
	}

	lists, err := h.Services.Wishlists.ListForUser(r.Context(), session.UserID)
	if err != nil {
		http.Error(w, "Failed to load wishlists", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		pages.WishlistsContent(lists).Render(r.Context(), w)
		return
	}
	pages.WishlistsPage(lists).Render(r.Context(), w)
}

func (h *Handler) Wishlist(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
		return
	}

	wishlistID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	detail, err := h.Services.Wishlists.Get(r.Context(), session.UserID, wishlistID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "Failed to load wishlist", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		pages.WishlistContent(detail).Render(r.Context(), w)
		return
	}
	pages.WishlistPage(detail).Render(r.Context(), w)
}

func (h *Handler) Receipts(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
		return
	}

	receipts, err := h.Services.Receipts.ListForUser(r.Context(), session.UserID)
	if err != nil {
		http.Error(w, "Failed to load receipts", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		pages.ReceiptsContent(receipts).Render(r.Context(), w)
		return
	}
	pages.ReceiptsPage(receipts).Render(r.Context(), w)
}

func (h *Handler) Receipt(w http.ResponseWriter, r *http.Request) {
	session := auth.RequireUser(w, r)
	if session == nil {
		return
	}

	receiptID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}

	receipt, err := h.Services.Receipts.Get(r.Context(), session.UserID, receiptID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		http.Error(w, "Failed to load receipt", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		pages.ReceiptContent(receipt).Render(r.Context(), w)
		return
	}
	pages.ReceiptPage(receipt).Render(r.Context(), w)
}

func (h *Handler) Account(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())

	if r.Header.Get("HX-Request") == "true" {
		pages.AccountContent(session).Render(r.Context(), w)
		return
	}
	pages.Account(session).Render(r.Context(), w)
}

func (h *Handler) Connect(w http.ResponseWriter, r *http.Request) {
	appURL := "https://" + r.Host
	if h.Config.IsDevelopment {
		appURL = "http://" + r.Host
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
	if s := r.URL.Query().Get("step"); s != "" {
		step, _ = strconv.Atoi(s)
	}

	pages.Setup(step, "").Render(r.Context(), w)
}

func (h *Handler) SetupCreateAdmin(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		pages.Setup(2, "Invalid form data").Render(r.Context(), w)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")
	confirmPassword := r.FormValue("confirm_password")
	name := r.FormValue("name")
	email := r.FormValue("email")

	if password != confirmPassword {
		pages.Setup(2, "Passwords do not match").Render(r.Context(), w)
		return
	}

	if len(password) < 8 {
		pages.Setup(2, "Password must be at least 8 characters").Render(r.Context(), w)
		return
	}

	_, err := h.Auth.Register(r.Context(), auth.RegisterInput{
		Username: username,
		Password: password,
		Name:     name,
		Email:    email,
		Role:     "admin",
	})
	if err != nil {
		pages.Setup(2, "Failed to create admin: "+err.Error()).Render(r.Context(), w)
		return
	}

	http.Redirect(w, r, "/setup?step=3", http.StatusSeeOther)
}

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		redirect := r.URL.Query().Get("redirect")
		pages.Login("", redirect).Render(r.Context(), w)
		return
	}

	if err := r.ParseForm(); err != nil {
		pages.Login("Invalid form data", "").Render(r.Context(), w)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")
	redirect := r.FormValue("redirect")

	session, err := h.Auth.Login(r.Context(), auth.LoginInput{
		Username: username,
		Password: password,
	})
	if err != nil {
		pages.Login("Invalid username or password", redirect).Render(r.Context(), w)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    session.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   !h.Config.IsDevelopment,
		MaxAge:   int(h.Config.SessionExpiry.Seconds()),
	})

	if redirect != "" {
		http.Redirect(w, r, redirect, http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		pages.Register("").Render(r.Context(), w)
		return
	}

	if err := r.ParseForm(); err != nil {
		pages.Register("Invalid form data").Render(r.Context(), w)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")
	confirmPassword := r.FormValue("confirm_password")
	name := r.FormValue("name")
	email := r.FormValue("email")

	if password != confirmPassword {
		pages.Register("Passwords do not match").Render(r.Context(), w)
		return
	}

	session, err := h.Auth.Register(r.Context(), auth.RegisterInput{
		Username: username,
		Password: password,
		Name:     name,
		Email:    email,
		Role:     "user",
	})
	if err != nil {
		pages.Register("Registration failed: " + err.Error()).Render(r.Context(), w)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    session.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   !h.Config.IsDevelopment,
		MaxAge:   int(h.Config.SessionExpiry.Seconds()),
	})

	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie("session"); err == nil {
		h.Auth.Logout(r.Context(), cookie.Value)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})

	http.Redirect(w, r, "/", http.StatusSeeOther)
}
