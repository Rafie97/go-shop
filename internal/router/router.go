package router

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/rafa/go-shop/internal/handlers"
)

// setupCheckMiddleware redirects to /setup if setup is incomplete
func setupCheckMiddleware(pool interface{ QueryRow(context.Context, string, ...any) interface{ Scan(...any) error } }) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Skip setup check for certain paths
			if strings.HasPrefix(r.URL.Path, "/setup") ||
				strings.HasPrefix(r.URL.Path, "/static") ||
				strings.HasPrefix(r.URL.Path, "/api") {
				next.ServeHTTP(w, r)
				return
			}

			// Check if setup is complete
			var count int
			err := pool.QueryRow(r.Context(), `SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count)
			if err != nil || count == 0 {
				// Setup incomplete, redirect unless already on setup page
				http.Redirect(w, r, "/setup", http.StatusSeeOther)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}                             

// noCache makes browsers revalidate HTML and static assets on every load, so a
// rebuilt container never keeps serving stale JS/CSS from cache.
func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

func New(h *handlers.Handlers) http.Handler {
	r := chi.NewRouter()

	// Middleware
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))
	r.Use(noCache)
	r.Use(h.Auth.SessionMiddleware)

	// Static files
	fileServer := http.FileServer(http.Dir("static"))
	r.Handle("/static/*", http.StripPrefix("/static/", fileServer))

	// Setup routes (only if not configured)
	r.Get("/setup", h.Pages.Setup)
	r.Post("/setup/admin", h.Pages.SetupCreateAdmin)

	// Public pages (mobile app, guest mode: no customer accounts)
	r.Get("/", h.Pages.Home)
	r.Get("/scan", h.Pages.Scan)
	r.Get("/promo/all", h.Pages.AllItems)
	r.Get("/promo", h.Pages.Promo)
	r.Get("/map", h.Pages.Map)
	r.Get("/cart", h.Pages.Cart)
	r.Get("/account", h.Pages.Account)
	r.Get("/account/wishlists", h.Pages.Wishlists)
	r.Get("/account/wishlists/{id}", h.Pages.Wishlist)
	r.Get("/account/receipts", h.Pages.Receipts)
	r.Get("/account/receipts/{id}", h.Pages.Receipt)
	r.Get("/item/{id}", h.Pages.Item)
	r.Get("/connect", h.Pages.Connect)

	// HTMX partials. Guest state (cart, wishlists, receipts) lives in the
	// browser's localStorage; these endpoints price/render it server-side.
	r.Route("/partials", func(r chi.Router) {
		r.Get("/scan-result", h.Partials.ScanResult)
		r.Post("/cart/render", h.Partials.CartRender)
		r.Post("/cart/checkout", h.Partials.CartCheckout)
		r.Get("/map-legend", h.Partials.MapLegend)
		r.Get("/map-legend-default", h.Partials.MapLegendDefault)
		r.Get("/map-search", h.Partials.MapSearch)
		r.Get("/item/{id}/price-history", h.Partials.ItemPriceHistory)
		r.Get("/item/{id}/reviews", h.Partials.ItemReviews)
		r.Post("/item/{id}/reviews", h.Partials.ItemReviewSubmit)
		r.Post("/wishlists/render", h.Partials.WishlistsRender)
		r.Post("/wishlists/detail", h.Partials.WishlistDetailRender)
		r.Post("/wishlists/picker", h.Partials.WishlistPickerRender)
		r.Post("/receipts/render", h.Partials.ReceiptsRender)
		r.Post("/receipts/detail", h.Partials.ReceiptDetailRender)
	})

	// Admin portal
	r.Route("/admin", func(r chi.Router) {
		r.Get("/login", h.Admin.LoginPage)
		r.Post("/login", h.Admin.LoginSubmit)
		r.Post("/logout", h.Admin.Logout)

		// Protected admin routes
		r.Group(func(r chi.Router) {
			r.Use(h.Auth.RequireAdmin)

			r.Get("/", h.Admin.Dashboard)
			r.Get("/dashboard", h.Admin.Dashboard)

			// Inventory
			r.Get("/inventory", h.Admin.Inventory)
			r.Get("/inventory/search", h.Admin.InventorySearch)
			r.Get("/inventory/new", h.Admin.InventoryNewForm)
			r.Get("/inventory/{id}", h.Admin.InventoryEditForm)
			r.Post("/inventory", h.Admin.InventoryCreate)
			r.Put("/inventory/{id}", h.Admin.InventoryUpdate)
			r.Delete("/inventory/{id}", h.Admin.InventoryDelete)

			// Promos
			r.Get("/promos", h.Admin.Promos)
			r.Patch("/promos/{id}", h.Admin.PromoToggle)

			// Map
			r.Get("/map", h.Admin.MapEditor)
			r.Put("/map", h.Admin.MapSave)

			// Recipes
			r.Get("/recipes", h.Admin.Recipes)

			// Users
			r.Get("/users", h.Admin.Users)
			r.Patch("/users/{id}/role", h.Admin.UserRole)

			// Preview
			r.Get("/preview", h.Admin.Preview)
		})
	})

	// JSON API
	r.Route("/api", func(r chi.Router) {
		r.Get("/health", h.API.Health)
		r.Get("/setup/status", h.API.SetupStatus)
		r.Get("/items/barcode/{barcode}", h.API.ItemByBarcode)
	})

	return r
}
