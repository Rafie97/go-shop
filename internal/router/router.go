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
	"github.com/rafa/go-shop/internal/auth"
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

// adminRoute is one protected admin route and the single check that guards it:
// a permission name, or owner only. Patterns are relative to /admin.
type adminRoute struct {
	method  string
	pattern string
	perm    string
	owner   bool
	handler func(h *handlers.Handlers) http.HandlerFunc
}

// adminRoutes lists every protected admin route. Each one names exactly one
// permission or the owner check, and a test fails when a route is missing from
// this table. Login, logout, the signed-in password page and /admin itself
// (which sends staff to a page they may open) are the only routes outside it.
func adminRoutes() []adminRoute {
	return []adminRoute{
		{"GET", "/dashboard", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Dashboard }},

		// Inventory
		{"GET", "/inventory", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Inventory }},
		{"GET", "/inventory/search", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.InventorySearch }},
		{"GET", "/inventory/new", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.InventoryNewForm }},
		{"GET", "/inventory/{id}", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.InventoryEditForm }},
		{"POST", "/inventory", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.InventoryCreate }},
		{"PUT", "/inventory/{id}", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.InventoryUpdate }},
		{"DELETE", "/inventory/{id}", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.InventoryDelete }},

		// Promos
		{"GET", "/promos", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Promos }},
		{"PATCH", "/promos/{id}", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.PromoToggle }},

		// Map
		{"GET", "/map", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.MapEditor }},
		{"PUT", "/map", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.MapSave }},

		// Recipes
		{"GET", "/recipes", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Recipes }},
		{"GET", "/recipes/new", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RecipeNewForm }},
		{"GET", "/recipes/search-items", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RecipeSearchItems }},
		{"GET", "/recipes/{id}", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RecipeEditForm }},
		{"POST", "/recipes", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RecipeCreate }},
		{"PUT", "/recipes/{id}", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RecipeUpdate }},

		// Preview
		{"GET", "/preview", auth.PermItems, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Preview }},

		// Bitcoin. Any admin with the emergency permission may open the page
		// and turn bitcoin off; only the owner (with an authenticator) sets
		// the address, confirms the test payment or turns it back on.
		{"GET", "/bitcoin", auth.PermBitcoinOff, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Bitcoin }},
		{"POST", "/bitcoin/off", auth.PermBitcoinOff, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.BitcoinOff }},
		{"POST", "/bitcoin/address", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.BitcoinAddress }},
		{"POST", "/bitcoin/test", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.BitcoinTest }},
		{"POST", "/bitcoin/test-paid", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.BitcoinTestPaid }},
		{"POST", "/bitcoin/on", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.BitcoinOn }},

		// Customer orders
		{"GET", "/orders", auth.PermOrders, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Orders }},
		{"GET", "/orders/{id}", auth.PermOrders, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Order }},
		{"POST", "/orders/{id}/done", auth.PermOrders, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.OrderDone }},
		{"POST", "/orders/{id}/cancel", auth.PermOrders, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.OrderCancel }},

		// Review moderation
		{"GET", "/reviews", auth.PermReviews, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Reviews }},
		{"POST", "/reviews/{id}/approve", auth.PermReviews, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.ReviewApprove }},
		{"POST", "/reviews/{id}/delete", auth.PermReviews, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.ReviewDelete }},
		{"POST", "/reviews/delete-selected", auth.PermReviews, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.ReviewDeleteSelected }},
		{"POST", "/reviews/delete-pending", auth.PermReviews, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.ReviewDeletePending }},

		// Staff management
		{"GET", "/users", auth.PermManageStaff, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Users }},
		{"POST", "/users", auth.PermManageStaff, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.UserCreate }},
		{"PATCH", "/users/{id}/role", auth.PermManageStaff, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.UserRole }},
		{"POST", "/users/{id}/password", auth.PermManageStaff, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.UserResetPassword }},
		{"POST", "/users/{id}/disable", auth.PermManageStaff, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.UserDisable }},
		{"POST", "/users/{id}/enable", auth.PermManageStaff, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.UserEnable }},

		// Roles and ownership: owner only, never a permission.
		{"GET", "/roles", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Roles }},
		{"POST", "/roles", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RoleCreate }},
		{"POST", "/roles/transfer", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RoleTransfer }},
		{"POST", "/roles/{id}", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RoleUpdate }},
		{"POST", "/roles/{id}/delete", "", true, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.RoleDelete }},

		// Activity log
		{"GET", "/activity", auth.PermActivityLog, false, func(h *handlers.Handlers) http.HandlerFunc { return h.Admin.Activity }},
	}
}

