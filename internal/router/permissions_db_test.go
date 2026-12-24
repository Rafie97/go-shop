package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/guestid"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
	"github.com/rafa/go-shop/internal/testhttp"
)

func newPermRouter(t *testing.T) (*handlers.Handlers, http.Handler, *pgxpool.Pool) {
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
	return h, testhttp.Strict(t, New(h, guestid.New(key, cfg.SecureCookies()))), pool
}

// postConfirmed submits a sensitive action as an owner who has not linked an
// authenticator, so the confirmation step needs only the password.
func postConfirmed(r http.Handler, path string, form url.Values, token, password string) *httptest.ResponseRecorder {
	if form == nil {
		form = url.Values{}
	}
	form.Set("reauth", "yes")
	form.Set("confirm_password", password)
	return postForm(r, path, form, token)
}

func seedOwner(t *testing.T, h *handlers.Handlers) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	if err := h.Auth.CreateFirstAdmin(ctx, auth.RegisterInput{Username: "owner", Password: "password123", Name: "Owner"}); err != nil {
		t.Fatal(err)
	}
	users, err := h.Services.Users.GetAll(ctx)
	if err != nil || len(users) != 1 {
		t.Fatalf("users = %v err=%v", users, err)
	}
	return users[0].ID
}

func enrollAuthenticator(t *testing.T, h *handlers.Handlers, userID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	secret, err := h.Auth.BeginLinking(ctx, userID, now)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := auth.DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Auth.ConfirmLinking(ctx, userID, auth.TOTPCodeAt(raw, now), now); err != nil {
		t.Fatal(err)
	}
}

func mustSession(t *testing.T, h *handlers.Handlers, userID uuid.UUID) string {
	t.Helper()
	s, err := h.Auth.Sessions.Create(context.Background(), userID)
	if err != nil {
		t.Fatal(err)
	}
	return s.Token
}

func adminPath(pattern string) string {
	path := strings.ReplaceAll(pattern, "{id}", uuid.NewString())
	if path == "/" {
		return "/admin"
	}
	return "/admin" + path
}

func doRequest(r http.Handler, method, path, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(""))
	if method != http.MethodGet {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "session", Value: token})
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func postForm(r http.Handler, path string, form url.Values, token string) *httptest.ResponseRecorder {
	body := ""
	if form != nil {
		body = form.Encode()
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: "session", Value: token})
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestEveryRoleRefusedOutsideItsPermissions(t *testing.T) {
	h, r, _ := newPermRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)

	stockerRole, err := h.Services.Roles.Create(ctx, ownerID, "Stocker", []string{auth.PermItems})
	if err != nil {
		t.Fatal(err)
	}
	emptyRole, err := h.Services.Roles.Create(ctx, ownerID, "Nobody", nil)
	if err != nil {
		t.Fatal(err)
	}
	everythingPerms := append(auth.AllPermissionNames(), "owner", "roles", "backup", "transfer_ownership")
	everythingRole, err := h.Services.Roles.Create(ctx, ownerID, "Everything", everythingPerms)
	if err != nil {
		t.Fatal(err)
	}

	type account struct {
		label    string
		username string
		roleID   uuid.UUID
		isOwner  bool
	}
	accounts := []account{
		{label: "owner", username: "owner", isOwner: true},
		{label: "admin", username: "admin1", roleID: auth.RoleAdminID},
		{label: "manager", username: "manager1", roleID: auth.RoleManagerID},
		{label: "cashier", username: "cashier1", roleID: auth.RoleCashierID},
		{label: "stocker", username: "stocker1", roleID: stockerRole.ID},
		{label: "nobody", username: "nobody1", roleID: emptyRole.ID},
		{label: "everything", username: "every1", roleID: everythingRole.ID},
	}

	perms := map[string][]string{}
	tokens := map[string]string{}
	tokens["owner"] = mustSession(t, h, ownerID)
	for _, acc := range accounts[1:] {
		user, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
			Username: acc.username, Password: "password123", Name: acc.label, RoleID: acc.roleID,
		})
		if err != nil {
			t.Fatal(err)
		}
		role, err := h.Services.Roles.Get(ctx, acc.roleID)
		if err != nil {
			t.Fatal(err)
		}
		perms[acc.label] = role.Permissions
		tokens[acc.label] = mustSession(t, h, user.ID)
	}

	// Unauthenticated requests go to the login page.
	for _, rt := range adminRoutes() {
		path := adminPath(rt.pattern)
		rec := doRequest(r, rt.method, path, "")
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
			t.Fatalf("unauthenticated %s %s: status=%d location=%q", rt.method, path, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := doRequest(r, http.MethodGet, "/admin/password", ""); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("unauthenticated GET /admin/password: status=%d", rec.Code)
	}

	// Every role gets exactly its own routes: 403 outside its permissions and
	// never 403 inside them, even when the request is made by hand.
	for _, acc := range accounts {
		for _, rt := range adminRoutes() {
			path := adminPath(rt.pattern)
			rec := doRequest(r, rt.method, path, tokens[acc.label])
			allowed := acc.isOwner || (!rt.owner && auth.HasPermission(false, perms[acc.label], rt.perm))
			if allowed {
				if rec.Code == http.StatusForbidden {
					t.Fatalf("%s should be allowed %s %s but got 403", acc.label, rt.method, path)
				}
				continue
			}
			if rec.Code != http.StatusForbidden {
				t.Fatalf("%s should be refused %s %s: status=%d, want 403", acc.label, rt.method, path, rec.Code)
			}
		}
		// Changing your own password is open to every signed-in account.
		if rec := doRequest(r, http.MethodGet, "/admin/password", tokens[acc.label]); rec.Code != http.StatusOK {
			t.Fatalf("%s GET /admin/password = %d, want 200", acc.label, rec.Code)
		}
	}
}

