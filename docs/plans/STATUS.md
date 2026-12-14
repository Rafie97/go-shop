# Plan status

- 00 — done
- 01 — done
- 02 — done
- 03 — todo
- 04 — todo
- 05 — todo
- 06 — todo
- 07 — todo
- 08 — todo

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

