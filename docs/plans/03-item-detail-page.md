# 03 — Item detail page

## Goal

Add a page for a single item at `/item/{id}`, and link to it from every
place an item appears. Reviews, price history and wishlists (plans 04–05)
attach to this page.

Also make guest actions redirect to sign-in instead of failing silently.

## Steps

### 1. Customer sign-in helper

In `internal/auth/middleware.go`, add:

```go
// RequireUser returns the current session. For guests it redirects to
// /login (using HX-Redirect for HTMX requests) and returns nil; the caller
// must return immediately when it gets nil.
func RequireUser(w http.ResponseWriter, r *http.Request) *SessionData {
	if s := GetSession(r.Context()); s != nil {
		return s
	}
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", "/login")
		w.WriteHeader(http.StatusOK)
		return nil
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
	return nil
}
```

In `internal/handlers/partials/partials.go`, replace this block in
`CartAdd`, `CartUpdate`, `CartRemove` and `CartClear`:

```go
session := auth.GetSession(r.Context())
if session == nil {
	http.Error(w, "Not authenticated", http.StatusUnauthorized)
	return
}
```

with:

```go
session := auth.RequireUser(w, r)
if session == nil {
	return
}
```

Today a guest who taps Add to Cart gets a silent 401. After this change
they're sent to the sign-in page.

### 2. Look up a recipe by its item

In `internal/services/recipes.go`, add:

```go
// GetByItemID returns the recipe whose item is itemID, or pgx.ErrNoRows.
func (s *RecipesService) GetByItemID(ctx context.Context, itemID uuid.UUID) (*RecipeWithDetails, error) {
	var recipeID uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT id FROM recipes WHERE item_id = $1`, itemID).Scan(&recipeID); err != nil {
		return nil, err
	}
	return s.GetByID(ctx, recipeID)
}
```

### 3. Template

Create `templates/pages/item.templ`. Define the data type in the same file:

```go
type ItemPageData struct {
	Item        models.Item
	ActiveTab   string        // tab to highlight: "scan", "promo", "map", "cart", "account" or ""
	Ingredients []models.Item // recipes only
	Feeds       int           // recipes only; 0 means not a recipe
	RecipeTotal float64       // recipes only: total cost of the ingredients
}
```

Components:

- `ItemPage(data ItemPageData)`: wraps
  `@layouts.AppPage(data.Item.Name, data.ActiveTab)` around
  `@ItemContent(data)`.
- `ItemContent(data ItemPageData)` renders, in order:
  1. A back link: `<a href="javascript:history.back()" class="back-link">Back</a>`.
  2. `<div class="item-detail">` containing:
     - `<div class="item-media">` with the image (`alt` = item name), or a
       placeholder `div` if there's no image.
     - `<div class="item-info">` with: name as `<h1>`; category, if set;
       price formatted `$%.2f`; an "ON SALE" badge if `Promo`; for recipes,
       "Feeds N"; then an Add to Cart button using the same `hx-post` as
       the promo card (`/partials/cart/add?item_id=...`, `hx-swap="none"`).
  3. For recipes only: an "Ingredients" section listing each ingredient's
     name and price, with each name linking to its own `/item/{id}` page
     (see README rule 4), and the total cost.
  4. Three empty placeholders that later plans fill in:
     ```templ
     <div id="item-wishlist"></div>
     <section id="item-price-history" class="item-section"></section>
     <section id="item-reviews" class="item-section"></section>
     ```

### 4. Handler and route

In `internal/handlers/pages/pages.go`, add `Item`:

1. Parse `chi.URLParam(r, "id")` with `uuid.Parse`. If invalid, return 404.
2. `h.Services.Items.GetByID`. On `pgx.ErrNoRows`, return 404. On any other
   error, return 500.
3. `ActiveTab`: read the `from` query parameter. Use it only if it's one of
   `scan`, `promo`, `map`, `cart` or `account`; otherwise use `""`.
4. If `item.IsRecipe`, call `h.Services.Recipes.GetByItemID`. On success,
   fill `Ingredients`, `Feeds` and `RecipeTotal` from it. If it returns
   `pgx.ErrNoRows`, just show the item without recipe details.
5. Render `pages.ItemContent(data)` for HTMX requests, `pages.ItemPage(data)`
   otherwise (README rule 3).

In `internal/router/router.go`, under the public pages:

```go
r.Get("/item/{id}", h.Pages.Item)
```

### 5. Link to it

Use the link pattern from README rule 4, adding `?from=<tab>` to the URL.

| Where | File | What becomes a link | `from` |
|---|---|---|---|
| Scan result | `templates/pages/scanresult.templ` (from plan 01) | image and name | `scan` |
| Promo card | `templates/pages/promo.templ`, `PromoCard` | image and name | `promo` |
| Map aisle list | `templates/pages/storemap.templ`, `MapLegendAisle` | product name | `map` |
| Cart line | `templates/pages/cart.templ`, `CartItem` | image and name | `cart` |

The Add to Cart, quantity and remove buttons must **not** be inside the
links.

### 6. Styles

Add an `/* Item page */` section to `app.css`, using the plan 02 variables:

- `.item-detail`: one column; at `min-width: 40rem`, two columns
  (`minmax(0, 1fr) minmax(0, 1fr)`) with the image on the left.
- `.item-media img`: `width: 100%`, `aspect-ratio: 1`,
  `object-fit: contain`, rounded corners.
- `.item-section`: spaced from the content above it with `--space-5`.
- `.back-link`: small, muted colour, with `--touch-target` minimum height.

## Verify

1. Run the commands in the README's Verify section.
2. In the app, check each link from step 5 opens the item page. The URL
   changes to `/item/...`, the right tab stays highlighted, and Back
   returns to the previous page.
3. Reloading `/item/{id}` directly shows the full page, with the tab bar.
4. `/item/not-a-uuid` and `/item/00000000-0000-0000-0000-000000000000`
   both return 404.
5. Create a recipe in `/admin/recipes`, open its item page, and check the
   ingredients and "Feeds N" show.
6. Sign out, then tap Add to Cart anywhere. You're sent to `/login`.