// sensitiveRouteKeys holds sensitive admin routes that are not owner-only
// mutations (those are covered automatically). A route listed here goes
// through the shared "confirm it's you" step.
var sensitiveRouteKeys = map[string]bool{}

// sensitiveRouteLabels gives the confirmation page a friendly action name.
var sensitiveRouteLabels = map[string]string{
	"POST /admin/roles":             "create a role and its permissions",
	"POST /admin/roles/{id}":        "change a role's name or permissions",
	"POST /admin/roles/{id}/delete": "delete a role",
	"POST /admin/roles/transfer":    "transfer ownership",
	"POST /bitcoin/address":         "change the bitcoin address",
	"POST /bitcoin/test":            "create a bitcoin test invoice",
	"POST /bitcoin/test-paid":       "confirm the bitcoin test payment",
	"POST /bitcoin/on":              "turn bitcoin on",
}

// requiresConfirm reports whether a protected admin route must go through the
// shared confirmation step: every owner-only mutation does, plus any route in
// sensitiveRouteKeys (for example a permission-guarded action on money or
// backups).
func requiresConfirm(rt adminRoute) bool {
	if rt.owner && rt.method != http.MethodGet {
		return true
	}
	return sensitiveRouteKeys[rt.method+" "+rt.pattern]
}

func confirmLabel(rt adminRoute) string {
	key := rt.method + " " + rt.pattern
	if label, ok := sensitiveRouteLabels[key]; ok {
		return label
	}
	return key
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

	// Coming back from the reset-owner command on the server. The token is in
	// the URL fragment, so it never reaches the request log.
	r.Get("/reset-owner", h.Pages.ResetOwnerPage)
	r.With(h.PublicPosts.HTTP).Post("/reset-owner", h.Pages.ResetOwnerSubmit)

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

		// Lightning payment: the random order ID is the permission to pay it.
		r.With(h.PaymentPosts.HTTP).Post("/orders/{id}/pay", h.Partials.OrderPay)
		r.Get("/orders/{id}/payment", h.Partials.OrderPayment)
	})

	// Admin portal. Login and logout are open; /admin, the password page and the
	// authenticator page need only a session; every other route names one
	// permission or the owner check. Owner-only mutations are wrapped with the
	// shared "confirm it's you" step.
	r.Route("/admin", func(r chi.Router) {
		r.Get("/login", h.Admin.LoginPage)
		r.Post("/login", h.Admin.LoginSubmit)
		r.Post("/logout", h.Admin.Logout)

		r.Group(func(r chi.Router) {
			r.Use(h.Auth.RequireSession)
			r.Get("/", h.Admin.Home)
			r.Get("/password", h.Admin.PasswordPage)
			r.Post("/password", h.Admin.PasswordChange)
			r.Get("/authenticator", h.Admin.AuthenticatorPage)
			r.Post("/authenticator/start", h.Admin.ConfirmRequired("link or replace your authenticator app", h.Admin.AuthenticatorStart))
			r.Post("/authenticator/confirm", h.Admin.AuthenticatorConfirm)
			r.Post("/authenticator/recovery-codes", h.Admin.ConfirmRequired("generate new recovery codes", h.Admin.AuthenticatorNewRecoveryCodes))
		})

		for _, rt := range adminRoutes() {
			handler := rt.handler(h)
			if requiresConfirm(rt) {
				handler = h.Admin.ConfirmRequired(confirmLabel(rt), handler)
			}
			if rt.owner {
				r.With(h.Auth.RequireOwner).Method(rt.method, rt.pattern, handler)
				continue
			}
			r.With(h.Auth.RequirePermission(rt.perm)).Method(rt.method, rt.pattern, handler)
		}
	})

	// JSON API
	r.Route("/api", func(r chi.Router) {
		r.Get("/health", h.API.Health)
		r.Get("/setup/status", h.API.SetupStatus)
		r.Get("/items/barcode/{barcode}", h.API.ItemByBarcode)
	})

	return r
}