func TestPermissionHidesLinksAndLoginLanding(t *testing.T) {
	h, r, pool := newPermRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)

	stockerRole, err := h.Services.Roles.Create(ctx, ownerID, "Stocker", []string{auth.PermItems})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "admin2", Password: "password123", Name: "Admin Two", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	cashier, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "cashier1", Password: "password123", Name: "Cashier One", RoleID: auth.RoleCashierID,
	})
	if err != nil {
		t.Fatal(err)
	}
	stocker, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "stocker1", Password: "password123", Name: "Stocker One", RoleID: stockerRole.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "legacy1", Password: "password123", Name: "Legacy", RoleID: auth.RoleCashierID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// An old 'user' account gets no role and no permissions.
	if _, err := pool.Exec(ctx, `UPDATE users SET role_id = NULL WHERE id = $1`, legacy.ID); err != nil {
		t.Fatal(err)
	}

	ownerToken := mustSession(t, h, ownerID)
	adminToken := mustSession(t, h, admin.ID)
	cashierToken := mustSession(t, h, cashier.ID)
	stockerToken := mustSession(t, h, stocker.ID)

	// The owner sees every sidebar link, including Roles.
	ownerDash := doRequest(r, http.MethodGet, "/admin", ownerToken)
	if ownerDash.Code != http.StatusOK {
		t.Fatalf("owner GET /admin = %d", ownerDash.Code)
	}
	for _, link := range []string{"/admin/orders", "/admin/inventory", "/admin/users", "/admin/roles", "/admin/reviews", "/admin/activity"} {
		if !strings.Contains(ownerDash.Body.String(), `href="`+link+`"`) {
			t.Fatalf("owner dashboard missing link %s", link)
		}
	}

	// A stocker sees the catalog pages and nothing else.
	stockDash := doRequest(r, http.MethodGet, "/admin", stockerToken)
	if stockDash.Code != http.StatusOK || !strings.Contains(stockDash.Body.String(), `href="/admin/inventory"`) {
		t.Fatalf("stocker GET /admin = %d", stockDash.Code)
	}
	for _, link := range []string{"/admin/orders", "/admin/users", "/admin/roles", "/admin/reviews", "/admin/activity"} {
		if strings.Contains(stockDash.Body.String(), `href="`+link+`"`) {
			t.Fatalf("stocker dashboard links to %s", link)
		}
	}

	// /admin takes a cashier to the first page they may open, not to a 403.
	if rec := doRequest(r, http.MethodGet, "/admin", cashierToken); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/orders" {
		t.Fatalf("cashier GET /admin = %d %q, want a redirect to /admin/orders", rec.Code, rec.Header().Get("Location"))
	}
	if rec := doRequest(r, http.MethodGet, "/admin/dashboard", cashierToken); rec.Code != http.StatusForbidden {
		t.Fatalf("cashier GET /admin/dashboard = %d, want 403", rec.Code)
	}
	cashierOrders := doRequest(r, http.MethodGet, "/admin/orders", cashierToken)
	if cashierOrders.Code != http.StatusOK || !strings.Contains(cashierOrders.Body.String(), `href="/admin/orders"`) {
		t.Fatalf("cashier GET /admin/orders = %d", cashierOrders.Code)
	}
	for _, link := range []string{"/admin/inventory", "/admin/users", "/admin/roles", "/admin/reviews", "/admin/activity"} {
		if strings.Contains(cashierOrders.Body.String(), `href="`+link+`"`) {
			t.Fatalf("cashier orders page links to %s", link)
		}
	}

	// An admin sees Users and Activity, but Roles is owner-only.
	adminDash := doRequest(r, http.MethodGet, "/admin", adminToken)
	if adminDash.Code != http.StatusOK || !strings.Contains(adminDash.Body.String(), `href="/admin/users"`) || !strings.Contains(adminDash.Body.String(), `href="/admin/activity"`) {
		t.Fatalf("admin GET /admin = %d", adminDash.Code)
	}
	if strings.Contains(adminDash.Body.String(), `href="/admin/roles"`) {
		t.Fatal("admin dashboard should not link to /admin/roles")
	}
	if rec := doRequest(r, http.MethodGet, "/admin/roles", adminToken); rec.Code != http.StatusForbidden {
		t.Fatalf("admin GET /admin/roles = %d, want 403", rec.Code)
	}
	// Login lands on a page the user may open.
	login := func(username string) *httptest.ResponseRecorder {
		form := url.Values{"username": {username}, "password": {"password123"}}
		req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.RemoteAddr = "192.168.1.90:4000"
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	if rec := login("cashier1"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/orders" {
		t.Fatalf("cashier login status=%d location=%q, want /admin/orders", rec.Code, rec.Header().Get("Location"))
	}
	if rec := login("stocker1"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("stocker login status=%d location=%q, want /admin", rec.Code, rec.Header().Get("Location"))
	}
	if rec := login("owner"); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin" {
		t.Fatalf("owner login status=%d location=%q, want /admin", rec.Code, rec.Header().Get("Location"))
	}
	if rec := login("legacy1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Admin access required") {
		t.Fatalf("legacy account login status=%d, want refusal", rec.Code)
	}

	// The users page hides actions the signed-in user cannot use.
	ownerUsers := doRequest(r, http.MethodGet, "/admin/users", ownerToken).Body.String()
	if strings.Contains(ownerUsers, "/admin/users/"+ownerID.String()+"/password") {
		t.Fatal("owner row should not offer a password reset")
	}
	if !strings.Contains(ownerUsers, "/admin/users/"+admin.ID.String()+"/password") {
		t.Fatal("owner should be able to manage an admin")
	}
	adminUsers := doRequest(r, http.MethodGet, "/admin/users", adminToken).Body.String()
	if strings.Contains(adminUsers, "/admin/users/"+ownerID.String()+"/password") || strings.Contains(adminUsers, "/admin/users/"+admin.ID.String()+"/password") {
		t.Fatal("admin users page should not offer actions on the owner or itself")
	}
	if !strings.Contains(adminUsers, "/admin/users/"+cashier.ID.String()+"/password") {
		t.Fatal("admin should be able to manage a cashier")
	}
}

