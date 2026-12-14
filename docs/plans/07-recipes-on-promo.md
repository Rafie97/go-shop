# 07 — Recipes on the Promo page

## Goal

The Promo page shows two sections, like the original app's "Today's Best
Deals": a row of take-and-make recipes, then the items on sale. A "See all"
link opens a page listing every item in the store.

## Steps

### 1. Handler

In `internal/handlers/pages/pages.go`, `Promo`: also load
`h.Services.Recipes.GetAll(r.Context())`. If that fails, log the error and
carry on with no recipes, rather than failing the whole page. Pass both
lists to the templates: `PromoContent(items, recipes)` and
`Promo(items, recipes)`.

The template needs the recipe's item, its `Feeds` and its `TotalCost`.
`RecipeWithDetails` (in `internal/services/recipes.go`) has all of these.
Check what `templates/admin/recipes.templ` does to get recipe data into a
template, and do the same here.

### 2. Promo template

In `templates/pages/promo.templ`:

- Change the page heading to "Today's best deals".
- First section: "Take-and-make recipes". Only render it if there are
  recipes. Show them in a horizontal row that scrolls sideways
  (`.recipe-row`). Each `RecipeCard` shows the image, name,
  "Feeds N", and the price (`$%.2f` of the recipe item's price), and links
  to `/item/{itemID}?from=promo` (README rule 4).
- Second section: "On sale", with a "See all" link to `/promo/all` on the
  right of the heading (HTMX link pattern), then the existing grid of
  `PromoCard`s. Keep the existing empty state when nothing is on sale.

Leave the Add to Cart button off `RecipeCard`; the item page has one.

### 3. All items page

Add `AllItems` to `pages.go`, for `GET /promo/all`. It loads
`h.Services.Items.GetAll`, leaves out recipe items (`IsRecipe`), and renders
`AllItemsPage` / `AllItemsContent` (README rule 3) with `ActiveTab`
`"promo"`. The page has a back link, the heading "All items", and the same
grid and `PromoCard` component as the Promo page. Show the "ON SALE" badge
only on promo items: check `PromoCard`, which currently always shows the
badge, and make it depend on `item.Promo`.

Register `/promo/all` in `router.go` **before** any other `/promo` routes.

### 4. Styles

Add to the `/* Promo Page */` section of `app.css`:

```css
.recipe-row {
  display: grid;
  grid-auto-flow: column;
  grid-auto-columns: minmax(min(14rem, 75%), 1fr);
  gap: var(--space-3);
  overflow-x: auto;
  scroll-snap-type: x mandatory;
  padding-bottom: var(--space-2);
}
.recipe-row > * {
  scroll-snap-align: start;
}
```

Add a `.section-header` rule (heading and "See all" link on one row,
spread apart). Give recipe cards an accent colour that sets them apart from
sale items, using `--secondary`.

## Verify

1. Run the commands in the README's Verify section.
2. With at least one recipe in `/admin/recipes` and one promo item: `/promo`
   shows the recipe row first, then "On sale". Each recipe card shows
   "Feeds N" and opens its item page.
3. With no recipes, the recipe section is hidden completely (no empty
   heading).
4. On a 375px-wide screen, the recipe row scrolls sideways and the page
   itself doesn't.
5. "See all" opens `/promo/all`, which lists every non-recipe item. Only
   sale items have the "ON SALE" badge, both there and on `/promo`.
6. Reloading `/promo/all` directly shows the full page with the Promos tab
   highlighted.
