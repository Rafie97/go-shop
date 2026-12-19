package router

import (
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/rafa/go-shop/internal/guestid"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/reqinfo"
)

// noDirListing hides directories from the static file server so /static/ and
// /static/css/ return 404 instead of a file listing.
type noDirListing struct {
	fs http.FileSystem
}

func (n noDirListing) Open(name string) (http.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.IsDir() {
		f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}

// noCache makes browsers revalidate HTML and static assets on every load, so a
// rebuilt container never keeps serving stale JS/CSS from cache.
func noCache(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		next.ServeHTTP(w, r)
	})
}

// alwaysFresh drops conditional request headers so static files are always
// sent in full. File names are not hashed and Nix store files all carry
// mtime 1, so If-Modified-Since would answer 304 for a changed file after an
// upgrade. Static assets are small and served over the LAN.
func alwaysFresh(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("If-Modified-Since")
		r.Header.Del("If-None-Match")
		r.Header.Del("If-Range")
		next.ServeHTTP(w, r)
	})
}

// requestLog logs one line per request with the real client IP (from
// reqinfo, so it must run after reqinfo.Middleware): behind a trusted proxy
// that is the shopper's address, not the proxy's. Deployments check it from
// two devices to confirm per-client rate limits work.
func requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		defer func() {
			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			client := "-"
			if ip := reqinfo.Get(r.Context()).ClientIP; ip.IsValid() {
				client = ip.String()
			}
			log.Printf("%s %s %d %dB %s client=%s peer=%s", r.Method, r.URL.Path, status, ww.BytesWritten(), time.Since(start).Round(time.Microsecond), client, r.RemoteAddr)
		}()
		next.ServeHTTP(ww, r)
	})
}

// securityHeaders sets the browser hardening headers on every response. The
// CSP forbids inline scripts and event handlers (script-src 'self'); behaviour
// lives in static/js and is hooked up with data-* attributes. Same-origin
// framing stays allowed for the /admin/preview device iframe.
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: https: http:; media-src 'self' blob: mediastream:; connect-src 'self'; font-src 'self'; frame-src 'self'; frame-ancestors 'self'; form-action 'self'; base-uri 'self'; object-src 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(self), microphone=(), geolocation=()")
		next.ServeHTTP(w, r)
	})
}

