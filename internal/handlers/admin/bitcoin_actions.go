package admin

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/services"
)

// bitcoinAddressChange names the activity-log action and old value for saving
// an address. previous may be nil when nothing could be read.
func bitcoinAddressChange(previous *services.BitcoinSettings, address string) (action, old string) {
	if previous == nil {
		return "bitcoin.address.set", ""
	}
	if previous.Address != "" && previous.Address != strings.TrimSpace(address) {
		return "bitcoin.address.changed", previous.Address
	}
	return "bitcoin.address.set", previous.Address
}

// BitcoinAddress saves a new Lightning address. ConfirmRequired already asked
// for the owner's password and code.
func (h *Handler) BitcoinAddress(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form", http.StatusBadRequest)
		return
	}
	if !h.requireOwnerAuthenticator(w, r) {
		return
	}
	previous, err := h.Services.Bitcoin.Get(r.Context())
	if err != nil {
		log.Printf("admin: loading bitcoin settings: %v", err)
		http.Error(w, "Failed to save the address", http.StatusInternalServerError)
		return
	}
	address := r.PostFormValue("address")
	if _, err := h.Services.Bitcoin.SetAddress(r.Context(), address); err != nil {
		if errors.Is(err, services.ErrBitcoinAddress) {
			h.renderBitcoin(w, r, "", "That is not a valid Lightning address, such as mystore@example.com.")
		} else {
			log.Printf("admin: saving bitcoin address: %v", err)
			http.Error(w, "Failed to save the address", http.StatusInternalServerError)
		}
		return
	}
	action, old := bitcoinAddressChange(previous, address)
	h.logActivity(r, action, "bitcoin", old, strings.TrimSpace(address))
	http.Redirect(w, r, "/admin/bitcoin?msg=saved", http.StatusSeeOther)
}

// BitcoinTest starts a 1000-sat test invoice for the saved address.
func (h *Handler) BitcoinTest(w http.ResponseWriter, r *http.Request) {
	if !h.requireOwnerAuthenticator(w, r) {
		return
	}
	settings, err := h.Services.Bitcoin.Get(r.Context())
	if err != nil || settings.Address == "" {
		h.renderBitcoin(w, r, "", "Save a Lightning address first.")
		return
	}
	if _, err := h.Services.Payments.CreateTestInvoice(r.Context(), settings.Address); err != nil {
		log.Printf("admin: creating bitcoin test invoice: %v", err)
		h.renderBitcoin(w, r, "", "The wallet did not give a test invoice. Check the address and that the wallet can confirm payments.")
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
	if !h.requireOwnerAuthenticator(w, r) {
		return
	}
	paymentID, err := uuid.Parse(r.PostFormValue("payment_id"))
	if err != nil {
		h.renderBitcoin(w, r, "", "Choose the test invoice first.")
		return
	}
	if _, err := h.Services.Payments.GetPayment(r.Context(), paymentID); err != nil {
		h.renderBitcoin(w, r, "", "Choose the test invoice first.")
		return
	}
	checked, err := h.Services.Payments.CheckPayment(r.Context(), paymentID)
	if err != nil {
		log.Printf("admin: checking bitcoin test payment: %v", err)
		h.renderBitcoin(w, r, "", "Could not check the test payment with the wallet. Try again.")
		return
	}
	if err := h.Services.Bitcoin.ConfirmTest(r.Context(), checked); err != nil {
		if errors.Is(err, services.ErrBitcoinTestPayment) {
			h.renderBitcoin(w, r, "", "The wallet has not confirmed the test payment yet.")
		} else {
			log.Printf("admin: confirming bitcoin test: %v", err)
			http.Error(w, "Failed to confirm the test", http.StatusInternalServerError)
		}
		return
	}
	h.logActivity(r, "bitcoin.test", "bitcoin", "", checked.Address)
	http.Redirect(w, r, "/admin/bitcoin?msg=tested", http.StatusSeeOther)
}

// BitcoinOff turns bitcoin off at once. Any admin with the emergency
// permission may do this, without a code.
func (h *Handler) BitcoinOff(w http.ResponseWriter, r *http.Request) {
	if err := h.Services.Bitcoin.EmergencyOff(r.Context()); err != nil {
		log.Printf("admin: turning bitcoin off: %v", err)
		http.Error(w, "Failed to turn bitcoin off", http.StatusInternalServerError)
		return
	}
	h.logActivity(r, "bitcoin.off", "bitcoin", "", "")
	http.Redirect(w, r, "/admin/bitcoin?msg=off", http.StatusSeeOther)
}

// BitcoinOn turns bitcoin back on after an emergency stop, for the owner.
func (h *Handler) BitcoinOn(w http.ResponseWriter, r *http.Request) {
	if !h.requireOwnerAuthenticator(w, r) {
		return
	}
	if err := h.Services.Bitcoin.TurnOn(r.Context()); err != nil {
		if errors.Is(err, services.ErrBitcoinNotTested) {
			h.renderBitcoin(w, r, "", "The address has not passed its test payment yet.")
			return
		}
		log.Printf("admin: turning bitcoin on: %v", err)
		http.Error(w, "Failed to turn bitcoin on", http.StatusInternalServerError)
		return
	}
	h.logActivity(r, "bitcoin.on", "bitcoin", "", "")
	http.Redirect(w, r, "/admin/bitcoin?msg=on", http.StatusSeeOther)
}