func TestRolesPageAndTransferThroughRouter(t *testing.T) {
	h, r, _ := newPermRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)

	// The roles page lists every permission as a checkbox.
	page := doRequest(r, http.MethodGet, "/admin/roles", ownerToken)
	if page.Code != http.StatusOK {
		t.Fatalf("GET /admin/roles = %d", page.Code)
	}
	for _, def := range auth.AllPermissions() {
		if !strings.Contains(page.Body.String(), def.Label) {
			t.Fatalf("roles page missing permission %q", def.Label)
		}
	}
	if strings.Count(page.Body.String(), `name="permissions"`) < len(auth.AllPermissions()) {
		t.Fatal("roles page missing permission checkboxes")
	}
	if !strings.Contains(page.Body.String(), "Transfer ownership") {
		t.Fatal("roles page missing the transfer step")
	}

	// Create and update a role (each sensitive action asks for the password).
	rec := postConfirmed(r, "/admin/roles", url.Values{"name": {"Stocker"}, "permissions": {auth.PermItems}}, ownerToken, "password123")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/roles?msg=created" {
		t.Fatalf("role create = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	roles, err := h.Services.Roles.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var stockerID uuid.UUID
	for _, role := range roles {
		if role.Name == "Stocker" {
			stockerID = role.ID
		}
	}
	if stockerID == uuid.Nil {
		t.Fatal("created role not found")
	}
	rec = postConfirmed(r, "/admin/roles/"+stockerID.String(), url.Values{"name": {"Stock keeper"}, "permissions": {auth.PermItems, auth.PermReviews}}, ownerToken, "password123")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/roles?msg=updated" {
		t.Fatalf("role update = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	got, err := h.Services.Roles.Get(ctx, stockerID)
	if err != nil || got.Name != "Stock keeper" || len(got.Permissions) != 2 {
		t.Fatalf("updated role = %+v err=%v", got, err)
	}

	// A non-owner cannot create roles even with every permission.
	admin, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "admin1", Password: "password123", Name: "Admin", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := postForm(r, "/admin/roles", url.Values{"name": {"Nope"}}, mustSession(t, h, admin.ID)); rec.Code != http.StatusForbidden {
		t.Fatalf("admin role create = %d, want 403", rec.Code)
	}

	// A role in use cannot be deleted; an unused one is deleted.
	mia, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "mia", Password: "password123", Name: "Mia", RoleID: auth.RoleManagerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec = postConfirmed(r, "/admin/roles/"+auth.RoleManagerID.String()+"/delete", nil, ownerToken, "password123")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "still held by a staff account") {
		t.Fatalf("delete role in use = %d", rec.Code)
	}
	rec = postConfirmed(r, "/admin/roles/"+stockerID.String()+"/delete", nil, ownerToken, "password123")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/roles?msg=deleted" {
		t.Fatalf("delete unused role = %d %q", rec.Code, rec.Header().Get("Location"))
	}

	// Transfer asks for confirmation first and changes nothing without it.
	miaToken := mustSession(t, h, mia.ID)
	rec = postForm(r, "/admin/roles/transfer", url.Values{"user_id": {mia.ID.String()}}, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-confirm-form") {
		t.Fatalf("transfer confirm page = %d", rec.Code)
	}
	if owner, err := h.Services.Users.GetByID(ctx, ownerID); err != nil || !owner.IsOwner {
		t.Fatal("unconfirmed transfer changed the owner")
	}

	// Confirmed, but a target without an authenticator is refused and nothing
	// changes.
	rec = postConfirmed(r, "/admin/roles/transfer", url.Values{"user_id": {mia.ID.String()}}, ownerToken, "password123")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "must link an authenticator app first") {
		t.Fatalf("transfer to unenrolled target = %d", rec.Code)
	}
	if owner, err := h.Services.Users.GetByID(ctx, ownerID); err != nil || !owner.IsOwner {
		t.Fatal("refused transfer changed the owner")
	}

	// Confirming with the password swaps owners in one step.
	enrollAuthenticator(t, h, mia.ID)
	rec = postConfirmed(r, "/admin/roles/transfer", url.Values{"user_id": {mia.ID.String()}}, ownerToken, "password123")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/users?msg=transferred" {
		t.Fatalf("transfer = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	newOwner, err := h.Services.Users.GetByID(ctx, mia.ID)
	if err != nil || !newOwner.IsOwner {
		t.Fatalf("new owner = %+v err=%v", newOwner, err)
	}
	oldOwner, err := h.Services.Users.GetByID(ctx, ownerID)
	if err != nil || oldOwner.IsOwner || oldOwner.RoleName != auth.RoleAdmin {
		t.Fatalf("old owner = %+v err=%v, want an admin", oldOwner, err)
	}
	// The old owner's open session loses owner-only access on its next
	// request; the new owner's open session gains it.
	if rec := doRequest(r, http.MethodGet, "/admin/roles", ownerToken); rec.Code != http.StatusForbidden {
		t.Fatalf("old owner GET /admin/roles = %d, want 403", rec.Code)
	}
	if rec := doRequest(r, http.MethodGet, "/admin/roles", miaToken); rec.Code != http.StatusOK {
		t.Fatalf("new owner GET /admin/roles = %d, want 200", rec.Code)
	}
}

