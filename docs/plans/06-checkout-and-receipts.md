# 06 — Checkout and receipts

## Goal

Checkout turns the cart into a receipt. Users can see past receipts from
Account and add a receipt's items back to their cart ("Buy again"). Reviews
show "Verified purchase" for buyers.

**There is no payment.** Checkout records the order and clears the cart,
like the original app's placeholder checkout. Label the button
"Place order" and show "No payment is taken" beneath it, so nobody thinks
they've been charged.

The tables `receipts` and `receipt_items` already exist after plan 00.

## Steps

### 1. Service

Create `internal/services/receipts.go` with `ReceiptsService`, and register
it as `Receipts` in `services.go`. It needs the tax rate, so give it the
same `taxRate` as `CartService` (0.0825). Better: move the rate into a
package-level constant `TaxRate = 0.0825` in `cart.go`, and use it in both
services.

```go
type ReceiptLine struct {
	ItemID          uuid.UUID
	Name            string
	ImageLink       string
	Quantity        int
	PriceAtPurchase float64
}

type Receipt struct {
	ID        uuid.UUID
	Amount    float64 // total paid, including tax
	Subtotal  float64 // sum of PriceAtPurchase * Quantity
	Tax       float64 // Amount - Subtotal
	ItemCount int
	CreatedAt time.Time
	Lines     []ReceiptLine // only filled by Get
}

// Checkout turns the user's cart into a receipt and empties the cart.
// Returns ErrEmptyCart if the cart has no items.
func (s *ReceiptsService) Checkout(ctx context.Context, userID uuid.UUID) (*Receipt, error)
func (s *ReceiptsService) ListForUser(ctx context.Context, userID uuid.UUID) ([]Receipt, error)
func (s *ReceiptsService) Get(ctx context.Context, userID, receiptID uuid.UUID) (*Receipt, error)
// BuyAgain adds every line of the receipt to the user's cart.
func (s *ReceiptsService) BuyAgain(ctx context.Context, userID, receiptID uuid.UUID) error
// HasPurchased reports whether the user has a receipt containing itemID.
func (s *ReceiptsService) HasPurchased(ctx context.Context, userID, itemID uuid.UUID) (bool, error)
```

Declare `var ErrEmptyCart = errors.New("cart is empty")`.

**`Checkout` must run in one transaction** (`s.pool.Begin(ctx)`, with
`defer tx.Rollback(ctx)` and `tx.Commit(ctx)` at the end). Inside it:

1. Read the cart lines, joined with current item prices:
   `SELECT ci.item_id, ci.quantity, i.price FROM cart_items ci JOIN items i ON i.id = ci.item_id WHERE ci.user_id = $1`.
2. If there are none, return `ErrEmptyCart`.
3. Compute the subtotal. The amount is `subtotal * (1 + TaxRate)`, rounded
   to 2 decimal places (`math.Round(x*100)/100`).
4. `INSERT INTO receipts (user_id, amount) ... RETURNING id, created_at`.
5. Insert one `receipt_items` row per line, with `price_at_purchase` set to
   the item's current price.
6. `DELETE FROM cart_items WHERE user_id = $1`.

`Get` and `BuyAgain` must filter by `user_id` (README rule 8). `Get`
returns `pgx.ErrNoRows` for someone else's receipt. `BuyAgain` should use
the same `INSERT ... ON CONFLICT ... DO UPDATE` as `CartService.AddToCart`,
adding each line's quantity. Skip items that have since been deleted (the
join to `items` simply won't return them).

### 2. Checkout button

In `templates/pages/cart.templ`, `CartSummary`: change the Checkout button
to:

```templ
<button class="btn btn-primary btn-lg btn-block"
	hx-post="/partials/cart/checkout"
	hx-confirm="Place this order?">
	Place order
</button>
<p class="muted summary-note">No payment is taken.</p>
```

Add `CartCheckout` in `partials.go` for `POST /partials/cart/checkout`:
`auth.RequireUser`, then `Receipts.Checkout`. On `ErrEmptyCart`, send a
toast saying "Your cart is empty". On success, respond with
`HX-Redirect: /account/receipts/{id}`.

### 3. Receipt pages

In `pages.go`. Both start with `auth.RequireUser` and use `ActiveTab`
`"account"`. Templates go in `templates/pages/receipts.templ`.

- `Receipts`, for `GET /account/receipts`: newest first. Each row shows
  the date (`Jan 2, 2006`), item count and amount, and links to the
  receipt. Show an empty state with a link to `/promo` if there are none.
- `Receipt`, for `GET /account/receipts/{id}`: date, each line (image,
  name linking to `/item/{id}?from=account`, quantity × price, line total),
  then subtotal, tax and total, laid out like the cart summary. Add a
  "Buy again" button posting to `/partials/receipts/{id}/buy-again`.
  Return 404 for an unknown receipt or someone else's.

Add `ReceiptBuyAgain` in `partials.go`: `auth.RequireUser`, `BuyAgain`,
then `HX-Redirect: /cart`.

Add the routes to `router.go`.

### 4. Account page

In `templates/pages/account.templ`:

- Make the Receipts link use the HTMX link pattern (README rule 4).
- **Remove the Settings link** (`/account/settings`). It points to a page
  that doesn't exist, and settings are out of scope for these plans.

### 5. Verified purchase on reviews

In plan 04's `ReviewsSection`, show "✓ Verified purchase" next to a
reviewer's name when they've bought the item. Do this in one query rather
than one per review: add a `VerifiedPurchase bool` field to `Review`, and
compute it in `ForItem` with:

```sql
EXISTS (
	SELECT 1 FROM receipt_items ri
	JOIN receipts rc ON rc.id = ri.receipt_id
	WHERE rc.user_id = r.reviewer_id AND ri.item_id = r.item_id
) AS verified_purchase
```

### 6. Styles

Add a `/* Receipts */` section to `app.css`. The receipt detail page should
reuse the cart's summary styles where possible, rather than duplicating
them.

## Verify

1. Run the commands in the README's Verify section.
2. Signed in, add 2 of one item and 1 of another to the cart. Place the
   order. You land on the receipt: the lines, subtotal, 8.25% tax and total
   match what the cart showed, and the cart is now empty.
3. `/account/receipts` lists it. Change one of the items' prices in admin,
   then reopen the receipt: it still shows the **old** price.
4. Buy again: the cart contains the same items and quantities.
5. With an empty cart, Place order isn't shown; if you call
   `POST /partials/cart/checkout` directly, you get the "Your cart is empty"
   toast and no receipt is created.
6. As a second user, opening the first user's receipt URL returns 404, and
   buy-again on it adds nothing.
7. Review an item you've bought: "✓ Verified purchase" shows. Review one
   you haven't: it doesn't.
8. The Account page has no Settings link.
