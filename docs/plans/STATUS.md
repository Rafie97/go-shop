# Plan status

- 00 — done
- 01 — done
- 02 — done
- 03 — done
- 04 — done
- 05 — done
- 06 — done
- 07 — done
- 08 — done

## Plan 00 — Setup and migrations (done)

Files changed:
- internal/db/conn.go — appended the 9 missing CREATE TABLE statements and all CREATE INDEX statements (8 existing + 4 new).
- db/schema.sql — appended the 4 new CREATE INDEX statements.
- cmd/server/main.go — fixed a pre-existing build break: it called `router.New(h, pool)` but `router.New` takes one argument.
- docs/plans/STATUS.md — this file.

Deviations:
- `winget install GoLang.Go` stalled (likely on elevation), so Go 1.27.4 was installed as a portable zip under `%LOCALAPPDATA%\go-toolchain`; templ v0.3.977 (the version in go.mod) was installed with `go install`.
- No column differences were found between the existing conn.go table definitions and db/schema.sql; nothing had to be changed for step 4.
- The pre-existing `setupCheckMiddleware` in router.go is still unused (it does not compile against *pgxpool.Pool); it was left untouched and out of scope for this plan.

Verified in the terminal:
- templ generate, go vet ./..., go build all exit 0.
- `docker compose exec db psql -U goshop -d goshop -c "\dt"` lists all 17 tables.
- Started the app twice; second start was clean and `/api/health` returned 200.
- Created a dev admin via `/setup/admin`, logged in, and `/admin/recipes` returned 200 with no load error.

Manual checks outstanding: none.

## Plan 01 — Scan result escaping (done)

Files changed:
- templates/pages/scanresult.templ — new `ScanResultItem` and `ScanNotFound` templ components (auto-escaping).
- internal/handlers/partials/partials.go — `ScanResult` now renders the components; removed the `fmt` import.
- docs/plans/STATUS.md — this file.

Deviations:
- `components.Badge` already exists in `templates/components/cards.templ` and renders exactly `<span class="badge badge-promo">ON SALE</span>`, so it was used as the plan's first choice.
- The hand-built HTML search found only `admin.go` writing the plain-text string "Map saved successfully"; it is not HTML with variables, so it was left unchanged.

Verified in the terminal:
- `GET /partials/scan-result?barcode=%3Cb%3Ex%3C%2Fb%3E` returns `&lt;b&gt;x&lt;/b&gt;` literally, not `<b>x</b>`.
- Created item `<i>Test</i>` with barcode `12345`; the scan-result partial shows `&lt;i&gt;Test&lt;/i&gt;` literally and includes the Add to Cart button.
- `/scan` returns 200.

Manual checks outstanding:
- Scanning a real barcode on `/scan` (camera flow in a browser) still shows the item and the Add to Cart button.

## Plan 02 — Responsive CSS foundation (done)

Files changed:
- static/css/app.css — added spacing/type/layout variables; widened `.page` to `--content-max`; centred/capped the tab bar; converted layout sizes to the new variables; made card grids adaptive; fixed and capped `.map-grid`; added the 64rem cart/scan layouts and the moved Connect page styles.
- static/css/admin.css — fluid sidebar width; under 1024px the edit/recipe panels now stack instead of disappearing; under 768px the sidebar becomes a horizontal scrollable top bar.
- static/js/app.js — added `applyGridVars` on DOMContentLoaded and from the existing `htmx:afterSwap` listener.
- templates/pages/connect.templ — removed the `<style>` block.
- templates/layouts/base.templ — loads `/static/js/app.js` (deferred) in both customer and admin layouts.
- docs/plans/STATUS.md — this file.

Deviations:
- `app.js` was not referenced by any layout before this plan; it is now loaded (with `defer`, because it attaches listeners to `document.body`) in both `Base` and `BaseAdmin`. Without this, the grid variables and toast trigger would never run.
- Under 768px the admin sidebar keeps every link visible (logo, nav and QR footer); the footer loses its padding/border and everything scrolls sideways.
- `.map-cell` font size now uses `var(--text-xs)`; the existing `--tab-height`/`--header-height` pixel variables were left as-is (the plan keeps the existing tab-bar properties).

