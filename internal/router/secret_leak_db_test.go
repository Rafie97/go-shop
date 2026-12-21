package router

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/auth"
)

func TestAuthenticatorSecretsAndCodesAreNotLeaked(t *testing.T) {
	h, r, pool := newPermRouter(t)
	ctx := context.Background()
	var logs bytes.Buffer
	old := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(old) })

	ownerID := seedOwner(t, h)
	ownerToken := mustSession(t, h, ownerID)
	secret, recovery := linkViaHTTP(t, r, ownerToken)
	raw, _ := auth.DecodeTOTPSecret(secret)
	var lastStep int64
	if err := pool.QueryRow(ctx,
		`SELECT last_step FROM user_authenticators WHERE user_id = $1`, ownerID).Scan(&lastStep); err != nil {
		t.Fatal(err)
	}
	usedCode := auth.HOTP(raw, uint64(lastStep), auth.TOTPDigits)

	rec := postForm(r, "/admin/roles", confirmForm(url.Values{"name": {"Stocker"}, "permissions": {auth.PermItems}}, "password123", recovery[0]), ownerToken)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("role create = %d", rec.Code)
	}

	leaked := func(text string) bool {
		if strings.Contains(text, secret) || strings.Contains(text, usedCode) {
			return true
		}
		for _, code := range recovery {
			if strings.Contains(text, code) || strings.Contains(text, strings.ReplaceAll(code, "-", "")) {
				return true
			}
		}
		return false
	}
	for _, path := range []string{"/admin/authenticator", "/admin/roles", "/admin/users", "/admin/activity", "/admin/dashboard"} {
		rec := doRequest(r, http.MethodGet, path, ownerToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", path, rec.Code)
		}
		body := rec.Body.String()
		if leaked(body) {
			t.Errorf("GET %s leaks an authenticator secret or code", path)
		}
		if path == "/admin/authenticator" && strings.Contains(body, "data:image/png;base64") {
			t.Error("authenticator page shows a QR code after linking")
		}
	}

	rows, err := pool.Query(ctx, `SELECT actor_username, COALESCE(target, ''), old_value, new_value FROM activity_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var actor, target, oldValue, newValue string
		if err := rows.Scan(&actor, &target, &oldValue, &newValue); err != nil {
			t.Fatal(err)
		}
		count++
		for _, field := range []string{actor, target, oldValue, newValue} {
			if leaked(field) {
				t.Error("activity log leaks an authenticator secret or code")
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count == 0 {
		t.Fatal("no activity rows were recorded")
	}
	if leaked(logs.String()) {
		t.Error("server logs leak an authenticator secret or code")
	}

	var storedSecret string
	if err := pool.QueryRow(ctx,
		`SELECT secret FROM user_authenticators WHERE user_id = $1`, ownerID).Scan(&storedSecret); err != nil {
		t.Fatal(err)
	}
	if storedSecret == secret || strings.Contains(storedSecret, secret) {
		t.Fatal("secret stored in clear text")
	}
	codeRows, err := pool.Query(ctx, `SELECT code_hash FROM recovery_codes WHERE user_id = $1`, ownerID)
	if err != nil {
		t.Fatal(err)
	}
	defer codeRows.Close()
	for codeRows.Next() {
		var hash string
		if err := codeRows.Scan(&hash); err != nil {
			t.Fatal(err)
		}
		for _, code := range recovery {
			if hash == code || hash == strings.ReplaceAll(code, "-", "") {
				t.Fatal("recovery code stored in clear text")
			}
		}
	}
}
