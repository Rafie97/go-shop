# 01 — Scan result escaping (security fix)

## Goal

Stop the scan result partial from building HTML by hand, which lets an
attacker run script in a user's browser.

## The bug

`ScanResult` in `internal/handlers/partials/partials.go` builds its response
with `fmt.Sprintf` and string concatenation. Two values reach the page
unescaped:

- `barcode`, which comes straight from the URL query
  (`/partials/scan-result?barcode=...`). Anyone who gets a user to open a
  crafted link can run script in that user's session.
- `item.Name`, `item.Category.String` and `item.ImageLink.String`, which
  come from the database.

## Steps

### 1. Create the templates

Create `templates/pages/scanresult.templ`:

```templ
package pages

import (
	"fmt"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/templates/components"
)

templ ScanResultItem(item models.Item) {
	<div class="scan-result-item">
		<div class="scan-item-image">
			if item.ImageLink.Valid && item.ImageLink.String != "" {
				<img src={ item.ImageLink.String } alt={ item.Name }/>
			} else {
				<div class="item-placeholder"></div>
			}
			if item.Promo {
				@components.Badge("ON SALE", "promo")
			}
		</div>
		<div class="scan-item-info">
			<h3 class="scan-item-name">{ item.Name }</h3>
			if item.Category.Valid {
				<span class="item-category">{ item.Category.String }</span>
			}
			<span class="scan-item-price">{ fmt.Sprintf("$%.2f", item.Price) }</span>
		</div>
		<button
			class="btn btn-primary btn-block"
			hx-post={ "/partials/cart/add?item_id=" + item.ID.String() }
			hx-swap="none"
		>
			Add to Cart
		</button>
	</div>
}

templ ScanNotFound(barcode string) {
	<div class="scan-not-found">
		<p>Item not found</p>
		<p class="barcode">{ barcode }</p>
	</div>
}
```

Check that `components.Badge("ON SALE", "promo")` renders the same markup
the old code produced (`<span class="badge badge-promo">ON SALE</span>`).
If it doesn't, write that `<span>` directly instead.

### 2. Rewrite the handler

Replace the body of `ScanResult` so it only renders components:

```go
func (h *Handler) ScanResult(w http.ResponseWriter, r *http.Request) {
	barcode := r.URL.Query().Get("barcode")
	if barcode == "" {
		pages.ScanHint().Render(r.Context(), w)
		return
	}

	item, err := h.Services.Items.GetByBarcode(r.Context(), barcode)
	if err != nil {
		pages.ScanNotFound(barcode).Render(r.Context(), w)
		return
	}

	pages.ScanResultItem(*item).Render(r.Context(), w)
}
```

Remove the `fmt` import from `partials.go` if nothing else uses it.

### 3. Look for the same mistake elsewhere

Search all Go files outside `*_templ.go` for hand-built HTML:

```powershell
git grep -n -e "w.Write(\[\]byte(" -e "Sprintf(\`<" -e "Sprintf(\"<" -- "*.go" ":!*_templ.go"
```

For each match that writes HTML containing a variable, convert it to a
templ component the same way. List every place you changed.

## Verify

1. Run the commands in the README's Verify section.
2. Run the app. Visit this URL; the page must show the text `<b>x</b>`
   literally, **not** bold text:
   `http://localhost:8080/partials/scan-result?barcode=%3Cb%3Ex%3C%2Fb%3E`
3. In `/admin/inventory`, create an item named `<i>Test</i>` with barcode
   `12345`. Visit `/partials/scan-result?barcode=12345`. The name must show
   the tags as literal text.
4. Scanning a real barcode on `/scan` still shows the item and the Add to
   Cart button.
