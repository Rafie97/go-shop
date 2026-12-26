package admin

import (
	"errors"
	"log"
	"net/http"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
)

func bitcoinForbidden(err error) bool {
	return errors.Is(err, services.ErrOwnerOnly) || errors.Is(err, services.ErrForbidden)
}

func (h *Handler) requireCurrentOwner(w http.ResponseWriter, r *http.Request, session *auth.SessionData) bool {
	if err := h.Services.Bitcoin.RequireOwner(r.Context(), session.UserID); err != nil {
		if bitcoinForbidden(err) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return false
		}
		log.Printf("admin: checking bitcoin owner: %v", err)
		http.Error(w, "Failed to confirm", http.StatusInternalServerError)
		return false
	}
	return true
}

func (h *Handler) renderBitcoinForCurrentOwner(w http.ResponseWriter, r *http.Request, session *auth.SessionData, message, errorMsg string) {
	if !h.requireCurrentOwner(w, r, session) {
		return
	}
	h.renderBitcoin(w, r, message, errorMsg)
}

// BitcoinAddress saves a new Lightning address. ConfirmRequired already asked
// for the owner's password and code.
func (h *Handler) BitcoinAddress(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if !h.requireCurrentOwner(w, r, session) || !h.requireOwnerAuthenticator(w, r) {
		return
	}
	address := r.PostFormValue("address")
	if _, err := h.Services.Bitcoin.SetAddress(r.Context(), session.UserID, address); err != nil {
		switch {
		case bitcoinForbidden(err):
			http.Error(w, "Forbidden", http.StatusForbidden)
		case errors.Is(err, services.ErrBitcoinAddress):
			h.renderBitcoin(w, r, "", "That is not a valid Lightning address, such as mystore@example.com.")
		default:
			log.Printf("admin: saving bitcoin address: %v", err)
			http.Error(w, "Failed to save the address", http.StatusInternalServerError)
		}
		return
	}
	http.Redirect(w, r, "/admin/bitcoin?msg=saved", http.StatusSeeOther)
}

// BitcoinTest starts a 1000-sat test invoice for the saved address.
func (h *Handler) BitcoinTest(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if !h.requireCurrentOwner(w, r, session) || !h.requireOwnerAuthenticator(w, r) {
		return
	}
	settings, err := h.Services.Bitcoin.Get(r.Context())
	if err != nil || settings.Address == "" {
		h.renderBitcoin(w, r, "", "Save a Lightning address first.")
		return
	}
	if settings.AddressAt == nil {
		h.renderBitcoin(w, r, "", "Save the same address again before testing it.")
		return
	}
	if _, err := h.Services.Payments.CreateTestInvoice(r.Context(), session.UserID); err != nil {
		switch {
		case bitcoinForbidden(err):
			http.Error(w, "Forbidden", http.StatusForbidden)
		case errors.Is(err, services.ErrBitcoinAddress):
			h.renderBitcoin(w, r, "", "The address changed. Make a new test invoice.")
		default:
			log.Printf("admin: creating bitcoin test invoice: %v", err)
			h.renderBitcoin(w, r, "", "The wallet did not give a test invoice. Check the address and that the wallet can confirm payments.")
		}
		return
	}
	http.Redirect(w, r, "/admin/bitcoin", http.StatusSeeOther)
}

// BitcoinTestPaid records that the owner says the test money arrived. The
// test invoice must be paid first (the wallet's proof decides that).
func (h *Handler) BitcoinTestPaid(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if !h.requireCurrentOwner(w, r, session) || !h.requireOwnerAuthenticator(w, r) {
		return
	}
	paymentID, err := uuid.Parse(r.PostFormValue("payment_id"))
	if err != nil {
		h.renderBitcoinForCurrentOwner(w, r, session, "", "Choose the test invoice first.")
		return
	}
	payment, err := h.Services.Payments.GetPayment(r.Context(), paymentID)
	if err != nil {
		h.renderBitcoinForCurrentOwner(w, r, session, "", "Choose the test invoice first.")
		return
	}
	if payment.OrderID != nil {
		h.renderBitcoinForCurrentOwner(w, r, session, "", "Choose the test invoice first.")
		return
	}
	checked, err := h.Services.Payments.CheckPayment(r.Context(), paymentID)
	if err != nil {
		log.Printf("admin: checking bitcoin test payment: %v", err)
		h.renderBitcoinForCurrentOwner(w, r, session, "", "Could not check the test payment with the wallet. Try again.")
		return
	}
	if err := h.Services.Bitcoin.ConfirmTest(r.Context(), session.UserID, checked); err != nil {
		switch {
		case bitcoinForbidden(err):
			http.Error(w, "Forbidden", http.StatusForbidden)
		case errors.Is(err, services.ErrBitcoinAddress):
			h.renderBitcoinForCurrentOwner(w, r, session, "", "The address changed. Make a new test invoice.")
		case errors.Is(err, services.ErrBitcoinTestPayment):
			h.renderBitcoinForCurrentOwner(w, r, session, "", "The wallet has not confirmed the test payment yet.")
		default:
			log.Printf("admin: confirming bitcoin test: %v", err)
			http.Error(w, "Failed to confirm the test", http.StatusInternalServerError)
		}
		return
	}
	http.Redirect(w, r, "/admin/bitcoin?msg=tested", http.StatusSeeOther)
}

// BitcoinOff turns bitcoin off at once. Any admin with the emergency
// permission may do this, without a code.
func (h *Handler) BitcoinOff(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if err := h.Services.Bitcoin.EmergencyOff(r.Context(), session.UserID); err != nil {
		if bitcoinForbidden(err) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		log.Printf("admin: turning bitcoin off: %v", err)
		http.Error(w, "Failed to turn bitcoin off", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/admin/bitcoin?msg=off", http.StatusSeeOther)
}

// BitcoinOn turns bitcoin back on after an emergency stop, for the owner.
func (h *Handler) BitcoinOn(w http.ResponseWriter, r *http.Request) {
	session := auth.GetSession(r.Context())
	if session == nil {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if !h.requireCurrentOwner(w, r, session) || !h.requireOwnerAuthenticator(w, r) {
		return
	}
	if err := h.Services.Bitcoin.TurnOn(r.Context(), session.UserID); err != nil {
		switch {
		case bitcoinForbidden(err):
			http.Error(w, "Forbidden", http.StatusForbidden)
		case errors.Is(err, services.ErrBitcoinNotTested):
			h.renderBitcoin(w, r, "", "The address has not passed its test payment yet.")
		default:
			log.Printf("admin: turning bitcoin on: %v", err)
			http.Error(w, "Failed to turn bitcoin on", http.StatusInternalServerError)
		}
		return
	}
	http.Redirect(w, r, "/admin/bitcoin?msg=on", http.StatusSeeOther)
}