Verified in the terminal:
- All pages (`/scan`, `/promo`, `/map`, `/cart`, `/account`, `/connect`, `/admin`, `/admin/inventory`, `/admin/recipes`, `/admin/map`) return 200.
- `/map` renders `data-cols`/`data-rows` and loads the deferred `app.js`.
- Cart markup keeps `.cart-items` and `.cart-summary` as direct children of `#cart-content`.
- `/connect` no longer contains a `<style>` block.
- app.css contains the variables, adaptive promo grid, 64rem media query, Connect section and touch-target rule.
- admin.css no longer hides the sidebar or edit/recipe panels and uses the clamped sidebar width.

Manual checks outstanding (browser):
- Check `/scan`, `/promo`, `/map`, `/cart`, `/account`, `/connect`, `/admin`, `/admin/inventory`, `/admin/recipes`, `/admin/map` at 320px, 768px and 1280px wide: no whole-page sideways scrolling, no text overflow, buttons at least 44px tall.
- `/map` shows the correct number of columns with square cells.
- `/promo` at 1280px shows more than two columns.
- `/cart` at 1280px with items shows the summary to the right of the list.
- At 375px the admin portal shows navigation links and clicking an item in `/admin/inventory` shows its edit form.

## Plan 03 — Item detail page (done)

Files changed:
- internal/auth/middleware.go — added `RequireUser` (HX-Redirect for HTMX, 303 to `/login` otherwise).
- internal/handlers/partials/partials.go — `CartAdd`, `CartUpdate`, `CartRemove`, `CartClear` now use `auth.RequireUser`.
- internal/services/recipes.go — added `GetByItemID`.
- internal/handlers/pages/pages.go — added the `Item` handler (404 for bad/missing IDs, recipe details when applicable, HTMX/full rendering).
- internal/router/router.go — added `GET /item/{id}`.
- templates/pages/item.templ — new `ItemPageData`, `ItemPage`, `ItemContent` with back link, detail, ingredients and the three placeholders.
- templates/pages/scanresult.templ, promo.templ, storemap.templ, cart.templ — image/name links with `?from=<tab>`.
- static/css/app.css — `/* Item page */` styles (two-column at 40rem, media, sections, back link, ingredients).
- docs/plans/STATUS.md — this file.

Deviations:
- `/admin/recipes` has no create/edit/search routes in this repo (only the GET page; its template posts to `/admin/recipes`, `/admin/recipes/{id}` and requests `/admin/recipes/new` and `/admin/recipes/search-items`, all of which 404). To verify the item page's recipe rendering I seeded an item + recipe + ingredient directly with SQL. The plan's "create a recipe in /admin/recipes" browser step cannot be done until those admin routes exist.
- Added minimal styles for the ingredient list/total and the image placeholder (the plan only listed four rules, but the new markup needs them).
- If `GetByItemID` fails with anything other than `pgx.ErrNoRows`, the handler returns 500 (the plan only specified the ErrNoRows behaviour).

Verified in the terminal:
- Scan, promo, map-legend and cart markup all link to `/item/{id}?from=<tab>`.
- `/item/{id}?from=cart` returns the full page, highlights the Cart tab, has Add to Cart and the three placeholders; the same URL with `HX-Request: true` returns only `ItemContent`.
- Seeded recipe item page shows "Feeds 2", the ingredients heading, a link to the ingredient item and the total ingredient cost.
- `/item/not-a-uuid` and `/item/00000000-0000-0000-0000-000000000000` return 404.
- Guest non-HTMX Add to Cart returns 303 to `/login`; HTMX requests get 200 with `HX-Redirect: /login`.

Manual checks outstanding (browser):
- Click each item link (scan result, promo card, map aisle product, cart line): the item page opens without a full reload, the right tab stays highlighted, and Back returns to the previous page.
- Reloading `/item/{id}` directly shows the full page with the tab bar.
- Create a recipe in `/admin/recipes` and check its item page shows ingredients and "Feeds N" — currently blocked because the admin recipe create/edit routes do not exist in this repo (seeded data was used for the terminal checks).

## Plan 04 — Reviews and price history (done)

Files changed:
- internal/services/items.go — `recordPrice` called from `Create` and `Update`; added `PricePoint` and `PriceHistory` (40 newest, reversed).
- internal/services/reviews.go — new `ReviewsService` with `ForItem` (summary, average, mine) and `Upsert`.
- internal/services/services.go — registered `Reviews`.
- internal/handlers/partials/partials.go — `ItemPriceHistory`, `ItemReviews`, `ItemReviewSubmit` and shared `renderReviews` (rating/text validation, name fallback, toast trigger).
- internal/router/router.go — the three `/partials/item/{id}/...` routes.
- templates/pages/pricechart.templ — new `PricePoint`, `PriceChart` and chart helpers (polyline, low/high/current, aria label).
- templates/pages/reviews.templ — new `ReviewsSection` (summary, list, form/pre-fill/errors, guest sign-in link).
- templates/pages/item.templ — lazy loading for price history (skipped for recipes) and reviews.
- static/css/app.css — `/* Reviews and price history */` styles.
- docs/plans/STATUS.md — this file.

