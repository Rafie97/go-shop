package pages

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/templates/pages"
)

// ResetOwnerPage renders the form opened by the reset-owner link. The token
// arrives in the URL fragment and is copied into the hidden field by app.js.
func (h *Handler) ResetOwnerPage(w http.ResponseWriter, r *http.Request) {
	pages.ResetOwner("").Render(r.Context(), w)
}

// ResetOwnerSubmit sets a new password from a one-time reset link. On success
// the owner is signed in and sent to link a new authenticator app; every old
// session and device cookie is already invalid.
func (h *Handler) ResetOwnerSubmit(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		pages.ResetOwner("Invalid form data").Render(r.Context(), w)
		return
	}
	token := strings.TrimSpace(r.FormValue("token"))
	password := r.FormValue("password")
	confirm := r.FormValue("confirm_password")

	if token == "" {
		pages.ResetOwner("This reset link is invalid or has expired.").Render(r.Context(), w)
		return
	}
	if password != confirm {
		pages.ResetOwner("Passwords do not match").Render(r.Context(), w)
		return
	}
	if len(password) < 8 {
		pages.ResetOwner("Password must be at least 8 characters").Render(r.Context(), w)
		return
	}
	if len([]byte(password)) > auth.MaxPasswordBytes {
		pages.ResetOwner("Password must be at most 72 bytes").Render(r.Context(), w)
		return
	}

	session, err := h.Auth.ResetOwner(r.Context(), token, password, time.Now())
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrResetInvalid):
			pages.ResetOwner("This reset link is invalid or has expired.").Render(r.Context(), w)
		case errors.Is(err, auth.ErrLoginBusy), errors.Is(err, auth.ErrLoginTimeout):
			w.WriteHeader(http.StatusTooManyRequests)
			pages.ResetOwner("Too many reset attempts right now. Wait a few seconds, then reopen your original reset link.").Render(r.Context(), w)
		case errors.Is(err, auth.ErrSessionStale):
			pages.ResetOwner("Your password was reset, but the account changed again before you were signed in. Sign in with your new password, or request a fresh reset link.").Render(r.Context(), w)
		default:
			log.Printf("reset-owner: %v", err)
			http.Error(w, "Failed to reset owner login", http.StatusInternalServerError)
		}
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "session",
		Value:    session.Token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   h.Config.SecureCookies(),
		MaxAge:   int(h.Config.SessionExpiry.Seconds()),
	})
	if c := h.Auth.DeviceCookieFor(session.UserID, session.DeviceEpoch, ""); c != nil {
		http.SetCookie(w, c)
	}
	http.Redirect(w, r, "/admin/authenticator?reset=1", http.StatusSeeOther)
}
