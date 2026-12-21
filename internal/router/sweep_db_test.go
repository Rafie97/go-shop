package router

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/guestid"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
	"github.com/rafa/go-shop/internal/testhttp"
)

// newSweepRouter returns the handlers, the raw router (for walking), a strict
// handler wrapper and the test database pool.
func newSweepRouter(t *testing.T) (*handlers.Handlers, http.Handler, http.Handler, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	cfg := &config.Config{
		ListenAddr:    ":0",
		StaticDir:     "../../static",
		SessionExpiry: time.Hour,
		RateLimits:    config.DefaultRateLimits(),
	}
	svc := services.New(pool)
	h := handlers.New(svc, cfg, pool)
	key, err := guestid.LoadOrCreate(context.Background(), pool)
	if err != nil {
		t.Fatalf("loading guest key: %v", err)
	}
	h.Auth.Devices = auth.NewDeviceCookies(key, cfg.SecureCookies())
	h.Auth.SetAppKey(key)
	raw := New(h, guestid.New(key, cfg.SecureCookies()))
	return h, raw, testhttp.Strict(t, raw), pool
}

type sweepRoute struct {
	method  string
	pattern string
}

func collectRoutes(t *testing.T, r http.Handler) []sweepRoute {
	t.Helper()
	var routes []sweepRoute
	err := chi.Walk(r.(chi.Routes), func(method, route string, handler http.Handler, mw ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/static/") {
			return nil
		}
		routes = append(routes, sweepRoute{method: method, pattern: route})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].pattern == routes[j].pattern {
			return routes[i].method < routes[j].method
		}
		return routes[i].pattern < routes[j].pattern
	})
	return routes
}

var pathParam = regexp.MustCompile(`\{[^}]+\}`)

func concretePath(pattern, value string) string {
	return pathParam.ReplaceAllString(pattern, value)
}

func sweepRequest(r http.Handler, method, path string, body []byte, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "session", Value: token})
	}
	req.RemoteAddr = "192.168.1.50:4000"
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func checkSecurityHeaders(t *testing.T, label string, rec *httptest.ResponseRecorder) {
	t.Helper()
	for _, name := range []string{
		"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options",
		"Referrer-Policy", "Permissions-Policy",
	} {
		if rec.Header().Get(name) == "" {
			t.Errorf("%s: response is missing %s", label, name)
		}
	}
}