Deviations:
- `PricePoint` is defined in `templates/pages` and converted in the partial handler (the plan allowed an equivalent template type); no template imported `services` before. `ReviewsSection` does use `services.ReviewSummary` as the plan's signature specifies.
- Review length validation counts Unicode characters (`utf8.RuneCountInString`), not bytes.
- The reviews section still loads for recipe items; only price history is skipped, as the plan says.
- Fixed a test-data accident during verification: an early PUT request sent an empty body and blanked the shared test item; it was restored with SQL and the accidental 0.00 price point was removed.

Verified in the terminal:
- Price Test item (created at 10.00, changed to 11, 12, 13, then saved again at 13): exactly 4 price-history rows; the price-history partial contains a polyline and Low/High/Current.
- A newly created item with one price shows "Not enough price history yet."
- Review POST as admin: 4 stars gives "4.0 / 5 (1)"; editing to 2 gives "2.0 / 5 (1)" with still one review row.
- Posting without a rating shows "Choose a rating from 1 to 5" and does not add/change a row.
- Guest review partial shows existing reviews and "Sign in to write a review", with no form.
- A review containing `<script>alert(1)</script>` renders escaped (`&lt;script&gt;...`).
- The item page contains both lazy-load sections; the recipe item page has reviews but no price-history section.

Manual checks outstanding (browser):
- Change an item's price three times in `/admin/inventory` and see the chart line on its item page; saving the same price adds no new point (verified via the endpoint and psql).
- Use the review form: save with 4 stars, see the toast and average; edit to 2 stars; submit with no rating and see the inline error.
- Signed out, the item page shows reviews and the sign-in link with no form.
- A review containing `<script>alert(1)</script>` shows as literal text.

## Plan 05 — Wishlists (done)

Files changed:
- internal/services/wishlists.go — new `WishlistsService` (`ListForUser`, `Get`, `Create`, `Rename`, `Delete`, `AddItem`, `RemoveItem`) with name validation and user-scoped statements.
- internal/services/services.go — registered `Wishlists`.
- internal/handlers/pages/pages.go — `Wishlists` and `Wishlist` page handlers (RequireUser, 404s, HTMX/full rendering).
- internal/handlers/partials/partials.go — `WishlistCreate`, `WishlistRename`, `WishlistDelete`, `WishlistAddItem`, `WishlistRemoveItem`, `WishlistPicker`, plus a JSON `toast` helper.
- internal/router/router.go — `/account/wishlists`, `/account/wishlists/{id}` and the six wishlist partial routes.
- templates/pages/wishlists.templ — new pages, header, button and picker components.
- templates/pages/account.templ — Wishlists nav link now uses the HTMX link pattern (new `accountNavLinkHtmx` helper; Receipts/Settings untouched).
- templates/pages/item.templ — `#item-wishlist` now renders `WishlistButton`.
- static/css/app.css — `/* Wishlists */` styles.
- docs/plans/STATUS.md — this file.

Deviations:
- The Cancel button reuses `GET /partials/item/{id}/wishlist-picker?cancel=1` to render `WishlistButton`; the plan did not define a separate route for restoring the button.
- Invalid names return 204 with an error toast (via `HX-Trigger`) so HTMX leaves the form/header in place; success actions use `HX-Redirect`/toasts as specified. Toasts are JSON-encoded with `encoding/json`.
- `AddItem`/`RemoveItem` use a CTE that keeps the ownership check and the insert/delete in one statement, as the plan asks; zero rows from the modification combined with an ownership flag distinguishes "already on list" from "not your list".
- Name length is measured in Unicode characters.
- A second dev user (`user2` / `pass12345`) was created for the ownership checks and left in the database.

Verified in the terminal:
- Item page has the Add to wishlist button and the picker shows the empty state.
- Creating "Groceries" from the picker with the item: toast "Added to Groceries", picker returned, one item; `/account/wishlists` shows "Groceries" and "1 items".
- Adding the same item again keeps the count at 1.
- Detail page shows the item, Remove and Delete list; removing makes the count 0; rename returns the new header and a toast.
- Ownership: user2 gets 404 on user1's list page and 404 on `DELETE /partials/wishlists/{id}`; the list still exists.
- Signed out: `/account/wishlists` returns 303 to `/login`; the picker with `HX-Request` returns 200 with `HX-Redirect: /login`.
- Blank and 101-character names return 204 with the error toast and add no lists.
- Delete returns `HX-Redirect: /account/wishlists` and the list is gone.

