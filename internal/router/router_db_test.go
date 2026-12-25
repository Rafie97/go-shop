package router_test

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/guestid"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/router"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
	"github.com/rafa/go-shop/internal/testhttp"
)

func newTestRouter(t *testing.T) (*handlers.Handlers, http.Handler) {
	t.Helper()
	return newTestRouterWith(t, nil)
}

// newTestRouterWith lets a test adjust the config before the router (and its
// config-dependent middleware) is built.
func newTestRouterWith(t *testing.T, adjust func(*config.Config)) (*handlers.Handlers, http.Handler) {
	t.Helper()
	h, r, _ := newTestRouterWithPool(t, adjust)
	return h, r
}

func newTestRouterWithPool(t *testing.T, adjust func(*config.Config)) (*handlers.Handlers, http.Handler, *pgxpool.Pool) {
	t.Helper()
	pool := testdb.New(t)
	cfg := &config.Config{
		ListenAddr:    ":0",
		StaticDir:     "../../static",
		SessionExpiry: time.Hour,
		RateLimits:    config.DefaultRateLimits(),
	}
	if adjust != nil {
		adjust(cfg)
	}
	svc := services.New(pool)
	h := handlers.New(svc, cfg, pool)
	key, err := guestid.LoadOrCreate(context.Background(), pool)
	if err != nil {
		t.Fatalf("loading guest key: %v", err)
	}
	h.Auth.Devices = auth.NewDeviceCookies(key, cfg.SecureCookies())
	h.Auth.SetAppKey(key)
	return h, testhttp.Strict(t, router.New(h, guestid.New(key, cfg.SecureCookies()))), pool
}

func postSetup(t *testing.T, r http.Handler, code, username string) *httptest.ResponseRecorder {
	t.Helper()
	form := url.Values{
		"setup_code":       {code},
		"username":         {username},
		"name":             {"Boss"},
		"email":            {""},
		"password":         {"password123"},
		"confirm_password": {"password123"},
	}
	req := httptest.NewRequest(http.MethodPost, "/setup/admin", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestSetupFlowGuardsAdminCreation(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()

	// Wrong setup code creates nothing.
	if rec := postSetup(t, r, "wrong-code", "boss"); rec.Code != http.StatusOK {
		t.Fatalf("wrong-code status = %d, want 200 form response", rec.Code)
	}
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(users) != 0 {
		t.Fatalf("wrong setup code created %d users", len(users))
	}

	// Correct setup code creates exactly one admin and redirects to login.
	rec := postSetup(t, r, h.Services.Setup.Code(), "boss")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("valid setup status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	users, _ = h.Services.Users.GetAll(ctx)
	if len(users) != 1 || !users[0].IsOwner || users[0].RoleName != auth.RoleAdmin {
		t.Fatalf("users after setup = %+v, want one owner in the Admin role", users)
	}

	// Once an admin exists, POST /setup/admin is rejected even with the code.
	rec = postSetup(t, r, h.Services.Setup.Code(), "intruder")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("post-setup status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	users, _ = h.Services.Users.GetAll(ctx)
	if len(users) != 1 {
		t.Fatalf("post-setup request created an extra user: %+v", users)
	}
}

func TestAdminLoginNotBlockedByIPFailures(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()

	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}

	// Small deterministic guard so the test is fast.
	h.Auth.LoginGuard = auth.NewLoginGuard(2, 3, 5, time.Millisecond, 5*time.Millisecond)

	login := func(username, password string) *httptest.ResponseRecorder {
		form := url.Values{"username": {username}, "password": {password}}
		req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "192.168.1.50:4000"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	// Failed attempts for another account from the same IP get the form back
	// (no hard per-IP 429).
	for i := 0; i < 5; i++ {
		if rec := login("someone-else", "wrong-password"); rec.Code != http.StatusOK {
			t.Fatalf("wrong login %d status = %d, want 200", i+1, rec.Code)
		}
	}

	// The correct staff login from that IP still succeeds.
	rec := login("boss", "password123")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("correct login status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	found := false
	for _, c := range rec.Result().Cookies() {
		if c.Name == "session" && c.Value != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("login did not set a session cookie")
	}
}

func TestLoginRejectsOverlongUsernameBeforeThrottle(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()

	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}

	longName := strings.Repeat("x", 101)
	// Put a large failure delay on that account; a rejected username must not
	// pay it.
	h.Auth.LoginGuard = auth.NewLoginGuard(2, 3, 5, 5*time.Second, 5*time.Second)
	attempt, err := h.Auth.LoginGuard.Acquire(ctx, longName, "192.168.1.60")
	if err != nil {
		t.Fatal(err)
	}
	attempt.Release(false)

	form := url.Values{"username": {longName}, "password": {"whatever123"}}
	req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = "192.168.1.60:4000"
	rec := httptest.NewRecorder()
	start := time.Now()
	r.ServeHTTP(rec, req)
	elapsed := time.Since(start)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 form response", rec.Code)
	}
	if elapsed > time.Second {
		t.Fatalf("overlong username went through the throttle (took %v)", elapsed)
	}
}

func TestReviewApproveRefusesStaleVersion(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()

	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil || len(users) != 1 {
		t.Fatalf("users = %v, err = %v", users, err)
	}
	adminSession, err := h.Auth.Sessions.Create(ctx, users[0].ID)
	if err != nil {
		t.Fatal(err)
	}

	item, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Barcode: "9990002"})
	if err != nil {
		t.Fatal(err)
	}
	author := uuid.New()
	if err := h.Services.Reviews.Upsert(ctx, item.ID, author, "Shopper", 5, "Great beans"); err != nil {
		t.Fatal(err)
	}
	list, _, err := h.Services.Reviews.ListPage(ctx, 0, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListAll = %v, err = %v", list, err)
	}
	seen := list[0].Review

	// Author edits the review after staff loaded the page.
	time.Sleep(10 * time.Millisecond)
	if err := h.Services.Reviews.Upsert(ctx, item.ID, author, "Shopper", 1, "Changed my mind"); err != nil {
		t.Fatal(err)
	}

	form := url.Values{"updated_at": {seen.UpdatedAt.UTC().Format(time.RFC3339Nano)}}
	req := httptest.NewRequest(http.MethodPost, "/admin/reviews/"+seen.ID.String()+"/approve", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "session", Value: adminSession.Token})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("stale approve status = %d, want 200 page with message", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "This review changed, please check it again.") {
		t.Fatal("stale approve should show the conflict message")
	}
	list, _, _ = h.Services.Reviews.ListPage(ctx, 0, 0)
	if list[0].Review.Approved {
		t.Fatal("stale approve must not publish the edited review")
	}
}