func TestActivityPageAndPriceLogging(t *testing.T) {
	h, r, _ := newPermRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)

	// Create an item with a price, then change the price.
	rec := postForm(r, "/admin/inventory", url.Values{
		"name": {"Apples"}, "price": {"2"}, "stock": {"5"}, "barcode": {"123"}, "category": {""}, "image_link": {""},
	}, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("create item = %d", rec.Code)
	}
	items, err := h.Services.Items.GetAll(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %v err=%v", items, err)
	}
	update := httptest.NewRequest(http.MethodPut, "/admin/inventory/"+items[0].ID.String(), strings.NewReader(url.Values{
		"name": {"Apples"}, "price": {"3.5"}, "stock": {"5"}, "barcode": {"123"}, "category": {""}, "image_link": {""},
	}.Encode()))
	update.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	update.AddCookie(&http.Cookie{Name: "session", Value: ownerToken})
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, update)
	if rr.Code != http.StatusOK {
		t.Fatalf("update item = %d", rr.Code)
	}

	// The activity page shows who, what, when and the old and new value.
	page := doRequest(r, http.MethodGet, "/admin/activity", ownerToken)
	if page.Code != http.StatusOK {
		t.Fatalf("GET /admin/activity = %d", page.Code)
	}
	body := page.Body.String()
	for _, want := range []string{"Created item", "Changed item price", "Apples", "$2.00", "$3.50", "owner", "Activity log"} {
		if !strings.Contains(body, want) {
			t.Fatalf("activity page missing %q", want)
		}
	}
	if strings.Contains(body, `action="/admin/activity`) {
		t.Fatal("activity page should have no edit or delete controls")
	}
	if strings.Count(body, "<form") != 1 {
		t.Fatalf("activity page has %d forms, want only the logout form", strings.Count(body, "<form"))
	}

	// A cashier cannot see the activity log; an admin can.
	cashier, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "cashier1", Password: "password123", Name: "Cashier", RoleID: auth.RoleCashierID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := doRequest(r, http.MethodGet, "/admin/activity", mustSession(t, h, cashier.ID)); rec.Code != http.StatusForbidden {
		t.Fatalf("cashier GET /admin/activity = %d, want 403", rec.Code)
	}
	admin, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
		Username: "admin1", Password: "password123", Name: "Admin", RoleID: auth.RoleAdminID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := doRequest(r, http.MethodGet, "/admin/activity", mustSession(t, h, admin.ID)); rec.Code != http.StatusOK {
		t.Fatalf("admin GET /admin/activity = %d, want 200", rec.Code)
	}
}