Manual checks outstanding (browser):
- Run the picker flow (create "Groceries" from an item page), see the toast, and confirm `/account/wishlists` shows 1 item.
- Remove the item, rename the list, delete it — each without a full page reload.
- As a second browser/private window, open user1's wishlist URL (404) and try deleting it from devtools; user1's list must remain.
- Signed out, Add to wishlist and `/account/wishlists` both send you to `/login`.
- Blank/too-long names show an error and are not saved (error is shown as a toast).

## Plan 06 — Checkout and receipts (done)

Files changed:
- internal/services/cart.go — moved the rate to package constant `TaxRate = 0.0825`.
- internal/services/receipts.go — new `ReceiptsService` (`Checkout` in a transaction, `ListForUser`, `Get`, `BuyAgain`, `HasPurchased`) and `ErrEmptyCart`.
- internal/services/services.go — registered `Receipts`.
- internal/services/reviews.go — `Review.VerifiedPurchase` computed in `ForItem` with the `EXISTS` receipt query.
- internal/handlers/pages/pages.go — `Receipts` and `Receipt` page handlers (RequireUser, 404s, HTMX/full rendering).
- internal/handlers/partials/partials.go — `CartCheckout` and `ReceiptBuyAgain` (HX-Redirect; empty cart shows an error toast).
- internal/router/router.go — `/account/receipts`, `/account/receipts/{id}`, `POST /partials/cart/checkout`, `POST /partials/receipts/{id}/buy-again`.
- templates/pages/cart.templ — "Place order" button plus "No payment is taken." note.
- templates/pages/receipts.templ — new receipts list and detail pages.
- templates/pages/account.templ — Receipts link now HTMX; Settings link removed.
- templates/pages/reviews.templ — "✓ Verified purchase" marker.
- static/css/app.css — `/* Receipts */` styles (detail reuses `.cart-summary`).
- docs/plans/STATUS.md — this file.

Deviations:
- `TaxRate` is the shared package constant the plan suggested; both cart and receipts use it.
- Empty-cart checkout returns 204 with an error toast so HTMX does not swap/clear the summary; the plan only said to show the toast.
- `ItemCount` counts units (sum of quantities), so a cart with 2 + 1 shows "3 items".
- `HasPurchased` is implemented as specified but the verified marker is computed inside `ForItem` with the plan's single `EXISTS` query.
- The unused `iconSettings` templ helper was left in place; only the Settings nav link was removed.

Verified in the terminal:
- Cart with 2 × $1.50 + 1 × $9.99 shows Place order, the no-payment note, and subtotal $12.99 / tax $1.07 / total $14.06.
- Placing the order creates exactly one receipt, redirects to its page, and empties the cart.
- Receipt shows both lines (prices 1.50/9.99, quantities 2 and 1) and the same totals; `/account/receipts` lists "3 items" and $14.06.
- Changing the item price to $5.00 afterwards leaves the receipt at the old price/total.
- Buy again redirects to `/cart` and restores quantities 2 and 1.
- Empty-cart checkout returns 204 with the "Your cart is empty" toast and creates no receipt.
- User2 gets 404 on user1's receipt and on buy-again; user2's cart stays empty.
- A purchased item's review shows "✓ Verified purchase"; an unbought item's review does not.
- The Account page has no Settings link and the Receipts link uses `hx-get`.

Manual checks outstanding (browser):
- Add 2 of one item and 1 of another, place the order, and confirm the receipt lines/subtotal/8.25% tax/total match the cart and the cart is empty.
- `/account/receipts` lists the receipt; change an item price in admin and reopen the receipt to confirm the old price.
- Buy again puts the same items/quantities back in the cart.
- With an empty cart, the button is not shown; calling checkout directly shows the "Your cart is empty" toast and creates nothing.
- As a second user, opening the receipt URL returns 404 and buy-again adds nothing.
- Reviews for bought items show "✓ Verified purchase"; unbought reviews do not.
- The Account page has no Settings link.

## Plan 07 — Recipes on the Promo page (done)