func TestSetupPasswordLengthAndAutocomplete(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()

	req := httptest.NewRequest(http.MethodGet, "/setup?step=2", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Count(rec.Body.String(), `autocomplete="new-password"`) < 2 {
		t.Fatalf("setup form should mark new passwords (status=%d)", rec.Code)
	}

	long := strings.Repeat("a", 73)
	form := url.Values{
		"setup_code":       {h.Services.Setup.Code()},
		"username":         {"boss"},
		"name":             {"Boss"},
		"email":            {""},
		"password":         {long},
		"confirm_password": {long},
	}
	req = httptest.NewRequest(http.MethodPost, "/setup/admin", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "at most 72 bytes") {
		t.Fatalf("overlong setup password status=%d body missing clear message", rec.Code)
	}
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil || len(users) != 0 {
		t.Fatalf("overlong setup password created users: %v, err=%v", users, err)
	}
}

func TestAccountFormsAndPasswordLimit(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()

	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil || len(users) != 1 {
		t.Fatalf("users = %v, err = %v", users, err)
	}
	session, err := h.Auth.Sessions.Create(ctx, users[0].ID)
	if err != nil {
		t.Fatal(err)
	}

	get := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "session", Value: token})
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	pw := get("/admin/password", session.Token)
	if pw.Code != http.StatusOK ||
		!strings.Contains(pw.Body.String(), `autocomplete="current-password"`) ||
		strings.Count(pw.Body.String(), `autocomplete="new-password"`) < 2 {
		t.Fatalf("password page autocomplete attributes missing (status=%d)", pw.Code)
	}

	change := url.Values{
		"current_password": {"not-the-current-password"},
		"new_password":     {"new-password123"},
		"confirm_password": {"new-password123"},
	}
	changeReq := httptest.NewRequest(http.MethodPost, "/admin/password", strings.NewReader(change.Encode()))
	changeReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	changeReq.AddCookie(&http.Cookie{Name: "session", Value: session.Token})
	failedChange := httptest.NewRecorder()
	r.ServeHTTP(failedChange, changeReq)
	if failedChange.Code != http.StatusOK ||
		!strings.Contains(failedChange.Body.String(), "Check your current password or sign in again.") {
		t.Fatalf("password change failure should tell staff what to try (status=%d)", failedChange.Code)
	}

	usersPage := get("/admin/users", session.Token)
	if usersPage.Code != http.StatusOK || !strings.Contains(usersPage.Body.String(), `autocomplete="new-password"`) {
		t.Fatalf("users page should mark new passwords (status=%d)", usersPage.Code)
	}

	loginPage := get("/admin/login", "")
	if loginPage.Code != http.StatusOK || !strings.Contains(loginPage.Body.String(), `autocomplete="current-password"`) {
		t.Fatalf("login page should mark the current password (status=%d)", loginPage.Code)
	}

	long := strings.Repeat("a", 73)
	form := url.Values{
		"username": {"newstaff"},
		"name":     {"New Staff"},
		"email":    {""},
		"password": {long},
		"role_id":  {auth.RoleManagerID.String()},
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/users", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "session", Value: session.Token})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "at most 72 bytes") {
		t.Fatalf("overlong staff password status=%d body missing clear message", rec.Code)
	}
	after, err := h.Services.Users.GetAll(ctx)
	if err != nil || len(after) != 1 {
		t.Fatalf("overlong password created a user: %v, err=%v", after, err)
	}
}

