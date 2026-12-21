package admin

import (
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/templates/admin"
	"github.com/skip2/go-qrcode"
)

// AuthenticatorPage shows the signed-in user's authenticator status and,
// while a link is in progress, its QR code.
func (h *Handler) AuthenticatorPage(w http.ResponseWriter, r *http.Request) {
	data := admin.AuthenticatorPageData{}
	if r.URL.Query().Get("reset") == "1" {
		data.Message = "Your password was reset. Link a new authenticator app."
	}
	h.renderAuthenticator(w, r, data)
}

func (h *Handler) renderAuthenticator(w http.ResponseWriter, r *http.Request, data admin.AuthenticatorPageData) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	status, err := h.Auth.AuthenticatorStatus(r.Context(), session.UserID)
	if err != nil {
		log.Printf("admin: loading authenticator status: %v", err)
		http.Error(w, "Failed to load authenticator", http.StatusInternalServerError)
		return
	}
	data.Confirmed = status.Confirmed
	data.Pending = status.Pending
	data.RecoveryRemaining = status.RecoveryRemaining
	if status.Pending {
		if secret, err := h.Auth.PendingSecret(r.Context(), session.UserID); err == nil {
			data.Secret = secret
			data.QRDataURL = totpQRDataURL("Go Shop", session.Username, secret)
		}
	}
	admin.AuthenticatorPage(data, h.getAdminUser(r)).Render(r.Context(), w)
}

func totpQRDataURL(issuer, account, secret string) string {
	uri := "otpauth://totp/" + url.PathEscape(issuer) + ":" + url.PathEscape(account) +
		"?secret=" + url.QueryEscape(secret) +
		"&issuer=" + url.QueryEscape(issuer) +
		"&algorithm=SHA1&digits=6&period=30"
	png, err := qrcode.Encode(uri, qrcode.Medium, 256)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

// AuthenticatorStart begins (or replaces) an authenticator link. The route is
// wrapped with ConfirmRequired, so the password (and current code when one is
// already linked) was checked before this runs.
func (h *Handler) AuthenticatorStart(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	if _, err := h.Auth.BeginLinking(r.Context(), session.UserID, time.Now()); err != nil {
		log.Printf("admin: starting authenticator link: %v", err)
		http.Error(w, "Failed to start linking", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/authenticator", http.StatusSeeOther)
}

// AuthenticatorConfirm finishes linking with the first code and shows the new
// recovery codes once.
func (h *Handler) AuthenticatorConfirm(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	codes, err := h.Auth.ConfirmLinking(r.Context(), session.UserID, r.PostFormValue("code"), time.Now())
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidCode):
			h.renderAuthenticator(w, r, admin.AuthenticatorPageData{ErrorMsg: "That code did not match. Check the time on your phone and try again."})
		case errors.Is(err, auth.ErrCodeLocked):
			h.renderAuthenticator(w, r, admin.AuthenticatorPageData{ErrorMsg: "Too many wrong codes. Wait a few minutes and try again."})
		case errors.Is(err, auth.ErrNoPendingLink):
			h.renderAuthenticator(w, r, admin.AuthenticatorPageData{ErrorMsg: "There is no link in progress. Start again."})
		default:
			log.Printf("admin: confirming authenticator link: %v", err)
			http.Error(w, "Failed to link authenticator", http.StatusInternalServerError)
		}
		return
	}
	admin.AuthenticatorRecoveryCodesPage(codes, h.getAdminUser(r)).Render(r.Context(), w)
}

// AuthenticatorNewRecoveryCodes replaces the recovery codes after the
// confirmation step and shows the new ones once.
func (h *Handler) AuthenticatorNewRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	codes, err := h.Auth.RegenerateRecoveryCodes(r.Context(), session.UserID, time.Now())
	if err != nil {
		if errors.Is(err, auth.ErrNoAuthenticator) {
			h.renderAuthenticator(w, r, admin.AuthenticatorPageData{ErrorMsg: "Link an authenticator app first."})
			return
		}
		log.Printf("admin: generating recovery codes: %v", err)
		http.Error(w, "Failed to generate recovery codes", http.StatusInternalServerError)
		return
	}
	admin.AuthenticatorRecoveryCodesPage(codes, h.getAdminUser(r)).Render(r.Context(), w)
}
