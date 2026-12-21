package admin

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"sort"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/reqinfo"
	"github.com/rafa/go-shop/templates/admin"
)

// ConfirmRequired wraps a sensitive admin action with the shared "confirm
// it's you" step. A request without reauth=yes gets a confirmation page
// carrying the form's fields; the confirmed request must give the user's
// password and, when an authenticator is linked, a valid code (or recovery
// code). The check covers one request, never the whole session.
func (h *Handler) ConfirmRequired(label string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session := auth.GetSession(r.Context())
		if session == nil {
			http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid form", http.StatusBadRequest)
			return
		}
		needCode, err := h.Auth.HasConfirmedAuthenticator(r.Context(), session.UserID)
		if err != nil {
			log.Printf("admin: checking authenticator: %v", err)
			http.Error(w, "Failed to confirm", http.StatusInternalServerError)
			return
		}
		if r.PostFormValue("reauth") != "yes" {
			h.renderConfirm(w, r, label, r.PostForm, needCode, "")
			return
		}
		ipKey := reqinfo.IPKey(reqinfo.Get(r.Context()).ClientIP)
		err = h.Auth.VerifyReauth(r.Context(), r, session.UserID, session.Username,
			r.PostFormValue("confirm_password"), r.PostFormValue("confirm_code"), ipKey)
		if err != nil {
			switch {
			case errors.Is(err, auth.ErrLoginBusy), errors.Is(err, auth.ErrLoginTimeout):
				w.WriteHeader(http.StatusTooManyRequests)
				h.renderConfirm(w, r, label, r.PostForm, needCode, "Too many attempts right now. Wait a few seconds and try again.")
			case errors.Is(err, auth.ErrReauthFailed):
				h.renderConfirm(w, r, label, r.PostForm, needCode, "Wrong password or code.")
			case errors.Is(err, auth.ErrCodeLocked):
				h.renderConfirm(w, r, label, r.PostForm, needCode, "Too many wrong codes. Wait a few minutes and try again.")
			default:
				log.Printf("admin: confirming %q: %v", label, err)
				http.Error(w, "Failed to confirm", http.StatusInternalServerError)
			}
			return
		}
		next(w, r)
	}
}

// confirmFields copies the original form back into hidden inputs, dropping
// the confirmation fields so no password is ever echoed into the page.
func confirmFields(values url.Values) []admin.ConfirmField {
	keys := make([]string, 0, len(values))
	for name := range values {
		switch name {
		case "reauth", "confirm_password", "confirm_code":
			continue
		}
		keys = append(keys, name)
	}
	sort.Strings(keys)
	fields := make([]admin.ConfirmField, 0, len(keys))
	for _, name := range keys {
		for _, value := range values[name] {
			fields = append(fields, admin.ConfirmField{Name: name, Value: value})
		}
	}
	return fields
}

func (h *Handler) renderConfirm(w http.ResponseWriter, r *http.Request, label string, values url.Values, needCode bool, errorMsg string) {
	admin.ConfirmPage(label, r.URL.RequestURI(), confirmFields(values), needCode, errorMsg, h.getAdminUser(r)).Render(r.Context(), w)
}