// isAdminPath reports whether path is under /admin or /setup.
func isAdminPath(path string) bool {
	for _, prefix := range []string{"/admin", "/setup"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

func New(h *handlers.Handlers, guest *guestid.Signer) http.Handler {
	r := chi.NewRouter()

	// redirectToPublicURL sends requests for any other origin to the canonical
	// PUBLIC_URL when it is configured (HTTPS deployments). Health checks are
	// exempt so local monitoring keeps working.
	redirectToPublicURL := func(public *url.URL) func(http.Handler) http.Handler {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/health" {
					next.ServeHTTP(w, r)
					return
				}
				info := reqinfo.Get(r.Context())
				if strings.EqualFold(info.Scheme, public.Scheme) && strings.EqualFold(info.Host, public.Host) {
					next.ServeHTTP(w, r)
					return
				}
				http.Redirect(w, r, public.String()+r.URL.RequestURI(), http.StatusPermanentRedirect)
			})
		}
	}

	// Until an admin exists, every request (except setup, static files and the
	// API) is sent to /setup so a fresh install cannot be used before setup.
	requireSetup := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			if strings.HasPrefix(path, "/setup") ||
				strings.HasPrefix(path, "/static/") ||
				strings.HasPrefix(path, "/api/") {
				next.ServeHTTP(w, r)
				return
			}
			complete, err := h.Services.Setup.IsComplete(r.Context())
			if err != nil {
				http.Error(w, "Failed to check setup status", http.StatusInternalServerError)
				return
			}
			if !complete {
				http.Redirect(w, r, "/setup", http.StatusSeeOther)
				return
			}
			next.ServeHTTP(w, r)
		})
	}

	// restrictAdmin hides /admin and /setup from client IPs outside
	// ADMIN_ALLOWED_NETWORKS (404, as if the routes did not exist). The client
	// IP is the trusted-proxy-aware one from reqinfo. It only helps when staff
	// and shoppers are on different networks.
	restrictAdmin := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isAdminPath(r.URL.Path) && !h.Config.AdminAllowed(reqinfo.Get(r.Context()).ClientIP) {
				http.NotFound(w, r)
				return
			}
			next.ServeHTTP(w, r)
		})
	}

	const maxRequestBodyBytes = 1 << 20 // 1 MiB
	limitBody := func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
			}
			next.ServeHTTP(w, r)
		})
	}

	// Middleware
	r.Use(middleware.Recoverer)
	r.Use(securityHeaders)
	r.Use(middleware.Compress(5))
	r.Use(noCache)
	r.Use(reqinfo.Middleware(h.Config.TrustedProxies))
	r.Use(requestLog)
	r.Use(guest.Middleware)
	if h.Config.PublicURL != nil {
		r.Use(redirectToPublicURL(h.Config.PublicURL))
	}
	r.Use(restrictAdmin)
	r.Use(limitBody)
	r.Use(requireSetup)
	r.Use(h.Auth.SessionMiddleware)

	// Static files
	fileServer := http.FileServer(noDirListing{http.Dir(h.Config.StaticDir)})
	r.Handle("/static/*", http.StripPrefix("/static/", alwaysFresh(fileServer)))

	// Setup routes (only if not configured)
	r.Get("/setup", h.Pages.Setup)
	r.With(h.PublicPosts.HTTP).Post("/setup/admin", h.Pages.SetupCreateAdmin)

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
		r.With(h.PublicPosts.HTTP).Post("/cart/render", h.Partials.CartRender)
		r.With(h.OrderPosts.HTTP).Post("/cart/checkout", h.Partials.CartCheckout)
		r.Get("/map-legend", h.Partials.MapLegend)
		r.Get("/map-legend-default", h.Partials.MapLegendDefault)
		r.Get("/map-search", h.Partials.MapSearch)
		r.Get("/item/{id}/price-history", h.Partials.ItemPriceHistory)
		r.Get("/item/{id}/reviews", h.Partials.ItemReviews)
		r.With(h.ReviewPosts.HTTP).Post("/item/{id}/reviews", h.Partials.ItemReviewSubmit)
		r.With(h.PublicPosts.HTTP).Post("/wishlists/render", h.Partials.WishlistsRender)
		r.With(h.PublicPosts.HTTP).Post("/wishlists/detail", h.Partials.WishlistDetailRender)
		r.With(h.PublicPosts.HTTP).Post("/wishlists/picker", h.Partials.WishlistPickerRender)
		r.With(h.PublicPosts.HTTP).Post("/receipts/render", h.Partials.ReceiptsRender)
		r.With(h.PublicPosts.HTTP).Post("/receipts/detail", h.Partials.ReceiptDetailRender)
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
			r.Get("/recipes/new", h.Admin.RecipeNewForm)
			r.Get("/recipes/search-items", h.Admin.RecipeSearchItems)
			r.Get("/recipes/{id}", h.Admin.RecipeEditForm)
			r.Post("/recipes", h.Admin.RecipeCreate)
			r.Put("/recipes/{id}", h.Admin.RecipeUpdate)

			// Preview
			r.Get("/preview", h.Admin.Preview)

			// Customer orders (admins and managers).
			r.Get("/orders", h.Admin.Orders)
			r.Get("/orders/{id}", h.Admin.Order)
			r.Post("/orders/{id}/done", h.Admin.OrderDone)
			r.Post("/orders/{id}/cancel", h.Admin.OrderCancel)

			// Review moderation (admins and managers).
			r.Get("/reviews", h.Admin.Reviews)
			r.Post("/reviews/{id}/approve", h.Admin.ReviewApprove)
			r.Post("/reviews/{id}/delete", h.Admin.ReviewDelete)
			r.Post("/reviews/delete-selected", h.Admin.ReviewDeleteSelected)
			r.Post("/reviews/delete-pending", h.Admin.ReviewDeletePending)

			// Staff self-service (admins and managers).
			r.Get("/password", h.Admin.PasswordPage)
			r.Post("/password", h.Admin.PasswordChange)

			// Users and roles are admin-only; managers keep everything above.
			r.Group(func(r chi.Router) {
				r.Use(h.Auth.RequireAdminRole)

				r.Get("/users", h.Admin.Users)
				r.Post("/users", h.Admin.UserCreate)
				r.Patch("/users/{id}/role", h.Admin.UserRole)
				r.Post("/users/{id}/password", h.Admin.UserResetPassword)
				r.Post("/users/{id}/disable", h.Admin.UserDisable)
				r.Post("/users/{id}/enable", h.Admin.UserEnable)
			})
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