// newSchemaDigester returns a function that hashes every row of every table
// in the test schema in one query.
func newSchemaDigester(t *testing.T, pool *pgxpool.Pool) func() string {
	t.Helper()
	ctx := context.Background()
	rows, err := pool.Query(ctx, `SELECT tablename FROM pg_tables WHERE schemaname = current_schema() ORDER BY tablename`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	parts := make([]string, 0, len(tables))
	for _, table := range tables {
		parts = append(parts, fmt.Sprintf(
			`SELECT '%s' AS t, md5(COALESCE(string_agg(x::text, E'\n' ORDER BY x::text), '')) AS h FROM %s x`,
			table, pgx.Identifier{table}.Sanitize()))
	}
	query := strings.Join(parts, " UNION ALL ") + " ORDER BY 1"

	return func() string {
		rows, err := pool.Query(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var b strings.Builder
		for rows.Next() {
			var table, hash string
			if err := rows.Scan(&table, &hash); err != nil {
				t.Fatal(err)
			}
			b.WriteString(table + "=" + hash + ";")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
}

// TestPublicRoutesHandleBadInputWithoutServerErrors walks every public route
// and checks the security headers and that no request with a bad path value,
// an empty body, a huge body or invalid UTF-8 returns 5xx.
func TestPublicRoutesHandleBadInputWithoutServerErrors(t *testing.T) {
	h, raw, strict, _ := newSweepRouter(t)
	seedOwner(t, h)

	hugeBody := []byte(strings.Repeat("a", (1<<20)+1024))
	invalidUTF8 := []byte{0xff, 0xfe, '=', 0xff, '&', 0xfd}

	for _, rt := range collectRoutes(t, raw) {
		if strings.HasPrefix(rt.pattern, "/admin") {
			continue
		}
		label := rt.method + " " + rt.pattern
		path := concretePath(rt.pattern, "bad-id")

		rec := sweepRequest(strict, rt.method, path, nil, "")
		checkSecurityHeaders(t, label+" bad id", rec)
		if rec.Code >= 500 {
			t.Errorf("%s with a bad path value returned %d: %s", label, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		if rt.method == http.MethodGet {
			continue
		}
		for name, body := range map[string][]byte{"empty": nil, "huge": hugeBody, "invalid UTF-8": invalidUTF8} {
			rec := sweepRequest(strict, rt.method, path, body, "")
			checkSecurityHeaders(t, label+" "+name, rec)
			if rec.Code >= 500 {
				t.Errorf("%s with a %s body returned %d: %s", label, name, rec.Code, strings.TrimSpace(rec.Body.String()))
			}
		}
	}
}

// TestAdminGetRoutesHandleBadInputAndLoginRedirects walks the staff GET routes
// and checks that a bad path value never returns 5xx, the security headers are
// present, and a request without a session redirects to login.
func TestAdminGetRoutesHandleBadInputAndLoginRedirects(t *testing.T) {
	h, raw, strict, _ := newSweepRouter(t)
	ownerID := seedOwner(t, h)
	token := mustSession(t, h, ownerID)

	for _, rt := range collectRoutes(t, raw) {
		if !strings.HasPrefix(rt.pattern, "/admin") || rt.method != http.MethodGet {
			continue
		}
		label := rt.method + " " + rt.pattern
		path := concretePath(rt.pattern, "bad-id")
		authToken := ""
		if rt.pattern != "/admin/login" {
			authToken = token
		}
		rec := sweepRequest(strict, rt.method, path, nil, authToken)
		checkSecurityHeaders(t, label, rec)
		if rec.Code >= 500 {
			t.Errorf("%s with a bad path value returned %d: %s", label, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		if rt.pattern != "/admin/login" {
			rec := sweepRequest(strict, rt.method, path, nil, "")
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
				t.Errorf("%s without a session: status=%d location=%q, want redirect to /admin/login",
					label, rec.Code, rec.Header().Get("Location"))
			}
		}
	}
}

// sweepAdminMutations walks the staff mutation routes selected by want and
// checks the security headers, that a bad path value or an empty, huge or
// invalid UTF-8 body never returns 5xx, and that no session redirects to login.
func sweepAdminMutations(t *testing.T, want func(string) bool) {
	t.Helper()
	h, raw, strict, _ := newSweepRouter(t)
	// Bad login inputs should not wait out real failure delays in a sweep.
	h.Auth.LoginGuard = auth.NewLoginGuard(4, 3, 5, time.Millisecond, 2*time.Millisecond)
	ownerID := seedOwner(t, h)
	token := mustSession(t, h, ownerID)

	hugeBody := []byte(strings.Repeat("a", (1<<20)+1024))
	invalidUTF8 := []byte{0xff, 0xfe, '=', 0xff, '&', 0xfd}

	for _, rt := range collectRoutes(t, raw) {
		if !strings.HasPrefix(rt.pattern, "/admin") || rt.method == http.MethodGet || !want(rt.pattern) {
			continue
		}
		label := rt.method + " " + rt.pattern
		path := concretePath(rt.pattern, "bad-id")
		authToken := token
		if rt.pattern == "/admin/login" || rt.pattern == "/admin/logout" {
			authToken = ""
		}

		rec := sweepRequest(strict, rt.method, path, nil, authToken)
		checkSecurityHeaders(t, label+" bad id", rec)
		if rec.Code >= 500 {
			t.Errorf("%s with a bad path value returned %d: %s", label, rec.Code, strings.TrimSpace(rec.Body.String()))
		}
		if rt.pattern != "/admin/login" {
			rec := sweepRequest(strict, rt.method, path, nil, "")
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
				t.Errorf("%s without a session: status=%d location=%q, want redirect to /admin/login",
					label, rec.Code, rec.Header().Get("Location"))
			}
		}
		for name, body := range map[string][]byte{"empty": nil, "huge": hugeBody, "invalid UTF-8": invalidUTF8} {
			rec := sweepRequest(strict, rt.method, path, body, authToken)
			checkSecurityHeaders(t, label+" "+name, rec)
			if rec.Code >= 500 {
				t.Errorf("%s with a %s body returned %d: %s", label, name, rec.Code, strings.TrimSpace(rec.Body.String()))
			}
		}
	}
}
// adminMutationGroups split the staff mutation sweep by area so each test
// stays within the time limit. Every admin mutation route must match one.
var adminMutationGroups = [][]string{
	{"/admin/inventory", "/admin/promos", "/admin/map", "/admin/recipes"},
	{"/admin/users", "/admin/roles"},
	{"/admin/orders", "/admin/reviews"},
	{"/admin/login", "/admin/logout"},
	{"/admin/password"},
	{"/admin/authenticator"},
	{"/admin/bitcoin"},
}

func matchPrefixes(prefixes []string) func(string) bool {
	return func(p string) bool {
		for _, prefix := range prefixes {
			if strings.HasPrefix(p, prefix) {
				return true
			}
		}
		return false
	}
}

func TestAdminCatalogMutationRoutesHandleBadInput(t *testing.T) {
	sweepAdminMutations(t, matchPrefixes(adminMutationGroups[0]))
}

func TestAdminStaffMutationRoutesHandleBadInput(t *testing.T) {
	sweepAdminMutations(t, matchPrefixes(adminMutationGroups[1]))
}

func TestAdminOrderAndReviewMutationRoutesHandleBadInput(t *testing.T) {
	sweepAdminMutations(t, matchPrefixes(adminMutationGroups[2]))
}

func TestAdminLoginMutationRoutesHandleBadInput(t *testing.T) {
	sweepAdminMutations(t, matchPrefixes(adminMutationGroups[3]))
}

func TestAdminPasswordMutationRoutesHandleBadInput(t *testing.T) {
	sweepAdminMutations(t, matchPrefixes(adminMutationGroups[4]))
}

func TestAdminAuthenticatorMutationRoutesHandleBadInput(t *testing.T) {
	sweepAdminMutations(t, matchPrefixes(adminMutationGroups[5]))
}

func TestAdminBitcoinMutationRoutesHandleBadInput(t *testing.T) {
	sweepAdminMutations(t, matchPrefixes(adminMutationGroups[6]))
}

// TestEveryGetRouteLeavesTheDatabaseUnchanged walks every GET route with a
// real owner session where needed and fails if any table changes.
func TestEveryGetRouteLeavesTheDatabaseUnchanged(t *testing.T) {
	h, raw, strict, pool := newSweepRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	token := mustSession(t, h, ownerID)

	item, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Apples", Barcode: "111", Price: 2})
	if err != nil {
		t.Fatal(err)
	}
	digest := newSchemaDigester(t, pool)

	for _, rt := range collectRoutes(t, raw) {
		if rt.method != http.MethodGet {
			continue
		}
		value := item.ID.String()
		if strings.Contains(rt.pattern, "{barcode}") {
			value = "111"
		}
		path := concretePath(rt.pattern, value)
		authToken := ""
		if strings.HasPrefix(path, "/admin") && !strings.HasPrefix(path, "/admin/login") {
			authToken = token
		}
		label := rt.method + " " + rt.pattern

		before := digest()
		rec := sweepRequest(strict, rt.method, path, nil, authToken)
		after := digest()

		checkSecurityHeaders(t, label, rec)
		if rec.Code >= 500 {
			t.Errorf("%s returned %d", label, rec.Code)
		}
		if before != after {
			t.Errorf("%s changed the database on GET", label)
		}
	}
}
