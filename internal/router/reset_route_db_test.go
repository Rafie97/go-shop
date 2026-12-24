package router

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
)

func TestResetOwnerThroughRouter(t *testing.T) {
	h, r, pool := newPermRouter(t)
	ctx := context.Background()
	ownerID := seedOwner(t, h)
	oldToken := mustSession(t, h, ownerID)
	linkViaHTTP(t, r, oldToken)

	token, username, _, err := h.Auth.CreateOwnerReset(ctx, time.Now())
	if err != nil || username != "owner" {
		t.Fatalf("CreateOwnerReset = %q %q %v", token, username, err)
	}

	rec := doRequest(r, http.MethodGet, "/reset-owner", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `id="reset-token"`) {
		t.Fatalf("GET /reset-owner = %d", rec.Code)
	}
	for _, tc := range []struct{ name, token, password, confirm, want string }{
		{"blank token", "", "newownerpass1", "newownerpass1", "invalid or has expired"},
		{"mismatch", token, "newownerpass1", "differentpass1", "Passwords do not match"},
		{"short", token, "short", "short", "at least 8 characters"},
		{"too long", token, strings.Repeat("a", 73), strings.Repeat("a", 73), "at most 72 bytes"},
	} {
		rec = postForm(r, "/reset-owner", url.Values{
			"token": {tc.token}, "password": {tc.password}, "confirm_password": {tc.confirm},
		}, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) {
			t.Fatalf("%s reset = %d", tc.name, rec.Code)
		}
	}

	rec = postForm(r, "/reset-owner", url.Values{
		"token": {token}, "password": {"newownerpass1"}, "confirm_password": {"newownerpass1"},
	}, "")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/authenticator?reset=1" {
		t.Fatalf("reset-owner = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	newSession := sessionCookie(rec)
	if newSession == nil || deviceCookie(rec) == nil {
		t.Fatal("reset-owner did not sign in the owner")
	}

	if rec := doRequest(r, http.MethodGet, "/admin/roles", oldToken); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("old session after reset = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(r, http.MethodGet, "/admin/authenticator?reset=1", newSession.Value)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "Your password was reset. Link a new authenticator app.") ||
		!strings.Contains(body, "Link an authenticator app") {
		t.Fatalf("authenticator page after reset = %d", rec.Code)
	}

	rec = postForm(r, "/admin/login", url.Values{"username": {"owner"}, "password": {"password123"}}, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Invalid username or password") {
		t.Fatalf("old password login = %d", rec.Code)
	}
	rec = postForm(r, "/admin/login", url.Values{"username": {"owner"}, "password": {"newownerpass1"}}, "")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("new password login = %d", rec.Code)
	}

	rec = postForm(r, "/reset-owner", url.Values{
		"token": {token}, "password": {"anotherpass1"}, "confirm_password": {"anotherpass1"},
	}, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "invalid or has expired") {
		t.Fatalf("reused reset token = %d", rec.Code)
	}

	token2, _, _, err := h.Auth.CreateOwnerReset(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE owner_resets SET expires_at = NOW() - interval '1 minute' WHERE user_id = $1 AND used_at IS NULL`, ownerID); err != nil {
		t.Fatal(err)
	}
	rec = postForm(r, "/reset-owner", url.Values{
		"token": {token2}, "password": {"anotherpass1"}, "confirm_password": {"anotherpass1"},
	}, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "invalid or has expired") {
		t.Fatalf("expired reset token = %d", rec.Code)
	}
}

func TestResetOwnerBusyReturns429(t *testing.T) {
	h, r, _ := newPermRouter(t)
	ctx := context.Background()
	seedOwner(t, h)
	token, _, _, err := h.Auth.CreateOwnerReset(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	h.Auth.LoginGuard = auth.NewLoginGuard(2, 5, 10, 0, 0)
	h.Auth.LoginGuard.SetMaxWait(50 * time.Millisecond)
	held, err := h.Auth.LoginGuard.Acquire(ctx, "someone", "198.51.100.9")
	if err != nil {
		t.Fatal(err)
	}

	rec := postForm(r, "/reset-owner", url.Values{
		"token": {token}, "password": {"newownerpass1"}, "confirm_password": {"newownerpass1"},
	}, "")
	if rec.Code != http.StatusTooManyRequests {
		held.Release(true)
		t.Fatalf("reset-owner with held shared slot = %d, want 429", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, "reopen your original reset link") {
		held.Release(true)
		t.Fatalf("429 response did not tell the owner to reopen the original link: %q", body)
	}
	held.Release(true)
	oldLogin := postForm(r, "/admin/login", url.Values{"username": {"owner"}, "password": {"password123"}}, "")
	if oldLogin.Code != http.StatusSeeOther {
		t.Fatalf("password changed during a refused reset: login = %d", oldLogin.Code)
	}

	rec = postForm(r, "/reset-owner", url.Values{
		"token": {token}, "password": {"newownerpass1"}, "confirm_password": {"newownerpass1"},
	}, "")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/authenticator?reset=1" {
		t.Fatalf("reset-owner after slot release = %d %q", rec.Code, rec.Header().Get("Location"))
	}
}
