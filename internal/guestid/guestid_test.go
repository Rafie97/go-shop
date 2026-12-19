package guestid

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/reqinfo"
)

func testSigner(secure bool) *Signer {
	return New([]byte("0123456789abcdef0123456789abcdef"), secure)
}

func TestSignAndVerify(t *testing.T) {
	s := testSigner(false)
	id := s.NewID()
	if id == "" {
		t.Fatal("NewID returned empty string")
	}
	signed := s.Sign(id)

	got, ok := s.Verify(signed)
	if !ok || got != id {
		t.Fatalf("Verify(%q) = %q, %v", signed, got, ok)
	}

	// Tampered signature and tampered ID must both fail.
	last := signed[len(signed)-1]
	flipped := byte('0')
	if last == '0' {
		flipped = '1'
	}
	if _, ok := s.Verify(signed[:len(signed)-1] + string(flipped)); ok {
		t.Fatal("tampered signature should not verify")
	}
	if _, ok := s.Verify("x" + signed); ok {
		t.Fatal("tampered id should not verify")
	}
	if _, ok := s.Verify("no-dot"); ok {
		t.Fatal("malformed value should not verify")
	}
	other := New([]byte("ffffffffffffffffffffffffffffffff"), false)
	if _, ok := other.Verify(signed); ok {
		t.Fatal("different key should not verify")
	}
}

func captureGuest(t *testing.T, signer *Signer, path string, cookies []*http.Cookie) (string, *httptest.ResponseRecorder) {
	t.Helper()
	var guest string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		guest = reqinfo.Get(r.Context()).GuestID
	})
	handler := reqinfo.Middleware(nil)(signer.Middleware(next))
	req := httptest.NewRequest(http.MethodGet, "http://shop.lan"+path, nil)
	req.RemoteAddr = "192.168.1.20:4567"
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return guest, rec
}

func TestMiddlewareIssuesCookieButNoGuestOnFirstRequest(t *testing.T) {
	s := testSigner(false)
	guest, rec := captureGuest(t, s, "/scan", nil)
	if guest != "" {
		t.Fatalf("first request GuestID = %q, want empty (counts only against IP)", guest)
	}

	cookies := rec.Result().Cookies()
	var issued *http.Cookie
	for _, c := range cookies {
		if c.Name == CookieName {
			issued = c
		}
	}
	if issued == nil {
		t.Fatal("expected a guest cookie to be set")
	}
	if !issued.HttpOnly || issued.SameSite != http.SameSiteLaxMode || issued.Path != "/" {
		t.Fatalf("unexpected cookie attributes: %+v", issued)
	}
	if issued.Secure {
		t.Fatal("Secure should be false when PUBLIC_URL is not https")
	}
	if id, ok := s.Verify(issued.Value); !ok || id == "" {
		t.Fatal("issued cookie should verify")
	}
}

func TestMiddlewareMarksSecureCookieWhenHTTPS(t *testing.T) {
	s := testSigner(true)
	_, rec := captureGuest(t, s, "/", nil)
	for _, c := range rec.Result().Cookies() {
		if c.Name == CookieName && !c.Secure {
			t.Fatal("guest cookie should be Secure over https")
		}
	}
}

func TestMiddlewareAcceptsValidCookieAndRejectsTamperedOne(t *testing.T) {
	s := testSigner(false)
	id := s.NewID()
	valid := &http.Cookie{Name: CookieName, Value: s.Sign(id)}

	guest, rec := captureGuest(t, s, "/scan", []*http.Cookie{valid})
	if guest != id {
		t.Fatalf("GuestID = %q, want %q", guest, id)
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Fatal("valid cookie should not be re-issued")
	}

	tampered := &http.Cookie{Name: CookieName, Value: s.Sign(id) + "x"}
	guest, rec = captureGuest(t, s, "/scan", []*http.Cookie{tampered})
	if guest != "" {
		t.Fatalf("tampered cookie GuestID = %q, want empty", guest)
	}
	if len(rec.Result().Cookies()) != 1 {
		t.Fatal("tampered cookie should be replaced with a fresh one")
	}
}

func TestMiddlewareSkipsStaticAndAPI(t *testing.T) {
	s := testSigner(false)
	for _, path := range []string{"/static/css/app.css", "/api/health", "/api/setup/status"} {
		guest, rec := captureGuest(t, s, path, nil)
		if guest != "" {
			t.Fatalf("%s GuestID = %q, want empty", path, guest)
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Fatalf("%s should not set a guest cookie", path)
		}
	}
}

func TestSignerValuesAreURLSafeHex(t *testing.T) {
	s := testSigner(false)
	signed := s.Sign(s.NewID())
	if strings.ContainsAny(signed, " ;,") {
		t.Fatalf("signed value contains unsafe characters: %q", signed)
	}
}