// Nobody gets a role by default: a careless click must not create an admin.
func TestNewStaffFormHasNoDefaultRole(t *testing.T) {
	h, r, _ := newPermRouter(t)
	token := mustSession(t, h, seedOwner(t, h))

	body := doRequest(r, http.MethodGet, "/admin/users", token).Body.String()
	_, form, ok := strings.Cut(body, `<select id="role_id"`)
	if !ok {
		t.Fatal("users page has no role select")
	}
	form, _, _ = strings.Cut(form, "</select>")
	tag, options, _ := strings.Cut(form, ">")
	if !strings.Contains(tag, "required") {
		t.Fatalf("role select is not required: %s", tag)
	}
	if first, _, _ := strings.Cut(options, "</option>"); !strings.Contains(first, `value=""`) || !strings.Contains(first, "Choose a role") {
		t.Fatalf("first role option = %q, want an empty placeholder", first)
	}

	rec := postForm(r, "/admin/users", url.Values{"username": {"new1"}, "name": {"New"}, "password": {"password123"}, "role_id": {""}}, token)
	if !strings.Contains(rec.Body.String(), "Choose a role") {
		t.Fatalf("missing role was not refused: %d", rec.Code)
	}
	if users, _ := h.Services.Users.GetAll(context.Background()); len(users) != 1 {
		t.Fatalf("an account was created without a role: %d users", len(users))
	}
}

// After a transfer the old owner must land on a page they may open, even when
// the Admin role can no longer manage staff.
func TestTransferLandsOnAPageTheOldOwnerMayOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		perms []string
		want  string
	}{
		{"full admin", auth.AllPermissionNames(), "/admin/users?msg=transferred"},
		{"orders only", []string{auth.PermOrders}, "/admin/orders"},
		{"no permissions", nil, "/admin/password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, r, _ := newPermRouter(t)
			ctx := context.Background()
			ownerID := seedOwner(t, h)
			next, err := h.Services.Users.CreateStaff(ctx, ownerID, services.CreateStaffInput{
				Username: "next", Password: "password123", Name: "Next", RoleID: auth.RoleManagerID,
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := h.Services.Roles.Update(ctx, ownerID, auth.RoleAdminID, auth.RoleAdmin, tc.perms); err != nil {
				t.Fatal(err)
			}
			enrollAuthenticator(t, h, next.ID)
			token := mustSession(t, h, ownerID)

			rec := postConfirmed(r, "/admin/roles/transfer", url.Values{"user_id": {next.ID.String()}}, token, "password123")
			if got := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || got != tc.want {
				t.Fatalf("transfer = %d %q, want %q", rec.Code, got, tc.want)
			}
			if page := doRequest(r, http.MethodGet, tc.want, token); page.Code != http.StatusOK {
				t.Fatalf("old owner GET %s = %d", tc.want, page.Code)
			}
		})
	}
}
