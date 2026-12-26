package admin

import (
	"encoding/base64"
	"log"
	"net/http"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/admin"
	"github.com/skip2/go-qrcode"
)

// BitcoinPageData is what the bitcoin page shows.
type BitcoinPageData struct {
	Settings    *services.BitcoinSettings
	ChangedText string
	Test        *services.Payment
	TestQR      string
	HasAuth     bool
	IsOwner     bool
	Message     string
	ErrorMsg    string
}

// Bitcoin shows the owner's Lightning address state. Any admin with the
// bitcoin emergency permission may open it and turn bitcoin off at once.
func (h *Handler) Bitcoin(w http.ResponseWriter, r *http.Request) {
	message := ""
	switch r.URL.Query().Get("msg") {
	case "saved":
		message = "Address saved. Pay the test invoice to turn bitcoin on."
	case "tested":
		message = "The test payment arrived. Shoppers can now pay with bitcoin."
	case "off":
		message = "Bitcoin is off. Shoppers pay at the till."
	case "on":
		message = "Bitcoin is on again."
	}
	h.renderBitcoin(w, r, message, "")
}

func (h *Handler) renderBitcoin(w http.ResponseWriter, r *http.Request, message, errorMsg string) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	settings, err := h.Services.Bitcoin.Get(ctx)
	if err != nil {
		log.Printf("admin: loading bitcoin settings: %v", err)
		http.Error(w, "Failed to load bitcoin settings", http.StatusInternalServerError)
		return
	}
	// Legacy rows may carry verified/enabled without an address version; show
	// them as unverified until the owner re-saves the address.
	if settings.AddressAt == nil && (settings.Verified || settings.Enabled) {
		display := *settings
		display.Verified = false
		display.Enabled = false
		settings = &display
	}
	hasAuth, err := h.Auth.HasConfirmedAuthenticator(ctx, session.UserID)
	if err != nil {
		log.Printf("admin: checking authenticator: %v", err)
		http.Error(w, "Failed to load bitcoin settings", http.StatusInternalServerError)
		return
	}
	data := admin.BitcoinPageData{
		Settings: settings, HasAuth: hasAuth, IsOwner: session.IsOwner,
		Message: message, ErrorMsg: errorMsg,
	}
	if settings.ChangedAt != nil {
		data.ChangedText = settings.ChangedAt.UTC().Format("Jan 2, 2006 15:04 UTC")
	}
	if settings.Address != "" {
		payments, err := h.Services.Payments.TestInvoices(r.Context(), settings.Address)
		if err != nil {
			log.Printf("admin: loading test invoices: %v", err)
		} else {
			for i := range payments {
				if settings.AddressAt == nil || payments[i].CreatedAt.Before(*settings.AddressAt) {
					continue
				}
				test := payments[i]
				if test.Status == services.PaymentPending {
					if checked, err := h.Services.Payments.CheckPayment(ctx, test.ID); err == nil {
						test = *checked
					}
				}
				data.Test = &test
				if test.Status == services.PaymentPending {
					data.TestQR = lightningQRDataURL(test.Invoice)
				}
				break
			}
		}
	}
	admin.BitcoinPage(data, h.getAdminUser(r)).Render(r.Context(), w)
}

func lightningQRDataURL(invoice string) string {
	png, err := qrcode.Encode("lightning:"+invoice, qrcode.Medium, 256)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

// requireOwnerAuthenticator reports whether the signed-in owner has linked an
// authenticator app; changing the address, confirming the test and turning
// bitcoin on need one (CLAUDE.md).
func (h *Handler) requireOwnerAuthenticator(w http.ResponseWriter, r *http.Request) bool {
	session := auth.GetSession(r.Context())
	if session == nil {
		return false
	}
	has, err := h.Auth.HasConfirmedAuthenticator(r.Context(), session.UserID)
	if err != nil {
		log.Printf("admin: checking authenticator: %v", err)
		http.Error(w, "Failed to confirm", http.StatusInternalServerError)
		return false
	}
	if !has {
		h.renderBitcoin(w, r, "", "Link an authenticator app first: changing the bitcoin address needs a code from it.")
		return false
	}
	return true
}
