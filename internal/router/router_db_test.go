package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/guestid"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/router"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

func newTestRouter(t *testing.T) (*handlers.Handlers, http.Handler) {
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
	return h, router.New(h, guestid.New(key, cfg.SecureCookies()))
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
	if len(users) != 1 || users[0].Role != "admin" {
		t.Fatalf("users after setup = %+v", users)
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
		"role":     {"manager"},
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
	if _, err := h.Services.Users.CreateStaff(ctx, services.CreateStaffInput{
		Username: "manager",
		Password: "password123",
		Name:     "Manager",
		Role:     "manager",
	}); err != nil {
		t.Fatal(err)
	}

	users, err := h.Services.Users.GetAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var adminID, managerID uuid.UUID
	for _, u := range users {
		switch u.Username {
		case "admin":
			adminID = u.ID
		case "manager":
			managerID = u.ID
		}
	}

	adminSession, err := h.Auth.Sessions.Create(ctx, adminID)
	if err != nil {
		t.Fatal(err)
	}
	managerSession, err := h.Auth.Sessions.Create(ctx, managerID)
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

	// Managers cannot view users or change roles.
	if rec := do(http.MethodGet, "/admin/users", managerSession.Token); rec.Code != http.StatusForbidden {
		t.Fatalf("manager GET /admin/users = %d, want 403", rec.Code)
	}
	if rec := do(http.MethodPatch, "/admin/users/"+adminID.String()+"/role?role=user", managerSession.Token); rec.Code != http.StatusForbidden {
		t.Fatalf("manager PATCH role = %d, want 403", rec.Code)
	}

	// Managers keep inventory, recipes, reviews and their own password page.
	for _, path := range []string{"/admin/inventory", "/admin/recipes", "/admin/reviews", "/admin/password"} {
		if rec := do(http.MethodGet, path, managerSession.Token); rec.Code != http.StatusOK {
			t.Fatalf("manager GET %s = %d, want 200", path, rec.Code)
		}
	}

	// Admins can view users.
	if rec := do(http.MethodGet, "/admin/users", adminSession.Token); rec.Code != http.StatusOK {
		t.Fatalf("admin GET /admin/users = %d, want 200", rec.Code)
	}

	// Managers do not see the Users link or dashboard card; admins do.
	if rec := do(http.MethodGet, "/admin", managerSession.Token); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "/admin/users") {
		t.Fatalf("manager dashboard should not link to /admin/users (status=%d)", rec.Code)
	}
	if rec := do(http.MethodGet, "/admin", adminSession.Token); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "/admin/users") {
		t.Fatalf("admin dashboard should show the Users link/card (status=%d)", rec.Code)
	}

	// The last admin cannot be demoted, and the real reason is shown as a toast
	// while the row is re-rendered unchanged.
	recDemote := do(http.MethodPatch, "/admin/users/"+adminID.String()+"/role?role=user", adminSession.Token)
	if recDemote.Code != http.StatusOK {
		t.Fatalf("demoting last admin = %d, want 200 row response", recDemote.Code)
	}
	if !strings.Contains(recDemote.Header().Get("HX-Trigger"), "Cannot demote the last admin") {
		t.Fatalf("demote response missing real reason toast: %q", recDemote.Header().Get("HX-Trigger"))
	}
	stillAdmin, err := h.Services.Users.GetByID(ctx, adminID)
	if err != nil || stillAdmin.Role != "admin" {
		t.Fatalf("last admin role changed: %+v, err=%v", stillAdmin, err)
	}

	// Promoting the manager works and ends that manager's sessions.
	if rec := do(http.MethodPatch, "/admin/users/"+managerID.String()+"/role?role=admin", adminSession.Token); rec.Code != http.StatusOK {
		t.Fatalf("admin promoting manager = %d, want 200", rec.Code)
	}
	if rec := do(http.MethodGet, "/admin/inventory", managerSession.Token); rec.Code != http.StatusSeeOther {
		t.Fatalf("old manager session after promotion = %d, want redirect to login", rec.Code)
	}
}
