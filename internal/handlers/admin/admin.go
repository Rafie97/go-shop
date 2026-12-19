package admin

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/admin"
	"github.com/rafa/go-shop/templates/layouts"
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

func (h *Handler) getAdminUser(r *http.Request) *layouts.AdminUser {
	session := auth.GetSession(r.Context())
	if session == nil {
		return &layouts.AdminUser{Name: "Guest", Role: "guest"}
	}
	return &layouts.AdminUser{
		Name:     session.Name,
		Username: session.Username,
		Role:     session.Role,
	}
}

func (h *Handler) LoginPage(w http.ResponseWriter, r *http.Request) {
	admin.Login("").Render(r.Context(), w)
}

func (h *Handler) LoginSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		admin.Login("Invalid form data").Render(r.Context(), w)
		return
	}

	username := r.FormValue("username")
	password := r.FormValue("password")

	session, err := h.Auth.Login(r.Context(), auth.LoginInput{
		Username: username,
		Password: password,
	})
	if err != nil {
		admin.Login("Invalid username or password").Render(r.Context(), w)
		return
	}

	if session.Role != "admin" && session.Role != "manager" {
		h.Auth.Logout(r.Context(), session.Token)
		admin.Login("Admin access required").Render(r.Context(), w)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    session.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.Config.SecureCookies(),
		MaxAge:   int(h.Config.SessionExpiry.Seconds()),
	})

	http.Redirect(w, r, "/admin", http.StatusSeeOther)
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
		Secure:   h.Config.SecureCookies(),
		MaxAge:   -1,
	})

	http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
}

func (h *Handler) Dashboard(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()

	totalItems, _ := h.Services.Items.Count(ctx)
	promoItems, _ := h.Services.Items.CountPromos(ctx)
	lowStock, _ := h.Services.Items.CountLowStock(ctx)
	totalUsers, _ := h.Services.Users.Count(ctx)

	stats := &models.DashboardStats{
		TotalItems:    totalItems,
		PromoItems:    promoItems,
		LowStockItems: lowStock,
		TotalUsers:    totalUsers,
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.DashboardContent(stats).Render(ctx, w)
		return
	}
	admin.Dashboard(stats, h.getAdminUser(r)).Render(ctx, w)
}

func (h *Handler) Inventory(w http.ResponseWriter, r *http.Request) {
	items, err := h.Services.Items.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load inventory", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.InventoryContent(items).Render(r.Context(), w)
		return
	}
	admin.Inventory(items, h.getAdminUser(r)).Render(r.Context(), w)
}

func (h *Handler) InventorySearch(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("search")
	items, err := h.Services.Items.Search(r.Context(), query)
	if err != nil {
		http.Error(w, "Search failed", http.StatusInternalServerError)
		return
	}

	for _, item := range items {
		admin.InventoryRow(item).Render(r.Context(), w)
	}
}

func (h *Handler) InventoryNewForm(w http.ResponseWriter, r *http.Request) {
	admin.InventoryEditForm(nil).Render(r.Context(), w)
}

func (h *Handler) InventoryEditForm(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	item, err := h.Services.Items.GetByID(r.Context(), id)
	if err != nil {
		http.Error(w, "Item not found", http.StatusNotFound)
		return
	}

	admin.InventoryEditForm(item).Render(r.Context(), w)
}

func (h *Handler) InventoryCreate(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	price, _ := strconv.ParseFloat(r.FormValue("price"), 64)
	stock, _ := strconv.Atoi(r.FormValue("stock"))

	_, err := h.Services.Items.Create(r.Context(), services.CreateItemInput{
		Name:      r.FormValue("name"),
		Barcode:   r.FormValue("barcode"),
		Category:  r.FormValue("category"),
		ImageLink: r.FormValue("image_link"),
		Price:     price,
		Stock:     stock,
		Promo:     r.FormValue("promo") == "on",
	})
	if err != nil {
		http.Error(w, "Failed to create item", http.StatusInternalServerError)
		return
	}

	// Return updated table rows
	items, _ := h.Services.Items.GetAll(r.Context())
	for _, item := range items {
		admin.InventoryRow(item).Render(r.Context(), w)
	}
}

func (h *Handler) InventoryUpdate(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	name := r.FormValue("name")
	barcode := r.FormValue("barcode")
	category := r.FormValue("category")
	imageLink := r.FormValue("image_link")
	price, _ := strconv.ParseFloat(r.FormValue("price"), 64)
	stock, _ := strconv.Atoi(r.FormValue("stock"))
	promo := r.FormValue("promo") == "on"

	_, err = h.Services.Items.Update(r.Context(), id, services.UpdateItemInput{
		Name:      &name,
		Barcode:   &barcode,
		Category:  &category,
		ImageLink: &imageLink,
		Price:     &price,
		Stock:     &stock,
		Promo:     &promo,
	})
	if err != nil {
		http.Error(w, "Failed to update item", http.StatusInternalServerError)
		return
	}

	items, _ := h.Services.Items.GetAll(r.Context())
	for _, item := range items {
		admin.InventoryRow(item).Render(r.Context(), w)
	}
}