Files changed:
- internal/handlers/pages/pages.go — `Promo` also loads recipes (logs and continues on error) and passes both lists; added `promoRecipes` conversion helper and the `AllItems` handler.
- internal/router/router.go — `/promo/all` registered before `/promo`.
- templates/pages/promo.templ — heading "Today's best deals"; recipe section with horizontally scrolling `.recipe-row`; "On sale" section with a "See all" HTMX link; conditional ON SALE badge in `PromoCard`; new `RecipeCard` and `AllItemsPage`/`AllItemsContent`.
- static/css/app.css — `.recipe-row`, `.section-header`, recipe card accent styles (scoped under `.recipe-row` so admin recipe cards are unaffected).
- docs/plans/STATUS.md — this file.

Deviations:
- `RecipeWithIngredients` is defined in `templates/pages` and converted in the handler, mirroring the admin recipes approach the plan pointed to.
- The whole recipe card is an anchor to `/item/{id}?from=promo` (image, name, Feeds and price all clickable); there is no cart button on the card, as requested.
- Recipe card CSS is prefixed with `.recipe-row` to avoid changing the admin portal's `.recipe-card` styles.

Verified in the terminal:
- `/promo` shows "Today's best deals", the recipe row before "On sale", the seeded recipe name, "Feeds 2" and a `/item/{id}?from=promo` link; exactly one ON SALE badge (the one promo item).
- `/promo` HTMX requests return content only.
- `/promo/all` shows "All items", lists non-recipe items, excludes the recipe item, has exactly one ON SALE badge, highlights the Promos tab, and returns only content for HTMX requests.

Manual checks outstanding (browser):
- With at least one recipe and one promo item, `/promo` shows the recipe row first; clicking a recipe card opens its item page.
- With no recipes, the recipe section is hidden completely (not tested destructively here because the dev database has seeded recipes; the template guards on `len(recipes) > 0`).
- At 375px wide the recipe row scrolls sideways and the page itself does not.
- "See all" opens `/promo/all`; only sale items show ON SALE on both pages.
- Reloading `/promo/all` shows the full page with the Promos tab highlighted.

## Plan 08 — Map search (done)

Files changed:
- internal/services/storemap.go — added `ProductLocation` and `SearchProducts` (case-insensitive name match, max 20, ordered by name).
- internal/handlers/partials/partials.go — added `MapSearch` (trimmed query, 400 for bad map ID, empty query clears results).
- internal/router/router.go — `GET /partials/map-search`.
- templates/pages/storemap.templ — search input + live results container above the map; new `MapSearchResults` and `highlightData` helper.
- static/js/app.js — after an HTMX swap into `#map-search-results`, clears old highlights and applies `data-highlight` coordinates.
- static/css/app.css — map search input/results styles, `.map-cell.highlight` outline and `.visually-hidden`.
- docs/plans/STATUS.md — this file.

Deviations:
- The admin map editor only saves aisles and walls; it has no product-to-aisle assignment UI. To verify search, two products were placed in aisles (1,1) and (2,2) with SQL. The plan's "use /admin/map to put products in aisles" cannot be done through the current admin UI.
- An empty `q` renders nothing (per the plan); the JS clears all highlights on every swap into the results container, so clearing the box removes them even with an empty response.
- The highlight logic is added to the existing `htmx:afterSwap` listener, as the plan suggested.

Verified in the terminal:
- `/map` renders the visually-hidden label, the search input (targeting the map-search partial) and the `aria-live` results div.
- Searching "i" returns both seeded aisle products, with `data-highlight="1,1;2,2"`, `?from=map` item links and "Aisle (1, 1)"/"Aisle (2, 2)".
- Searching "Single" returns one item and `data-highlight="2,2"`.
- An empty query returns an empty body; "zzz" shows "No products match" with `data-highlight=""`.
- Searching `<b>x</b>` renders the tags escaped, not as HTML.
- An invalid `map_id` returns 400.
- Opening an item with `?from=map` marks the Map tab active.
- app.js contains the map-search highlight handler and app.css contains the highlight outline rule.

Manual checks outstanding (browser):
- In `/admin/map`, place at least two products in two different aisles (not possible through the current admin UI; SQL seeding was used).
- On `/map`, typing part of a product name shows matching rows and outlines their aisles within about half a second.
- Changing the search clears old highlights and shows the new ones; clearing the box removes results and highlights.
- A search with no matches shows "No products match" without highlights.
- Tapping a result opens the item page with the Map tab highlighted.
- Searching `<b>x</b>` shows the text literally in the no-match message.

