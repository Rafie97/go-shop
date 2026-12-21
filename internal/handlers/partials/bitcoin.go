package partials

import (
	"context"
	"encoding/base64"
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
	ctx := r.Context()
	if !h.Services.Bitcoin.Ready(ctx) {
		pages.PaymentFallback().Render(ctx, w)
		return
	}
	order, err := h.Services.Orders.Get(ctx, orderID)
	if err != nil {
		pages.PaymentFallback().Render(ctx, w)
		return
	}
	settings, err := h.Services.Bitcoin.Get(ctx)
	if err != nil {
		pages.PaymentFallback().Render(ctx, w)
		return
	}
	payment, err := h.Services.Payments.CreateInvoice(ctx, orderID, settings.Address)
	if err != nil {
		log.Printf("partials: creating invoice for order %s: %v", orderID, err)
		pages.PaymentFallback().Render(ctx, w)
		return
	}
	pages.PaymentPending(paymentView(order, payment)).Render(ctx, w)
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

// OrderPayment reports one invoice's state for the shopper's page, which
// polls it every 3 seconds. It checks the payment before answering so "Paid"
// appears promptly; a wallet error leaves the pending view up.
func (h *Handler) OrderPayment(w http.ResponseWriter, r *http.Request) {
	orderID, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		pages.PaymentFallback().Render(r.Context(), w)
		return
	}
	paymentID, err := uuid.Parse(r.URL.Query().Get("payment_id"))
	if err != nil {
		pages.PaymentFallback().Render(r.Context(), w)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	payment, err := h.Services.Payments.GetPayment(ctx, paymentID)
	// One shopper cannot look at or pay another order's invoice: the payment
	// must belong to the order named in the URL.
	if err != nil || payment.OrderID == nil || *payment.OrderID != orderID {
		pages.PaymentFallback().Render(r.Context(), w)
		return
	}
	if payment.Status == services.PaymentPending {
		if checked, err := h.Services.Payments.CheckPayment(ctx, paymentID); err == nil {
			payment = checked
		}
	}
	switch payment.Status {
	case services.PaymentPaid:
		pages.PaymentPaid(orderID.String(), payment.AmountSat).Render(r.Context(), w)
	case services.PaymentExpired:
		pages.PaymentExpired(orderID.String()).Render(r.Context(), w)
	default:
		if time.Since(payment.CreatedAt) >= paymentVisibleFor || !time.Now().Before(payment.ExpiresAt) {
			pages.PaymentExpired(orderID.String()).Render(r.Context(), w)
			return
		}
		pages.PaymentWaiting("/partials/orders/" + orderID.String() + "/payment?payment_id=" + paymentID.String()).Render(r.Context(), w)
	}
}