func (h *Handler) InventoryDelete(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	if err := h.Services.Items.Delete(r.Context(), id); err != nil {
		http.Error(w, "Failed to delete item", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)
}

func (h *Handler) Promos(w http.ResponseWriter, r *http.Request) {
	filter := r.URL.Query().Get("filter")

	var items []models.Item
	var err error

	switch filter {
	case "on_sale":
		items, err = h.Services.Items.GetPromos(r.Context())
	case "regular":
		allItems, e := h.Services.Items.GetAll(r.Context())
		err = e
		for _, item := range allItems {
			if !item.Promo {
				items = append(items, item)
			}
		}
	default:
		items, err = h.Services.Items.GetAll(r.Context())
	}

	if err != nil {
		http.Error(w, "Failed to load items", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.PromosContent(items, filter).Render(r.Context(), w)
		return
	}
	admin.Promos(items, filter, h.getAdminUser(r)).Render(r.Context(), w)
}

func (h *Handler) PromoToggle(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	item, err := h.Services.Items.GetByID(r.Context(), id)
	if err != nil {
		http.Error(w, "Item not found", http.StatusNotFound)
		return
	}

	updatedItem, err := h.Services.Items.SetPromo(r.Context(), id, !item.Promo)
	if err != nil {
		http.Error(w, "Failed to update promo", http.StatusInternalServerError)
		return
	}

	admin.PromoToggleCard(*updatedItem).Render(r.Context(), w)
}

func (h *Handler) MapEditor(w http.ResponseWriter, r *http.Request) {
	mapData, err := h.Services.StoreMap.GetMap(r.Context(), "main")
	if err != nil {
		http.Error(w, "Failed to load map", http.StatusInternalServerError)
		return
	}

	items, err := h.Services.Items.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load items", http.StatusInternalServerError)
		return
	}

	aisleItems := map[string][]uuid.UUID{}
	if mapData.StoreMap != nil && mapData.StoreMap.ID != uuid.Nil {
		aisleItems, err = h.Services.StoreMap.AisleItems(r.Context(), mapData.StoreMap.ID)
		if err != nil {
			http.Error(w, "Failed to load aisle items", http.StatusInternalServerError)
			return
		}
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.MapEditorContent(mapData, items, aisleItems).Render(r.Context(), w)
		return
	}
	admin.MapEditor(mapData, items, aisleItems, h.getAdminUser(r)).Render(r.Context(), w)
}

func (h *Handler) MapSave(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}

	var mapInput struct {
		Width  int `json:"width"`
		Height int `json:"height"`
		Aisles []struct {
			X       int      `json:"x"`
			Y       int      `json:"y"`
			ItemIDs []string `json:"item_ids"`
		} `json:"aisles"`
		Walls []services.Coordinate `json:"walls"`
	}

	if err := json.Unmarshal([]byte(r.FormValue("map_data")), &mapInput); err != nil {
		http.Error(w, "Invalid map data", http.StatusBadRequest)
		return
	}

	// Same bounds as the editor's Resize validation. Without this, a payload
	// with missing dimensions (0x0) would pass every aisle through the bounds
	// filter below and wipe the whole map.
	if mapInput.Width < 5 || mapInput.Width > 50 || mapInput.Height < 5 || mapInput.Height > 50 {
		http.Error(w, "Invalid map dimensions", http.StatusBadRequest)
		return
	}

	input := services.SaveMapInput{
		StoreID: "main",
		Width:   mapInput.Width,
		Height:  mapInput.Height,
		Walls:   mapInput.Walls,
	}
	for _, aisle := range mapInput.Aisles {
		itemIDs := make([]uuid.UUID, 0, len(aisle.ItemIDs))
		for _, raw := range aisle.ItemIDs {
			if id, err := uuid.Parse(raw); err == nil {
				itemIDs = append(itemIDs, id)
			}
		}
		input.Aisles = append(input.Aisles, services.AisleInput{
			X:       aisle.X,
			Y:       aisle.Y,
			ItemIDs: itemIDs,
		})
	}

	if err := h.Services.StoreMap.SaveMap(r.Context(), input); err != nil {
		http.Error(w, "Failed to save map", http.StatusInternalServerError)
		return
	}

	w.Write([]byte("Map saved successfully"))
}

func (h *Handler) Users(w http.ResponseWriter, r *http.Request) {
	users, err := h.Services.Users.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load users", http.StatusInternalServerError)
		return
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.UsersContent(users).Render(r.Context(), w)
		return
	}
	admin.Users(users, h.getAdminUser(r)).Render(r.Context(), w)
}

func (h *Handler) UserRole(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		http.Error(w, "Invalid ID", http.StatusBadRequest)
		return
	}

	role := r.URL.Query().Get("role")
	if role != "user" && role != "manager" && role != "admin" {
		http.Error(w, "Invalid role", http.StatusBadRequest)
		return
	}

	user, err := h.Services.Users.UpdateRole(r.Context(), id, role)
	if err != nil {
		if errors.Is(err, services.ErrLastAdmin) {
			http.Error(w, "Cannot demote the last admin", http.StatusConflict)
			return
		}
		http.Error(w, "Failed to update role", http.StatusInternalServerError)
		return
	}

	admin.UserRow(*user).Render(r.Context(), w)
}

func (h *Handler) Preview(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("HX-Request") == "true" {
		admin.PreviewContent(models.PreviewDevices).Render(r.Context(), w)
		return
	}
	admin.Preview(models.PreviewDevices, h.getAdminUser(r)).Render(r.Context(), w)
}

func (h *Handler) Recipes(w http.ResponseWriter, r *http.Request) {
	recipes, err := h.Services.Recipes.GetAll(r.Context())
	if err != nil {
		http.Error(w, "Failed to load recipes", http.StatusInternalServerError)
		return
	}

	items, _ := h.Services.Items.GetAll(r.Context())

	// Convert to template type
	var templateRecipes []admin.RecipeWithIngredients
	for _, r := range recipes {
		templateRecipes = append(templateRecipes, admin.RecipeWithIngredients{
			Recipe:      r.Recipe,
			Ingredients: r.Ingredients,
			TotalCost:   r.TotalCost,
		})
	}

	if r.Header.Get("HX-Request") == "true" {
		admin.RecipesContent(templateRecipes, items).Render(r.Context(), w)
		return
	}
	admin.Recipes(templateRecipes, items, h.getAdminUser(r)).Render(r.Context(), w)
}