func TestRolePermissionsThroughRouter(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()

	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "admin", Password: "password123", Name: "Admin"}); err != nil {
		t.Fatal(err)
	}
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil || len(users) != 1 {
		t.Fatalf("users = %v err=%v", users, err)
	}
	owner := users[0]

	manager, err := h.Services.Users.CreateStaff(ctx, owner.ID, services.CreateStaffInput{
		Username: "manager",
		Password: "password123",
		Name:     "Manager",
		RoleID:   auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}

	ownerSession, err := h.Auth.Sessions.Create(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	managerSession, err := h.Auth.Sessions.Create(ctx, manager.ID)
	if err != nil {
		t.Fatal(err)
	}

	do := func(method, path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if token != "" {
			req.AddCookie(&http.Cookie{Name: "session", Value: token})
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	// Unauthenticated requests go to login.
	if rec := do(http.MethodGet, "/admin/users", ""); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("unauthenticated /admin/users status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Managers do not have manage_staff: users, roles and activity are refused.
	for _, path := range []string{"/admin/users", "/admin/roles", "/admin/activity"} {
		if rec := do(http.MethodGet, path, managerSession.Token); rec.Code != http.StatusForbidden {
			t.Fatalf("manager GET %s = %d, want 403", path, rec.Code)
		}
	}
	if rec := do(http.MethodPatch, "/admin/users/"+owner.ID.String()+"/role?role_id="+auth.RoleCashierID.String(), managerSession.Token); rec.Code != http.StatusForbidden {
		t.Fatalf("manager PATCH role = %d, want 403", rec.Code)
	}

	// Managers keep inventory, recipes, reviews, orders and their own password.
	for _, path := range []string{"/admin/inventory", "/admin/recipes", "/admin/reviews", "/admin/orders", "/admin/password"} {
		if rec := do(http.MethodGet, path, managerSession.Token); rec.Code != http.StatusOK {
			t.Fatalf("manager GET %s = %d, want 200", path, rec.Code)
		}
	}

	// The owner can view staff, roles and the activity log.
	for _, path := range []string{"/admin/users", "/admin/roles", "/admin/activity"} {
		if rec := do(http.MethodGet, path, ownerSession.Token); rec.Code != http.StatusOK {
			t.Fatalf("owner GET %s = %d, want 200", path, rec.Code)
		}
	}

	// The owner cannot be demoted, and the real reason is shown as a toast
	// while the row is re-rendered unchanged.
	recDemote := do(http.MethodPatch, "/admin/users/"+owner.ID.String()+"/role?role_id="+auth.RoleCashierID.String(), ownerSession.Token)
	if recDemote.Code != http.StatusOK {
		t.Fatalf("demoting owner = %d, want 200 row response", recDemote.Code)
	}
	if !strings.Contains(recDemote.Header().Get("HX-Trigger"), "owner cannot be disabled, demoted or removed") {
		t.Fatalf("demote response missing real reason toast: %q", recDemote.Header().Get("HX-Trigger"))
	}
	stillOwner, err := h.Services.Users.GetByID(ctx, owner.ID)
	if err != nil || !stillOwner.IsOwner {
		t.Fatalf("owner changed: %+v, err=%v", stillOwner, err)
	}

	// Promoting the manager works and ends that manager's sessions.
	if rec := do(http.MethodPatch, "/admin/users/"+manager.ID.String()+"/role?role_id="+auth.RoleAdminID.String(), ownerSession.Token); rec.Code != http.StatusOK {
		t.Fatalf("owner promoting manager = %d, want 200", rec.Code)
	}
	if rec := do(http.MethodGet, "/admin/inventory", managerSession.Token); rec.Code != http.StatusSeeOther {
		t.Fatalf("old manager session after promotion = %d, want redirect to login", rec.Code)
	}
}

func postLogin(r http.Handler, username, password, remoteAddr string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	form := url.Values{"username": {username}, "password": {password}}
	req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.RemoteAddr = remoteAddr
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func deviceCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if strings.HasPrefix(c.Name, auth.DeviceCookieName) && c.Value != "" {
			return c
		}
	}
	return nil
}

// Regression: one client flooding an account with parallel wrong guesses used
// to keep its per-account queue full so every correct login got a 429. A
// browser that already logged in (staff device cookie) must still get in
// quickly, from another IP and from the attacker's own IP.
func TestKnownDeviceLoginSurvivesGuessFlood(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()
	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	// Production settings for the guard.
	h.Auth.LoginGuard = auth.NewLoginGuard(4, 3, 5, 500*time.Millisecond, 8*time.Second)

	const attacker = "192.168.1.66:5000"
	const staffIP = "192.168.1.20:5000"

	first := postLogin(r, "boss", "password123", staffIP)
	dev := deviceCookie(first)
	if first.Code != http.StatusSeeOther || dev == nil {
		t.Fatalf("first login status=%d device cookie=%v", first.Code, dev)
	}
	if dev.Path != "/admin" || !dev.HttpOnly || dev.SameSite != http.SameSiteStrictMode {
		t.Fatalf("device cookie attributes = %+v", dev)
	}

	floodCtx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	var busy atomic.Int64
	// More parallel guesses than the account queue (1 + 3) holds, so the
	// queue stays full and extra attempts are refused.
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for floodCtx.Err() == nil {
				if rec := postLogin(r, "boss", "wrong-guess", attacker); rec.Code == http.StatusTooManyRequests {
					busy.Add(1)
					time.Sleep(2 * time.Millisecond)
				}
			}
		}()
	}
	t.Cleanup(func() { stop(); wg.Wait() })
	time.Sleep(300 * time.Millisecond)

	// Without the device cookie the flooded account is unavailable: the
	// correct password is refused (queue full) or would wait past 2s. This
	// proves the flood reproduces the original lockout.
	start := time.Now()
	if rec := postLogin(r, "boss", "password123", staffIP); rec.Code == http.StatusSeeOther && time.Since(start) < 2*time.Second {
		t.Fatalf("unknown-device login got through the flood in %v; the test is not exercising the lockout", time.Since(start))
	}

	for _, ip := range []string{staffIP, attacker} {
		for i := 0; i < 10; i++ {
			start := time.Now()
			rec := postLogin(r, "boss", "password123", ip, dev)
			elapsed := time.Since(start)
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
				t.Fatalf("known-device login %d from %s: status=%d body=%q", i+1, ip, rec.Code, rec.Body.String())
			}
			if elapsed > 2*time.Second {
				t.Fatalf("known-device login %d from %s took %v", i+1, ip, elapsed)
			}
			if c := deviceCookie(rec); c != nil {
				dev = c
			}
		}
	}
	if busy.Load() == 0 {
		t.Fatal("flood never filled the account queue; the test is not exercising the lockout")
	}
}

