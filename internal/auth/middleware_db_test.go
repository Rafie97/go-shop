package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionMiddlewareAndGuards(t *testing.T) {
	a, ctx, userID, _, _ := newAuthWithOwner(t)
	session, err := a.Sessions.Create(ctx, userID)
	if err != nil {
		t.Fatal(err)
	}
	mw := NewMiddleware(a.Sessions)

	var saw *SessionData
	handler := mw.SessionMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		saw = GetSession(r.Context())
		w.WriteHeader(http.StatusNoContent)
	}))

	req := httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.AddCookie(&http.Cookie{Name: "session", Value: session.Token})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if saw == nil || saw.UserID != userID || saw.Username != "owner" {
		t.Fatalf("cookie session = %+v", saw)
	}

	saw = nil
	req = httptest.NewRequest(http.MethodGet, "/admin", nil)
	req.Header.Set("Authorization", "Bearer "+session.Token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if saw == nil || saw.UserID != userID {
		t.Fatal("bearer session missing")
	}

	for i, setup := range []func(*http.Request){
		func(r *http.Request) {},
		func(r *http.Request) { r.Header.Set("Authorization", "Basic x") },
		func(r *http.Request) { r.AddCookie(&http.Cookie{Name: "session", Value: "bad-token"}) },
	} {
		saw = &SessionData{}
		req = httptest.NewRequest(http.MethodGet, "/admin", nil)
		setup(req)
		rec = httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if saw != nil {
			t.Fatalf("anonymous request %d got session %+v", i, saw)
		}
	}
	if GetSession(context.Background()) != nil {
		t.Fatal("GetSession(empty) is not nil")
	}

	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	withSession := func(s *SessionData) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/admin/secret", nil)
		return r.WithContext(context.WithValue(r.Context(), SessionContextKey, s))
	}
	run := func(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	owner := &SessionData{UserID: userID, Username: "owner", IsOwner: true}
	staff := &SessionData{UserID: userID, Username: "staff", Permissions: []string{PermOrders}}

	rec = run(mw.RequireSession(okHandler), httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
		t.Fatalf("RequireSession anonymous = %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := run(mw.RequireSession(okHandler), withSession(staff)); rec.Code != http.StatusOK {
		t.Fatalf("RequireSession signed in = %d", rec.Code)
	}

	for _, tc := range []struct {
		name    string
		session *SessionData
		perm    string
		want    int
	}{
		{"anonymous", nil, PermOrders, http.StatusSeeOther},
		{"allowed", staff, PermOrders, http.StatusOK},
		{"forbidden", staff, PermItems, http.StatusForbidden},
		{"owner passes", owner, PermItems, http.StatusOK},
		{"unknown permission", owner, "not-a-permission", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.session != nil {
			req = withSession(tc.session)
		}
		rec := run(mw.RequirePermission(tc.perm)(okHandler), req)
		if rec.Code != tc.want {
			t.Fatalf("%s: RequirePermission(%s) = %d, want %d", tc.name, tc.perm, rec.Code, tc.want)
		}
	}

	for _, tc := range []struct {
		name    string
		session *SessionData
		want    int
	}{
		{"anonymous", nil, http.StatusSeeOther},
		{"staff", staff, http.StatusForbidden},
		{"owner", owner, http.StatusOK},
	} {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		if tc.session != nil {
			req = withSession(tc.session)
		}
		rec := run(mw.RequireOwner(okHandler), req)
		if rec.Code != tc.want {
			t.Fatalf("%s: RequireOwner = %d, want %d", tc.name, rec.Code, tc.want)
		}
	}

	var nilSession *SessionData
	if nilSession.HasPermission(PermOrders) {
		t.Fatal("nil session passed a permission check")
	}
	if (&SessionData{Permissions: []string{"bogus"}}).HasPermission("bogus") {
		t.Fatal("unknown permission was granted")
	}
}
