# 04 — Reviews and price history

## Goal

On the item page, show a price-history chart and customer reviews, and let
signed-in users write a review. Record a price every time an item is created
or its price changes.

Both tables already exist after plan 00: `price_history` and `reviews`, with
a unique index on `reviews(item_id, reviewer_id)`.

## Part A: price history

### A1. Record prices

In `internal/services/items.go`, add:

```go
// recordPrice stores price for itemID unless it equals the latest recorded price.
func (s *ItemsService) recordPrice(ctx context.Context, itemID uuid.UUID, price float64) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO price_history (item_id, price)
		SELECT $1, $2
		WHERE NOT EXISTS (
			SELECT 1 FROM (
				SELECT price FROM price_history
				WHERE item_id = $1
				ORDER BY recorded_at DESC
				LIMIT 1
			) latest
			WHERE latest.price = $2
		)
	`, itemID, price)
	return err
}
```

Call it at the end of `Create` (with the new item's ID and price) and at
the end of `Update` (with the returned item's ID and price). Do it only if
the main query succeeded, and return any error from `recordPrice`.

### A2. Read prices

Add:

```go
type PricePoint struct {
	Price      float64
	RecordedAt time.Time
}

// PriceHistory returns up to the last 40 prices for itemID, oldest first.
func (s *ItemsService) PriceHistory(ctx context.Context, itemID uuid.UUID) ([]PricePoint, error)
```

Select the 40 newest rows (`ORDER BY recorded_at DESC LIMIT 40`), then
reverse the slice in Go so it's oldest first.

### A3. Chart as inline SVG

No chart library. Create `templates/pages/pricechart.templ` with
`templ PriceChart(points []services.PricePoint)` (or define an equivalent
type in the templates package and convert in the handler, if the templates
package shouldn't import `services`: check what existing templates import
and follow that).

- Fewer than 2 points: render
  `<p class="muted">Not enough price history yet.</p>`.
- Otherwise render a heading "Price history", then an `<svg>` with
  `viewBox="0 0 300 100"`, `preserveAspectRatio="none"`, `width="100%"`,
  `class="price-chart"` and `role="img"`, plus an `aria-label` such as
  "Price from $X to $Y". Inside it, a single `<polyline>` with
  `fill="none"`, `stroke="currentColor"` and `vector-effect="non-scaling-stroke"`.
- Below the chart, show the lowest, highest and current price.

Compute the polyline `points` string in a Go helper in the same file:

```go
func chartPoints(points []services.PricePoint) string {
	// x: spread evenly from 0 to 300.
	// y: 0 is the top. Map the highest price to y=5 and the lowest to y=95.
	//    If all prices are equal, use y=50 for every point.
	// Return "x1,y1 x2,y2 ..." with one decimal place.
}
```

### A4. Load it on the item page

Add a partial handler `ItemPriceHistory` in
`internal/handlers/partials/partials.go` for
`GET /partials/item/{id}/price-history`. It parses the ID, loads
`PriceHistory`, and renders `PriceChart`.

In `templates/pages/item.templ`, give the placeholder from plan 03 a lazy
load:

```templ
<section id="item-price-history" class="item-section"
	hx-get={ "/partials/item/" + data.Item.ID.String() + "/price-history" }
	hx-trigger="load" hx-swap="innerHTML"></section>
