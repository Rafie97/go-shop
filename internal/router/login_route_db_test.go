package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
)

var challengePattern = regexp.MustCompile(`name="challenge" value="([^"]+)"`)

func sessionCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "session" && c.Value != "" {
			return c
		}
	}
	return nil
}

func deviceCookie(rec *httptest.ResponseRecorder) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if strings.HasPrefix(c.Name, auth.DeviceCookieName) && c.Value != "" {
			return c
		}
	}
	return nil
}

func TestLoginFromNewDeviceNeedsCodeThroughRouter(t *testing.T) {
	h, r, pool := newPermRouter(t)
	h.Auth.LoginGuard = auth.NewLoginGuard(4, 3, 5, time.Millisecond, 2*time.Millisecond)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)
	secret, recovery := linkViaHTTP(t, r, ownerToken)
	raw, _ := auth.DecodeTOTPSecret(secret)
	if _, err := pool.Exec(ctx, `UPDATE user_authenticators SET last_step = 0 WHERE user_id = $1`, ownerID); err != nil {
		t.Fatal(err)
	}

	rec := postForm(r, "/admin/login", url.Values{"username": {"owner"}, "password": {"password123"}}, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Authenticator or recovery code") {
		t.Fatalf("new device login without code = %d", rec.Code)
	}
	if sessionCookie(rec) != nil {
		t.Fatal("login without code set a session cookie")
	}
	match := challengePattern.FindStringSubmatch(rec.Body.String())
	if len(match) != 2 {
		t.Fatal("challenge not in login code page")
	}
	challenge := match[1]

	rec = postForm(r, "/admin/login", url.Values{"challenge": {challenge}, "code": {"000000"}}, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Invalid code. Try again.") {
		t.Fatalf("wrong login code = %d", rec.Code)
	}
	if sessionCookie(rec) != nil {
		t.Fatal("wrong code set a session cookie")
	}

	rec = postForm(r, "/admin/login", url.Values{"challenge": {challenge}, "code": {auth.TOTPCodeAt(raw, time.Now())}}, "")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("code login = %d", rec.Code)
	}
	session := sessionCookie(rec)
	if session == nil {
		t.Fatal("no session cookie after code login")
	}
	device := deviceCookie(rec)
	if device == nil {
		t.Fatal("no device cookie after code login")
	}
	if page := doRequest(r, http.MethodGet, "/admin/roles", session.Value); page.Code != http.StatusOK {
		t.Fatalf("admin page with new session = %d", page.Code)
	}

	// The same browser is now a known device: the password alone signs in.
	form := url.Values{"username": {"owner"}, "password": {"password123"}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/admin/login", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(device)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusSeeOther || sessionCookie(rec) == nil {
		t.Fatalf("known device login = %d", rec.Code)
	}

	// Another new device can use a recovery code as the second step.
	rec = postForm(r, "/admin/login", url.Values{"username": {"owner"}, "password": {"password123"}}, "")
	match = challengePattern.FindStringSubmatch(rec.Body.String())
	if len(match) != 2 {
		t.Fatal("challenge missing on second new device")
	}
	rec = postForm(r, "/admin/login", url.Values{"challenge": {match[1]}, "code": {recovery[0]}}, "")
	if rec.Code != http.StatusSeeOther || sessionCookie(rec) == nil {
		t.Fatalf("recovery code login = %d", rec.Code)
	}
}