// A device cookie is not a password and is invalidated by a password reset,
// by disabling the account, and by being presented for another username.
func TestDeviceCookieInvalidation(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()
	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ownerID uuid.UUID
	for _, u := range users {
		if u.IsOwner {
			ownerID = u.ID
		}
	}
	mia, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{Username: "mia", Password: "password123", Name: "Mia", RoleID: auth.RoleManagerID})
	if err != nil {
		t.Fatal(err)
	}
	miaID := mia.ID

	rec := postLogin(r, "mia", "password123", "192.168.1.30:1")
	dev := deviceCookie(rec)
	if dev == nil {
		t.Fatal("no device cookie after login")
	}
	known := func(username string) bool {
		req := httptest.NewRequest(http.MethodPost, "/admin/login", nil)
		req.AddCookie(dev)
		_, ok := h.Auth.KnownDevice(ctx, req, username)
		return ok
	}
	if !known("mia") {
		t.Fatal("fresh device cookie not recognised")
	}
	if known("boss") {
		t.Fatal("mia's device cookie recognised for boss")
	}
	// The cookie alone never logs in.
	if rec := postLogin(r, "mia", "wrong-password", "192.168.1.30:1", dev); rec.Code == http.StatusSeeOther {
		t.Fatal("device cookie with a wrong password logged in")
	}

	if err := h.Services.Users.ResetPassword(ctx, ownerID, miaID, "newpassword1"); err != nil {
		t.Fatal(err)
	}
	if known("mia") {
		t.Fatal("device cookie still valid after password reset")
	}

	rec = postLogin(r, "mia", "newpassword1", "192.168.1.30:1")
	dev = deviceCookie(rec)
	if dev == nil || !known("mia") {
		t.Fatal("re-login did not issue a valid device cookie")
	}
	if err := h.Services.Users.SetDisabled(ctx, ownerID, miaID, true); err != nil {
		t.Fatal(err)
	}
	if err := h.Services.Users.SetDisabled(ctx, ownerID, miaID, false); err != nil {
		t.Fatal(err)
	}
	if known("mia") {
		t.Fatal("device cookie still valid after the account was disabled")
	}

	// A shared store computer keeps one device cookie per staff member, so
	// a later login by someone else does not forget the earlier one.
	miaRec := postLogin(r, "mia", "newpassword1", "192.168.1.30:1")
	bossRec := postLogin(r, "boss", "password123", "192.168.1.30:1")
	miaDev, bossDev := deviceCookie(miaRec), deviceCookie(bossRec)
	if miaDev == nil || bossDev == nil || miaDev.Name == bossDev.Name {
		t.Fatalf("per-user device cookies: mia=%v boss=%v", miaDev, bossDev)
	}
	req := httptest.NewRequest(http.MethodPost, "/admin/login", nil)
	req.AddCookie(miaDev)
	req.AddCookie(bossDev)
	if _, ok := h.Auth.KnownDevice(ctx, req, "mia"); !ok {
		t.Fatal("mia not recognised on a browser that also holds boss's cookie")
	}
	if _, ok := h.Auth.KnownDevice(ctx, req, "boss"); !ok {
		t.Fatal("boss not recognised on a browser that also holds mia's cookie")
	}
	// A valid cookie copied under another user's cookie name is ignored.
	swapped := &http.Cookie{Name: bossDev.Name, Value: miaDev.Value}
	req = httptest.NewRequest(http.MethodPost, "/admin/login", nil)
	req.AddCookie(swapped)
	if _, ok := h.Auth.KnownDevice(ctx, req, "mia"); ok {
		t.Fatal("device cookie accepted under the wrong cookie name")
	}
}