```

Skip this section for recipes (`data.Feeds > 0`).

## Part B: reviews

### B1. Service

Create `internal/services/reviews.go` with `ReviewsService`, and register
it as `Reviews` in `services.go`:

```go
type Review struct {
	ID           uuid.UUID
	ItemID       uuid.UUID
	ReviewerID   uuid.UUID
	ReviewerName string
	ReviewText   string
	Rating       int
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type ReviewSummary struct {
	Reviews []Review
	Average float64 // 0 when there are no reviews
	Count   int
	Mine    *Review // the signed-in user's review, if any
}

// ForItem returns all reviews for itemID, newest first. If userID is not
// uuid.Nil, Mine is set to that user's review.
func (s *ReviewsService) ForItem(ctx context.Context, itemID, userID uuid.UUID) (*ReviewSummary, error)

// Upsert creates or replaces the user's review for itemID.
func (s *ReviewsService) Upsert(ctx context.Context, itemID, userID uuid.UUID, reviewerName string, rating int, text string) error
```

`Upsert` uses
`INSERT ... ON CONFLICT (item_id, reviewer_id) DO UPDATE SET rating = EXCLUDED.rating, review_text = EXCLUDED.review_text, reviewer_name = EXCLUDED.reviewer_name, updated_at = NOW()`.

`reviewer_name`, `review_text` and `rating` can be NULL in the table. Scan
them into `sql.NullString` / `sql.NullInt32`, or use `COALESCE` in the
`SELECT`.

### B2. Validation

In the handler, before calling `Upsert`:

- `rating` must be an integer from 1 to 5. Otherwise, re-render the form
  with the error "Choose a rating from 1 to 5".
- Trim the text with `strings.TrimSpace`. Limit it to 2000 characters;
  if it's longer, show the error "Reviews can be up to 2000 characters".
- For the reviewer name, use `session.Name`, or `session.Username` if the
  name is empty.

### B3. Partials and routes

In `partials.go`:

- `ItemReviews`, for `GET /partials/item/{id}/reviews`: loads
  `ForItem`, passing the session's user ID or `uuid.Nil` for guests, and
  renders `ReviewsSection`.
- `ItemReviewSubmit`, for `POST /partials/item/{id}/reviews`:
  `auth.RequireUser`, validate, `Upsert`, then render `ReviewsSection`
  again with a toast saying "Review saved".

Add both routes inside the `/partials` group in `router.go`.

### B4. Template

Create `templates/pages/reviews.templ`:

- `ReviewsSection(itemID string, summary *services.ReviewSummary, signedIn bool, formError string)`:
  - Heading "Reviews", with the average (one decimal place) and count, for
    example "4.2 / 5 (12)", or "No reviews yet".
  - A list of reviews: name, rating as `★` characters, date (`Jan 2, 2006`
    format), and text.
  - If signed in: a form with `hx-post` to
    `/partials/item/{id}/reviews`, `hx-target="#item-reviews"` and
    `hx-swap="innerHTML"`. It has five radio buttons named `rating`
    (values 1–5), a `textarea` named `text`, and a Save button. If
    `Mine` is set, pre-fill both and label the button "Update review".
    Show `formError` above the button if it's not empty.
  - If not signed in: a link to `/login` with the text "Sign in to write a
    review".

In `item.templ`, lazy-load it the same way as the price history
(`hx-trigger="load"` on `#item-reviews`).

### B5. Styles

Add a `/* Reviews and price history */` section to `app.css`:

- `.price-chart`: `height: clamp(6rem, 20vw, 10rem)`, `color: var(--primary)`.
- Review list items separated by a border, and the rating radios laid out
  in a row with gaps, each at least `--touch-target` in size.

## Verify

1. Run the commands in the README's Verify section.
2. In `/admin/inventory`, change an item's price three times (saving each
   time). Its item page shows a line with the changes. Saving without
   changing the price doesn't add a point; check with
   `docker compose exec db psql -U goshop -d goshop -c "SELECT * FROM price_history"`.
3. A new item with one price shows "Not enough price history yet."
4. Signed in: write a review with 4 stars. It appears, and the average
   shows "4.0 / 5 (1)". Edit it to 2 stars; there's still only one review,
   now at 2.0.
5. Submitting with no rating shows the error and saves nothing.
6. Signed out: the item page shows reviews and the "Sign in to write a
   review" link, with no form.
7. Write a review containing `<script>alert(1)</script>`. It shows as
   literal text.
