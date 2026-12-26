package partials

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/templates/pages"
	"github.com/skip2/go-qrcode"
)

// paymentVisibleFor is how long the shopper sees an invoice before the page
// hides it and offers "Get a new code".
const paymentVisibleFor = 5 * time.Minute

// invoiceQRDataURL draws the invoice as a QR code for the shopper's screen.
func invoiceQRDataURL(invoice string) string {
	png, err := qrcode.Encode("lightning:"+invoice, qrcode.Medium, 256)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}

// OrderPay creates (or reuses) a Lightning invoice for an open order. The
// random order ID is the permission to pay it. Wallet, price or bitcoin
// failures all answer "pay at the till", never an error page.
func (h *Handler) OrderPay(w http.ResponseWriter, r *http.Request) {
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		pages.PaymentFallback().Render(r.Context(), w)
		return
	}
	order, err := h.Services.Orders.Get(r.Context(), orderID)
	if err != nil {
		pages.PaymentFallback().Render(r.Context(), w)
		return
	}
	createCtx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	payment, err := h.Services.Payments.CreateInvoice(createCtx, orderID)
	cancel()
	if err != nil {
		log.Printf("partials: creating invoice for order %s: %v", orderID, err)
		if current, getErr := h.Services.Orders.Get(r.Context(), orderID); getErr == nil && current.PaidAt != nil {
			pages.PaymentPaid(current.ID.String(), current.PaidSat).Render(r.Context(), w)
			return
		}
		if errors.Is(err, services.ErrPreviousInvoiceUnchecked) {
			statusURL := ""
			if payments, listErr := h.Services.Payments.PaymentsForOrder(r.Context(), orderID); listErr == nil && len(payments) > 0 {
				last := payments[len(payments)-1]
				for _, p := range payments {
					if p.CreatedAt.After(last.CreatedAt) {
						last = p
					}
				}
				if time.Now().Sub(last.CreatedAt) < services.PollFastAge {
					statusURL = "/partials/orders/" + orderID.String() + "/payment?payment_id=" + last.ID.String() + "&late=1"
				}
			}
			pages.PaymentUnchecked(statusURL).Render(r.Context(), w)
			return
		}
		pages.PaymentFallback().Render(r.Context(), w)
		return
	}
	pages.PaymentPending(paymentView(order, payment)).Render(r.Context(), w)
}

func paymentView(order *services.Order, payment *services.Payment) pages.PaymentView {
	view := pages.PaymentView{
		OrderID:      order.ID.String(),
		PaymentID:    payment.ID.String(),
		Invoice:      payment.Invoice,
		LightningURI: "lightning:" + payment.Invoice,
		QRDataURL:    invoiceQRDataURL(payment.Invoice),
		AmountUSD:    order.Amount,
		AmountSat:    payment.AmountSat,
	}
	hideAt := payment.CreatedAt.Add(paymentVisibleFor)
	if payment.ExpiresAt.Before(hideAt) {
		hideAt = payment.ExpiresAt
	}
	left := int(time.Until(hideAt).Seconds())
	if left < 0 {
		left = 0
	}
	view.SecondsLeft = left
	return view
}

// endPaymentWait replaces the whole payment box, not just the poller, when an
// answer ends the wait.
func endPaymentWait(w http.ResponseWriter) {
	w.Header().Set("HX-Retarget", "#bitcoin-pay")
	w.Header().Set("HX-Reswap", "innerHTML")
}

// OrderPayment reports one invoice's state for the shopper's page, which
// polls it every 3 seconds. It only reads the database: the background poller
// is the one that asks the wallet, so a stream of status requests cannot
// flood it.
func (h *Handler) OrderPayment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		endPaymentWait(w)
		pages.PaymentFallback().Render(ctx, w)
		return
	}
	paymentID, err := uuid.Parse(r.URL.Query().Get("payment_id"))
	if err != nil {
		endPaymentWait(w)
		pages.PaymentFallback().Render(ctx, w)
		return
	}
	statusURL := "/partials/orders/" + orderID.String() + "/payment?payment_id=" + paymentID.String()
	lateURL := statusURL + "&late=1"
	late := r.URL.Query().Get("late") == "1"

	payment, err := h.Services.Payments.GetPayment(ctx, paymentID)
	if err != nil {
		if errors.Is(err, services.ErrPaymentNotFound) {
			endPaymentWait(w)
			pages.PaymentFallback().Render(ctx, w)
			return
		}
		// One failed read does not end the wait: keep polling.
		if late {
			pages.PaymentLateCheck(lateURL).Render(ctx, w)
		} else {
			pages.PaymentWaiting(statusURL).Render(ctx, w)
		}
		return
	}
	// One shopper cannot look at or pay another order's invoice: the payment
	// must belong to the order named in the URL.
	if payment.OrderID == nil || *payment.OrderID != orderID {
		endPaymentWait(w)
		pages.PaymentFallback().Render(ctx, w)
		return
	}
	if payment.Status == services.PaymentPaid {
		endPaymentWait(w)
		pages.PaymentPaid(orderID.String(), payment.AmountSat).Render(ctx, w)
		return
	}
	now := time.Now()
	hidden := payment.Status == services.PaymentExpired ||
		now.Sub(payment.CreatedAt) >= paymentVisibleFor ||
		!now.Before(payment.ExpiresAt)
	if !hidden {
		waitURL := statusURL
		if late {
			waitURL = lateURL
		}
		pages.PaymentWaiting(waitURL).Render(ctx, w)
		return
	}
	young := now.Sub(payment.CreatedAt) < services.PollFastAge
	if late {
		if young {
			pages.PaymentLateCheck(lateURL).Render(ctx, w)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		return
	}
	endPaymentWait(w)
	paymentStatusURL := ""
	if young {
		paymentStatusURL = lateURL
	}
	pages.PaymentExpired(orderID.String(), paymentStatusURL).Render(ctx, w)
}