// ADMIN_ALLOWED_NETWORKS hides /admin and /setup (404) from clients outside
// it, judged by the trusted-proxy client IP, and leaves shopper pages alone.
func TestAdminAllowedNetworks(t *testing.T) {
	h, r := newTestRouterWith(t, func(cfg *config.Config) {
		cfg.AdminAllowedNetworks = []netip.Prefix{netip.MustParsePrefix("10.0.10.0/24")}
		cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	})
	ctx := context.Background()
	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}

	get := func(path, remote, xff string) int {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = remote
		if xff != "" {
			req.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec.Code
	}

	for _, path := range []string{"/admin/login", "/admin", "/admin/users", "/setup", "/reset-owner"} {
		if code := get(path, "192.168.1.50:1000", ""); code != http.StatusNotFound {
			t.Fatalf("%s from shopper network = %d, want 404", path, code)
		}
		if code := get(path, "10.0.10.20:1000", ""); code == http.StatusNotFound {
			t.Fatalf("%s from staff network = 404", path)
		}
	}
	// Through the trusted proxy the forwarded client IP decides.
	if code := get("/admin/login", "127.0.0.1:1000", "192.168.1.50"); code != http.StatusNotFound {
		t.Fatalf("proxied shopper /admin/login = %d, want 404", code)
	}
	if code := get("/admin/login", "127.0.0.1:1000", "10.0.10.20"); code != http.StatusOK {
		t.Fatalf("proxied staff /admin/login = %d, want 200", code)
	}
	// A spoofed header from an untrusted peer is ignored.
	if code := get("/admin/login", "192.168.1.50:1000", "10.0.10.20"); code != http.StatusNotFound {
		t.Fatalf("spoofed X-Forwarded-For /admin/login = %d, want 404", code)
	}
	// POST /admin/login is hidden too, and shopper pages still work.
	if rec := postLogin(r, "boss", "password123", "192.168.1.50:1000"); rec.Code != http.StatusNotFound {
		t.Fatalf("POST /admin/login from shopper network = %d, want 404", rec.Code)
	}
	if code := get("/scan", "192.168.1.50:1000", ""); code != http.StatusOK {
		t.Fatalf("/scan from shopper network = %d, want 200", code)
	}
}

func TestReviewBulkDeleteRoutes(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()
	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	users, _ := h.Services.Users.GetAll(ctx)
	sess, err := h.Auth.Sessions.Create(ctx, users[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	item, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Barcode: "9990020"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := h.Services.Reviews.Upsert(ctx, item.ID, uuid.New(), "Spam", 1, "spam"); err != nil {
			t.Fatal(err)
		}
	}
	versions, _ := h.Services.Reviews.PendingVersions(ctx)
	token := func(v services.ReviewVersion) string {
		return v.ID.String() + "|" + v.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	post := func(path string, form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "session", Value: sess.Token})
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	// Delete selected: one ticked review, plus a junk value that is ignored.
	rec := post("/admin/reviews/delete-selected", url.Values{"review": {token(versions[0]), "not-a-token"}})
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "deleted=1") {
		t.Fatalf("delete-selected status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Delete all pending asks for confirmation first and deletes nothing.
	all := url.Values{"review": {token(versions[1]), token(versions[2])}}
	rec = post("/admin/reviews/delete-pending", all)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "cannot be undone") {
		t.Fatalf("delete-pending without confirm status=%d", rec.Code)
	}
	if _, total, _ := h.Services.Reviews.ListPage(ctx, 0, 0); total != 2 {
		t.Fatalf("unconfirmed delete-pending removed reviews: total=%d", total)
	}

	all.Set("confirm", "yes")
	rec = post("/admin/reviews/delete-pending", all)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "deleted=2") {
		t.Fatalf("confirmed delete-pending status=%d location=%q", rec.Code, rec.Header().Get("Location"))
	}
	if _, total, _ := h.Services.Reviews.ListPage(ctx, 0, 0); total != 0 {
		t.Fatalf("total after delete-pending = %d", total)
	}

	// Guests cannot reach the bulk routes.
	req := httptest.NewRequest(http.MethodPost, "/admin/reviews/delete-pending", strings.NewReader("confirm=yes"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code == http.StatusSeeOther && strings.Contains(rec.Header().Get("Location"), "msg=bulk") {
		t.Fatal("unauthenticated bulk delete succeeded")
	}
}

// Static files are always sent in full: Nix store files share one mtime, so a
// conditional request must never get a stale 304.
func TestStaticIgnoresConditionalRequests(t *testing.T) {
	_, r := newTestRouter(t)
	req := httptest.NewRequest(http.MethodGet, "/static/css/app.css", nil)
	req.Header.Set("If-Modified-Since", time.Now().Add(time.Hour).UTC().Format(http.TimeFormat))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
		t.Fatalf("conditional static request status=%d len=%d, want 200 with body", rec.Code, rec.Body.Len())
	}
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
}

// The request log shows the forwarded client IP behind a trusted proxy.
func TestRequestLogShowsClientIP(t *testing.T) {
	_, r := newTestRouterWith(t, func(cfg *config.Config) {
		cfg.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("172.30.0.10/32")}
	})
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	req := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	req.RemoteAddr = "172.30.0.10:5555"
	req.Header.Set("X-Forwarded-For", "192.168.1.77")
	r.ServeHTTP(httptest.NewRecorder(), req)
	if !strings.Contains(buf.String(), "client=192.168.1.77") {
		t.Fatalf("request log = %q, want client=192.168.1.77", buf.String())
	}
}

