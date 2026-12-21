package router

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
)

var (
	secretPattern   = regexp.MustCompile(`<code>([A-Z2-7]{32})</code>`)
	recoveryPattern = regexp.MustCompile(`<li><code>([A-Z2-7]{4}(?:-[A-Z2-7]{4}){3})</code></li>`)
)

// linkViaHTTP links an authenticator through the real pages and returns its
// secret and one-time recovery codes.
func linkViaHTTP(t *testing.T, r http.Handler, ownerToken string) (string, []string) {
	t.Helper()
	rec := doRequest(r, http.MethodGet, "/admin/authenticator", ownerToken)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "data:image/png;base64") {
		t.Fatalf("initial authenticator page = %d", rec.Code)
	}
	rec = postForm(r, "/admin/authenticator/start", nil, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-confirm-form") {
		t.Fatalf("authenticator start without confirmation = %d", rec.Code)
	}
	rec = postConfirmed(r, "/admin/authenticator/start", nil, ownerToken, "password123")
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/authenticator" {
		t.Fatalf("authenticator start = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	rec = doRequest(r, http.MethodGet, "/admin/authenticator", ownerToken)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "data:image/png;base64,") || !strings.Contains(body, "authenticator-secret") {
		t.Fatalf("pending linking page = %d", rec.Code)
	}
	match := secretPattern.FindStringSubmatch(body)
	if len(match) != 2 {
		t.Fatal("pending page does not show the setup key")
	}
	secret := match[1]
	raw, err := auth.DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}

	rec = postForm(r, "/admin/authenticator/confirm", url.Values{"code": {"000000"}}, ownerToken)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "did not match") {
		t.Fatalf("wrong linking code = %d", rec.Code)
	}
	rec = postForm(r, "/admin/authenticator/confirm", url.Values{"code": {auth.TOTPCodeAt(raw, time.Now())}}, ownerToken)
	if rec.Code != http.StatusOK {
		t.Fatalf("confirm linking = %d", rec.Code)
	}
	matches := recoveryPattern.FindAllStringSubmatch(rec.Body.String(), -1)
	if len(matches) != auth.RecoveryCodeCount {
		t.Fatalf("recovery codes shown = %d, want %d", len(matches), auth.RecoveryCodeCount)
	}
	recovery := make([]string, 0, len(matches))
	for _, m := range matches {
		recovery = append(recovery, m[1])
	}

	rec = doRequest(r, http.MethodGet, "/admin/authenticator", ownerToken)
	body = rec.Body.String()
	if rec.Code != http.StatusOK || strings.Contains(body, "data:image/png;base64") || strings.Contains(body, secret) {
		t.Fatal("authenticator page shows the QR or secret after linking")
	}
	for _, code := range recovery {
		if strings.Contains(body, code) {
			t.Fatal("authenticator page shows a recovery code again")
		}
	}
	if !strings.Contains(body, "An authenticator app is linked") || !strings.Contains(body, "8 recovery codes left") {
		t.Fatal("confirmed authenticator status missing")
	}
	return secret, recovery
}

// confirmForm builds a confirmed submission for the shared confirmation step.
func confirmForm(fields url.Values, password, code string) url.Values {
	if fields == nil {
		fields = url.Values{}
	}
	fields.Set("reauth", "yes")
	fields.Set("confirm_password", password)
	if code != "" {
		fields.Set("confirm_code", code)
	}
	return fields
}
