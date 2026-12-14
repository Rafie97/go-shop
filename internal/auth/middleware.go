package auth

import (
	"context"
	"net/http"
	"strings"
)

type contextKey string

const (
	SessionContextKey contextKey = "session"
)

type Middleware struct {
	sessions *SessionManager
}

func NewMiddleware(sessions *SessionManager) *Middleware {
	return &Middleware{sessions: sessions}
}

// SessionMiddleware extracts and validates the session from cookie or Authorization header
func (m *Middleware) SessionMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var token string

		// Try cookie first
		if cookie, err := r.Cookie("session"); err == nil {
			token = cookie.Value
		}

		// Fall back to Authorization header
		if token == "" {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "Bearer ") {
				token = strings.TrimPrefix(auth, "Bearer ")
			}
		}

		if token != "" {
			session, err := m.sessions.Validate(r.Context(), token)
			if err == nil {
				ctx := context.WithValue(r.Context(), SessionContextKey, session)
				r = r.WithContext(ctx)
			}
		}

		next.ServeHTTP(w, r)
	})
}

// RequireAuth redirects to login if not authenticated
func (m *Middleware) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := GetSession(r.Context())
		if session == nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireUser returns the current session. For guests it redirects to
// /login (using HX-Redirect for HTMX requests) and returns nil; the caller
// must return immediately when it gets nil.
func RequireUser(w http.ResponseWriter, r *http.Request) *SessionData {
	if s := GetSession(r.Context()); s != nil {
		return s
	}
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/login")
		w.WriteHeader(http.StatusOK)
		return nil
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
	return nil
}

// RequireAdmin checks for admin role
func (m *Middleware) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := GetSession(r.Context())
		if session == nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		if session.Role != "admin" && session.Role != "manager" {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireSetupComplete redirects to setup if no admin exists
func (m *Middleware) RequireSetupComplete(pool interface{ QueryRow(context.Context, string, ...any) interface{ Scan(...any) error } }) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Setup check is done in handler for simplicity
			next.ServeHTTP(w, r)
		})
	}
}

// RequireSetupIncomplete only allows access if setup is not done
func (m *Middleware) RequireSetupIncomplete(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Check will be done in handler
		next.ServeHTTP(w, r)
	})
}

// GetSession retrieves the session from context
func GetSession(ctx context.Context) *SessionData {
	session, _ := ctx.Value(SessionContextKey).(*SessionData)
	return session
}

// IsAuthenticated checks if user is logged in
func IsAuthenticated(ctx context.Context) bool {
	return GetSession(ctx) != nil
}

// IsAdmin checks if user has admin or manager role
func IsAdmin(ctx context.Context) bool {
	session := GetSession(ctx)
	return session != nil && (session.Role == "admin" || session.Role == "manager")
}
