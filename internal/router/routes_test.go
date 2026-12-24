package router

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/guestid"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/services"
)

// adminExceptionRoutes need no permission check: login, logout, the signed-in
// password and authenticator pages, and /admin, which sends staff to a page
// they may open. Self-service routes still require a valid session.
var adminExceptionRoutes = map[string]bool{
	"GET /admin":                             true,
	"GET /admin/login":                       true,
	"POST /admin/login":                      true,
	"POST /admin/logout":                     true,
	"GET /admin/password":                    true,
	"POST /admin/password":                   true,
	"GET /admin/authenticator":               true,
	"POST /admin/authenticator/start":        true,
	"POST /admin/authenticator/confirm":      true,
	"POST /admin/authenticator/recovery-codes": true,
}

// TestEveryAdminRouteHasOneCheck fails when an admin route has no row in
// adminRoutes() or names something other than exactly one permission/owner
// check.
func TestEveryAdminRouteHasOneCheck(t *testing.T) {
	seen := map[string]bool{}
	for _, rt := range adminRoutes() {
		key := rt.method + " " + rt.pattern
		if seen[key] {
			t.Fatalf("duplicate admin route %s", key)
		}
		seen[key] = true
		if rt.handler == nil {
			t.Fatalf("%s has no handler", key)
		}
		hasPerm := rt.perm != ""
		if hasPerm == rt.owner {
			t.Fatalf("%s must name exactly one check (perm=%q owner=%v)", key, rt.perm, rt.owner)
		}
		if hasPerm && !auth.ValidPermission(rt.perm) {
			t.Fatalf("%s names unknown permission %q", key, rt.perm)
		}
	}

	cfg := &config.Config{SessionExpiry: time.Hour, RateLimits: config.DefaultRateLimits()}
	h := handlers.New(services.New(nil), cfg, nil)
	r := New(h, guestid.New(make([]byte, 32), false))

	registered := map[string]bool{}
	err := chi.Walk(r.(chi.Routes), func(method, route string, handler http.Handler, middlewares ...func(http.Handler) http.Handler) error {
		norm := strings.TrimSuffix(route, "/")
		if norm == "" {
			norm = "/"
		}
		if norm != "/admin" && !strings.HasPrefix(norm, "/admin/") {
			return nil
		}
		registered[method+" "+norm] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	for key := range registered {
		if adminExceptionRoutes[key] {
			continue
		}
		if !adminSpecExists(key) {
			t.Fatalf("admin route %s has no permission check: add a row for it in adminRoutes()", key)
		}
	}
	for _, rt := range adminRoutes() {
		full := "/admin" + rt.pattern
		if rt.pattern == "/" {
			full = "/admin"
		}
		if key := rt.method + " " + full; !registered[key] {
			t.Fatalf("adminRoutes() lists %s but the router does not register it", key)
		}
	}
	for key := range adminExceptionRoutes {
		if !registered[key] {
			t.Fatalf("expected exception route %s is not registered", key)
		}
	}
}

func adminSpecExists(key string) bool {
	method, path, ok := strings.Cut(key, " ")
	if !ok {
		return false
	}
	for _, rt := range adminRoutes() {
		full := "/admin" + rt.pattern
		if rt.pattern == "/" {
			full = "/admin"
		}
		if rt.method == method && full == path {
			return true
		}
	}
	return false
}
