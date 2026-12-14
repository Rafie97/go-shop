# 08 — Map search

## Goal

On `/map`, a search box finds products by name, lists them with their
aisle, and highlights those aisles on the grid. Products in the aisle list
link to their item pages (plan 03 already added those links).

## Steps

### 1. Service

In `internal/services/storemap.go`, add:

```go
type ProductLocation struct {
	Item models.Item
	X    int
	Y    int
}

// SearchProducts finds items in storeMapID's aisles whose name contains
// query (case-insensitive). At most 20 results, ordered by name.
func (s *StoreMapService) SearchProducts(ctx context.Context, storeMapID uuid.UUID, query string) ([]ProductLocation, error)
```

Query:

```sql
SELECT i.id, i.barcode, i.name, i.category, i.image_link, i.price, i.promo,
       i.stock, i.is_recipe, i.created_at, i.updated_at,
       a.coordinate_x, a.coordinate_y
FROM aisle_products ap
JOIN aisles a ON a.id = ap.aisle_id
JOIN items i ON i.id = ap.item_id
WHERE a.store_map_id = $1 AND i.name ILIKE '%' || $2 || '%'
ORDER BY i.name
LIMIT 20
```

Check `GetAisleProducts` in the same file to confirm the table and column
names match, and follow its scan style.

### 2. Partial

Add `MapSearch` to `partials.go`, for `GET /partials/map-search`. It takes
query parameters `q` and `map_id`:

- Trim `q`. If it's empty, render `MapSearchResults(nil, "")`, which is
  empty and clears the highlights.
- If `map_id` isn't a valid UUID, return 400.
- Otherwise call `SearchProducts` and render `MapSearchResults(results, q)`.

Register it in the `/partials` group in `router.go`.

### 3. Templates

In `templates/pages/storemap.templ`:

- Above `.map-container` (only when the map exists), add a search input:
  ```templ
  <input type="search" name="q" class="search-input map-search"
  	placeholder="Find a product"
  	autocomplete="off"
  	hx-get={ "/partials/map-search?map_id=" + data.StoreMap.ID.String() }
  	hx-trigger="input changed delay:300ms, search"
  	hx-target="#map-search-results"
  	hx-swap="innerHTML"/>
  <div id="map-search-results" aria-live="polite"></div>
  ```
  Use a `<label>` (it can be visually hidden) for accessibility.
- `MapSearchResults(results []services.ProductLocation, q string)`: if `q`
  is empty, render nothing. If there are no results, render
  "No products match “q”". Otherwise render a list. Each row has the
  product name (linking to `/item/{id}?from=map`), its price, and
  "Aisle (x, y)".
  Wrap the list in an element that carries the coordinates for the
  highlight script, for example
  `<div class="map-search-list" data-highlight="3,4;7,2">`. Build that
  string in a Go helper in the same file. Always render this wrapper, even
  when empty (with `data-highlight=""`), so the script can clear old
  highlights.

If `templates/pages` shouldn't import `services` (check how plan 04 handled
this), define the type in the templates package and convert in the
handler.

### 4. Highlight script

In `static/js/app.js`, after an HTMX swap into `#map-search-results`:

1. Remove the class `highlight` from every `.map-cell`.
2. Find the `[data-highlight]` element in the swapped content. Split its
   value on `;`, then each part on `,`, to get x and y.
3. Add `highlight` to `.map-cell[data-x="X"][data-y="Y"]` for each pair.

If `app.js` already has an `htmx:afterSwap` listener (plan 02 may have
added one), add this logic to it, checking
`event.detail.target.id === 'map-search-results'`.

### 5. Styles

In the `/* Map Page */` section of `app.css`:

```css
.map-cell.highlight {
  outline: 3px solid var(--warning);
  outline-offset: -3px;
  z-index: 1;
}
```

Also style `.map-search` (full width, with `--space-3` below it) and the
results list (compact rows, each at least `--touch-target` tall).

## Verify

1. Run the commands in the README's Verify section.
2. In `/admin/map`, put at least two products in two different aisles.
3. On `/map`, type part of one product's name. Within about half a second,
   the matching rows appear and their aisles are outlined on the grid.
4. Change the search: the old highlights disappear and the new ones show.
   Clear the box: the results and all highlights disappear.
5. Search for something that doesn't exist: "No products match" shows, with
   no highlights.
6. Tapping a result opens the item page with the Map tab highlighted.
7. Searching for `<b>x</b>` shows the text literally in the "No products
   match" message.
