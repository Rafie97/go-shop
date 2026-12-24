package router

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/auth"
)

func TestConfirmStepLocksAfterFiveWrongCodes(t *testing.T) {
	f := newBitcoinFixture(t)
	f.h.Auth.LoginGuard = auth.NewLoginGuard(4, 3, 5, time.Millisecond, 2*time.Millisecond)
	ownerID := seedOwner(t, f.h)
	token := mustSession(t, f.h, ownerID)
	_, recovery := linkViaHTTP(t, f.r, token)

	for i := 0; i < 5; i++ {
		rec := postValues(f.r, "/admin/bitcoin/on", confirmed(nil, "password123", "000000"), token)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Wrong password or code.") {
			t.Fatalf("wrong confirm code %d = %d", i+1, rec.Code)
		}
	}
	rec := postValues(f.r, "/admin/bitcoin/on", confirmed(nil, "password123", recovery[0]), token)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Too many wrong codes") {
		t.Fatalf("confirm after lock = %d", rec.Code)
	}
}

func TestLoginCodeStepLocksAfterFiveWrongCodes(t *testing.T) {
	f := newBitcoinFixture(t)
	f.h.Auth.LoginGuard = auth.NewLoginGuard(4, 3, 5, time.Millisecond, 2*time.Millisecond)
	ownerID := seedOwner(t, f.h)
	token := mustSession(t, f.h, ownerID)
	_, recovery := linkViaHTTP(t, f.r, token)

	rec := postForm(f.r, "/admin/login", url.Values{"username": {"owner"}, "password": {"password123"}}, "")
	match := challengePattern.FindStringSubmatch(rec.Body.String())
	if len(match) != 2 {
		t.Fatalf("login code page = %d", rec.Code)
	}
	challenge := match[1]
	for i := 0; i < 5; i++ {
		rec = postForm(f.r, "/admin/login", url.Values{"challenge": {challenge}, "code": {"000000"}}, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Invalid code. Try again.") {
			t.Fatalf("wrong login code %d = %d", i+1, rec.Code)
		}
	}
	rec = postForm(f.r, "/admin/login", url.Values{"challenge": {challenge}, "code": {recovery[0]}}, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Too many wrong codes") {
		t.Fatalf("login code after lock = %d", rec.Code)
	}
}