func adminSession(t *testing.T, h *handlers.Handlers) *http.Cookie {
	t.Helper()
	ctx := context.Background()
	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "boss", Password: "password123", Name: "Boss"}); err != nil {
		t.Fatal(err)
	}
	users, _ := h.Services.Users.GetAll(ctx)
	sess, err := h.Auth.Sessions.Create(ctx, users[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: "session", Value: sess.Token}
}

func sendForm(r http.Handler, method, path string, form url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestInventoryUpdateFormSemantics(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()
	cookie := adminSession(t, h)
	a, _ := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Apples", Barcode: "111", Price: 2})
	b, _ := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Bananas", Barcode: "222", Price: 1})

	// Clearing the barcode field stores NULL, for two items in a row.
	for _, it := range []struct{ id, name string }{{a.ID.String(), "Apples"}, {b.ID.String(), "Bananas"}} {
		rec := sendForm(r, http.MethodPut, "/admin/inventory/"+it.id, url.Values{
			"name": {it.name}, "barcode": {""}, "category": {""}, "image_link": {""}, "price": {"2"}, "stock": {"5"},
		}, cookie)
		if rec.Code != http.StatusOK || rec.Header().Get("HX-Reswap") == "none" {
			t.Fatalf("clear barcode on %s: status=%d trigger=%q", it.name, rec.Code, rec.Header().Get("HX-Trigger"))
		}
	}
	got, _ := h.Services.Items.GetByID(ctx, a.ID)
	if got.Barcode.Valid {
		t.Fatal("cleared barcode was not stored as NULL")
	}

	// A form without the price field leaves the price alone.
	rec := sendForm(r, http.MethodPut, "/admin/inventory/"+a.ID.String(), url.Values{"name": {"Apples"}, "barcode": {"999"}}, cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("partial update status=%d", rec.Code)
	}
	got, _ = h.Services.Items.GetByID(ctx, a.ID)
	if got.Price != 2 || got.Barcode.String != "999" {
		t.Fatalf("partial update: price=%v barcode=%v", got.Price, got.Barcode)
	}

	// Duplicate barcode: clear toast, no swap, nothing changed.
	rec = sendForm(r, http.MethodPut, "/admin/inventory/"+b.ID.String(), url.Values{"name": {"Bananas"}, "barcode": {"999"}}, cookie)
	if rec.Header().Get("HX-Reswap") != "none" || !strings.Contains(rec.Header().Get("HX-Trigger"), "already uses this barcode") {
		t.Fatalf("duplicate barcode: status=%d reswap=%q trigger=%q", rec.Code, rec.Header().Get("HX-Reswap"), rec.Header().Get("HX-Trigger"))
	}
	if gotB, _ := h.Services.Items.GetByID(ctx, b.ID); gotB.Barcode.Valid || gotB.Name != "Bananas" {
		t.Fatalf("duplicate barcode changed the item: %+v", gotB)
	}

	// promo only changes when the form says it carries the checkbox.
	if _, err := h.Services.Items.Update(ctx, a.ID, services.UpdateItemInput{Promo: boolp(true)}); err != nil {
		t.Fatal(err)
	}
	sendForm(r, http.MethodPut, "/admin/inventory/"+a.ID.String(), url.Values{"name": {"Apples"}}, cookie)
	if gotA, _ := h.Services.Items.GetByID(ctx, a.ID); !gotA.Promo {
		t.Fatal("a form without promo_present cleared promo")
	}
	sendForm(r, http.MethodPut, "/admin/inventory/"+a.ID.String(), url.Values{"name": {"Apples"}, "promo_present": {"1"}}, cookie)
	if gotA, _ := h.Services.Items.GetByID(ctx, a.ID); gotA.Promo {
		t.Fatal("unticked promo with promo_present did not clear promo")
	}

	// Invalid numbers and an empty name are refused instead of saved as 0/"".
	for _, form := range []url.Values{
		{"name": {"Bananas"}, "price": {"abc"}},
		{"name": {"Bananas"}, "price": {"NaN"}},
		{"name": {"Bananas"}, "price": {"Inf"}},
		{"name": {"Bananas"}, "stock": {"-1"}},
		{"name": {"  "}},
	} {
		rec = sendForm(r, http.MethodPut, "/admin/inventory/"+b.ID.String(), form, cookie)
		if rec.Header().Get("HX-Reswap") != "none" {
			t.Fatalf("invalid form %v was accepted", form)
		}
	}
	got, _ = h.Services.Items.GetByID(ctx, b.ID)
	if got.Name != "Bananas" || got.Price != 2 {
		t.Fatalf("invalid forms changed the item: %+v", got)
	}
}

func TestInventoryPriceOnlyEditPreservesPaddedBarcode(t *testing.T) {
	h, r, pool := newTestRouterWithPool(t, nil)
	ctx := context.Background()
	cookie := adminSession(t, h)
	plain, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Plain", Barcode: "123", Price: 1})
	if err != nil {
		t.Fatal(err)
	}
	padded, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Padded", Barcode: "456", Price: 1})
	if err != nil {
		t.Fatal(err)
	}
	// A legacy padded barcode preserved by the startup migration because
	// trimming it would collide with the other item.
	if _, err := pool.Exec(ctx, `UPDATE items SET barcode = ' 123 ' WHERE id = $1`, padded.ID); err != nil {
		t.Fatal(err)
	}
	other, err := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Other", Barcode: "999", Price: 1})
	if err != nil {
		t.Fatal(err)
	}

	// The edit form sends the stored padded barcode back unchanged while
	// the price changes.
	rec := sendForm(r, http.MethodPut, "/admin/inventory/"+padded.ID.String(), url.Values{
		"name": {"Padded"}, "barcode": {" 123 "}, "category": {""}, "image_link": {""},
		"price": {"3"}, "stock": {"1"}, "promo_present": {"1"},
	}, cookie)
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Reswap") == "none" {
		t.Fatalf("price-only edit: status=%d reswap=%q trigger=%q", rec.Code, rec.Header().Get("HX-Reswap"), rec.Header().Get("HX-Trigger"))
	}
	gotPadded, err := h.Services.Items.GetByID(ctx, padded.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotPadded.Price != 3 || !gotPadded.Barcode.Valid || gotPadded.Barcode.String != " 123 " {
		t.Fatalf("padded item after price edit: price=%v barcode=%v", gotPadded.Price, gotPadded.Barcode)
	}
	gotPlain, err := h.Services.Items.GetByID(ctx, plain.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !gotPlain.Barcode.Valid || gotPlain.Barcode.String != "123" {
		t.Fatalf("plain item barcode changed: %v", gotPlain.Barcode)
	}

	// An explicit barcode change is still validated. Submitting the trimmed
	// value of the padded barcode counts as a change, not as unchanged.
	rec = sendForm(r, http.MethodPut, "/admin/inventory/"+padded.ID.String(), url.Values{
		"name": {"Padded"}, "barcode": {"123"}, "price": {"3"},
	}, cookie)
	if rec.Header().Get("HX-Reswap") != "none" || !strings.Contains(rec.Header().Get("HX-Trigger"), "already uses this barcode") {
		t.Fatalf("trimmed barcode edit: status=%d reswap=%q trigger=%q", rec.Code, rec.Header().Get("HX-Reswap"), rec.Header().Get("HX-Trigger"))
	}
	gotPadded, _ = h.Services.Items.GetByID(ctx, padded.ID)
	if gotPadded.Barcode.String != " 123 " {
		t.Fatalf("rejected trimmed barcode changed it: %v", gotPadded.Barcode)
	}
	rec = sendForm(r, http.MethodPut, "/admin/inventory/"+padded.ID.String(), url.Values{
		"name": {"Padded"}, "barcode": {"999"}, "price": {"3"},
	}, cookie)
	if rec.Header().Get("HX-Reswap") != "none" || !strings.Contains(rec.Header().Get("HX-Trigger"), "already uses this barcode") {
		t.Fatalf("duplicate barcode edit: status=%d reswap=%q trigger=%q", rec.Code, rec.Header().Get("HX-Reswap"), rec.Header().Get("HX-Trigger"))
	}
	gotPadded, _ = h.Services.Items.GetByID(ctx, padded.ID)
	if gotPadded.Barcode.String != " 123 " {
		t.Fatalf("rejected duplicate changed barcode: %v", gotPadded.Barcode)
	}
	gotOther, _ := h.Services.Items.GetByID(ctx, other.ID)
	if gotOther.Barcode.String != "999" {
		t.Fatalf("other item barcode changed: %v", gotOther.Barcode)
	}
	rec = sendForm(r, http.MethodPut, "/admin/inventory/"+padded.ID.String(), url.Values{
		"name": {"Padded"}, "barcode": {"777"}, "price": {"3"},
	}, cookie)
	if rec.Code != http.StatusOK || rec.Header().Get("HX-Reswap") == "none" {
		t.Fatalf("unique barcode edit: status=%d reswap=%q trigger=%q", rec.Code, rec.Header().Get("HX-Reswap"), rec.Header().Get("HX-Trigger"))
	}
	gotPadded, _ = h.Services.Items.GetByID(ctx, padded.ID)
	if gotPadded.Barcode.String != "777" {
		t.Fatalf("unique barcode edit: %v", gotPadded.Barcode)
	}
}

func TestAdminRecipeRoutes(t *testing.T) {
	h, r := newTestRouter(t)
	ctx := context.Background()
	cookie := adminSession(t, h)
	flour, _ := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Flour 50%", Price: 2})
	eggs, _ := h.Services.Items.Create(ctx, services.CreateItemInput{Name: "Eggs", Price: 3})

	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("HX-Request", "true")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}

	if rec := get("/admin/recipes/new"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "New Recipe") {
		t.Fatalf("new form status=%d", rec.Code)
	}

	// Search: name param q, wildcards literal, already-added items marked.
	rec := get("/admin/recipes/search-items?q=" + url.QueryEscape("50%") + "&ingredients[]=" + flour.ID.String())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Flour 50%") || !strings.Contains(rec.Body.String(), "Added") {
		t.Fatalf("search status=%d body=%q", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "Eggs") {
		t.Fatal("search for 50% matched Eggs")
	}

	// Create.
	rec = sendForm(r, http.MethodPost, "/admin/recipes", url.Values{
		"name": {"Pancakes"}, "feeds": {"2"}, "image_link": {""},
		"ingredients[]": {flour.ID.String(), eggs.ID.String(), eggs.ID.String()},
	}, cookie)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Pancakes") || !strings.Contains(body, `hx-swap-oob="true"`) || !strings.Contains(rec.Header().Get("HX-Trigger"), "Recipe saved") {
		t.Fatalf("create status=%d trigger=%q body=%q", rec.Code, rec.Header().Get("HX-Trigger"), body)
	}
	recipes, _ := h.Services.Recipes.GetAll(ctx)
	if len(recipes) != 1 || len(recipes[0].Ingredients) != 2 || recipes[0].Recipe.Feeds != 2 {
		t.Fatalf("created recipes = %+v", recipes)
	}
	id := recipes[0].Recipe.ID.String()

	// The recipe itself cannot be an ingredient (not in search, refused on save).
	if rec := get("/admin/recipes/search-items?q=Pancakes"); strings.Contains(rec.Body.String(), "data-add-ingredient-id") {
		t.Fatal("search offered a recipe as an ingredient")
	}
	rec = sendForm(r, http.MethodPut, "/admin/recipes/"+id, url.Values{
		"name": {"Pancakes"}, "feeds": {"2"}, "ingredients[]": {recipes[0].Recipe.ItemID.String()},
	}, cookie)
	if rec.Header().Get("HX-Reswap") != "none" {
		t.Fatalf("recipe as ingredient accepted: status=%d", rec.Code)
	}

	// Edit form and update.
	if rec := get("/admin/recipes/" + id); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Edit Recipe") || !strings.Contains(rec.Body.String(), "Eggs") {
		t.Fatalf("edit form status=%d", rec.Code)
	}
	rec = sendForm(r, http.MethodPut, "/admin/recipes/"+id, url.Values{
		"name": {"Big pancakes"}, "feeds": {"6"}, "image_link": {"https://example.org/p.jpg"}, "ingredients[]": {eggs.ID.String()},
	}, cookie)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Big pancakes") {
		t.Fatalf("update status=%d body=%q", rec.Code, rec.Body.String())
	}
	got, _ := h.Services.Recipes.GetByID(ctx, recipes[0].Recipe.ID)
	if got.Recipe.Feeds != 6 || len(got.Ingredients) != 1 || got.Recipe.Item.Name != "Big pancakes" {
		t.Fatalf("updated recipe = %+v", got)
	}

	// Validation errors keep the form (toast, no swap).
	for _, form := range []url.Values{
		{"name": {""}, "feeds": {"2"}},
		{"name": {"X"}, "feeds": {"0"}},
		{"name": {"X"}, "feeds": {"2"}, "image_link": {"javascript:alert(1)"}},
		{"name": {"X"}, "feeds": {"2"}, "ingredients[]": {"not-a-uuid"}},
	} {
		if rec := sendForm(r, http.MethodPost, "/admin/recipes", form, cookie); rec.Header().Get("HX-Reswap") != "none" {
			t.Fatalf("invalid recipe form %v accepted (status %d)", form, rec.Code)
		}
	}

	// Unknown recipe.
	if rec := get("/admin/recipes/" + uuid.New().String()); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown recipe edit status=%d", rec.Code)
	}
	if rec := sendForm(r, http.MethodPut, "/admin/recipes/"+uuid.New().String(), url.Values{"name": {"X"}, "feeds": {"1"}}, cookie); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown recipe update status=%d", rec.Code)
	}

	// The customer item page shows the recipe.
	req := httptest.NewRequest(http.MethodGet, "/item/"+got.Recipe.ItemID.String(), nil)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Feeds 6") {
		t.Fatalf("item page status=%d", rec.Code)
	}
}

func boolp(b bool) *bool { return &b }
