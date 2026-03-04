package router

import (
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/rafa/go-shop/internal/handlers"
)

func New(h *handlers.Handlers) http.Handler {
	r := chi.NewRouter()

	// Middleware
	r.Use(middleware.Logger)
	r.Use(middleware.Recoverer)
	r.Use(middleware.Compress(5))
	r.Use(h.Auth.SessionMiddleware)

	// Static files
	fileServer := http.FileServer(http.Dir("static"))
	r.Handle("/static/*", http.StripPrefix("/static/", fileServer))

	// Setup routes (only if not configured)
	r.Get("/setup", h.Pages.Setup)
	r.Post("/setup/admin", h.Pages.SetupCreateAdmin)

	// Auth routes
	r.Get("/login", h.Pages.Login)
	r.Post("/login", h.Pages.Login)
	r.Get("/register", h.Pages.Register)
	r.Post("/register", h.Pages.Register)
	r.Post("/logout", h.Pages.Logout)

	// Public pages (mobile app)
	r.Get("/", h.Pages.Home)
	r.Get("/scan", h.Pages.Scan)
	r.Get("/promo", h.Pages.Promo)
	r.Get("/map", h.Pages.Map)
	r.Get("/cart", h.Pages.Cart)
	r.Get("/account", h.Pages.Account)
	r.Get("/connect", h.Pages.Connect)

	// HTMX partials
	r.Route("/partials", func(r chi.Router) {
		r.Get("/scan-result", h.Partials.ScanResult)
		r.Post("/cart/add", h.Partials.CartAdd)
		r.Patch("/cart/{id}", h.Partials.CartUpdate)
		r.Delete("/cart/{id}", h.Partials.CartRemove)
		r.Delete("/cart/clear", h.Partials.CartClear)
		r.Get("/map-legend", h.Partials.MapLegend)
		r.Get("/map-legend-default", h.Partials.MapLegendDefault)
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
