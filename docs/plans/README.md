# go-shop work plans

These plans bring go-shop up to feature parity with the original Expo app
(`../Scan-Expo`), fix a security bug, and make the UI responsive.

Each numbered file is **one task**. Do them in order: later plans depend on
earlier ones. Do not start a plan until the previous one passes its
**Verify** section.

| # | Plan | Depends on |
|---|------|-----------|
| 00 | [Setup and migrations](00-setup-and-migrations.md) | — |
| 01 | [Scan result escaping (security)](01-scan-result-escaping.md) | 00 |
| 02 | [Responsive CSS foundation](02-responsive-css.md) | 01 |
| 03 | [Item detail page](03-item-detail-page.md) | 02 |
| 04 | [Reviews and price history](04-reviews-and-price-history.md) | 03 |
| 05 | [Wishlists](05-wishlists.md) | 03 |
| 06 | [Checkout and receipts](06-checkout-and-receipts.md) | 03, 04 |
| 07 | [Recipes on the Promo page](07-recipes-on-promo.md) | 03 |
| 08 | [Map search](08-map-search.md) | 02, 03 |
| 09 | [Bitcoin payments and one-command install](09-bitcoin-payments.md), draft | Orders (commit eb68ca5), 10 |
| 10 | [Owner account and staff permissions](10-owner-and-permissions.md), draft; run before 09 | Orders (commit eb68ca5) |

## How to run a plan in Cline

Use Act mode with reasoning set to high. Start a **new Cline task for each
plan** so the context stays small, with this prompt:

> Read `docs/plans/README.md`, then implement `docs/plans/NN-name.md`
> exactly. Work through the steps in order. Run every command in the Verify
> section and fix any failures before finishing. If a step is ambiguous or
> the code does not match what the plan describes, stop and ask instead of
> guessing.

After a plan passes Verify, commit it (one commit per plan) before starting
the next.

## Running plans 09 and 10

Run one phase per Cline task, in this order, and commit each one separately:

| Step | Phase | What it adds |
|---|---|---|
| 1 | Plan 10, phase 1 | Owner, roles and permissions |
| 2 | Plan 10, phase 2 | Authenticator codes |
| 3 | Plan 09, phase 1 | Invoices and payments |
| 4 | Plan 09, phase 2 | Bitcoin screens |
| 5 | Plan 09, phase 3 | Refunds in cash or by the owner |
| 6 | Plan 09, phase 4 | Refund wallet |
| 7 | Plan 09, phase 5, with plan 10, phase 3 | Installer, backups and updates |
| 8 | `CLAUDE.md` check, below | One accurate guide |

Use this prompt, with the plan and phase filled in:

> Read `CLAUDE.md`, then read all of `docs/plans/NN-name.md`. Implement only
> phase N. Work through its steps in order. Add the tests from its Verify
> section that apply to this phase, run every command there, and fix any
> failures. Update `CLAUDE.md` as the plan describes, in the same commit. If a
> step is unclear, or breaks a decision in "What Go Shop is", stop and ask.

Have each phase reviewed before starting the next. For these two plans, follow
`CLAUDE.md` where it disagrees with the rules below: the rules about logged-in
shoppers are out of date, and `make generate` replaces `templ generate`.

**The `CLAUDE.md` check (step 8).** Read the whole file against the code. Fix or
remove anything that is no longer true, remove the *planned* marks, and merge
repeated rules. Keep "What Go Shop is" at the top, and move long details to
`docs/` with a link, so the file stays short enough to read in every task.

## Rules for every plan

1. **Never edit `*_templ.go` files.** They are generated. Edit the `.templ`
   file, then run `templ generate`.
2. **Never build HTML with `fmt.Sprintf`, string concatenation, or
   `w.Write([]byte("<..."))`.** Always render a templ component. templ
   escapes values automatically; hand-built HTML does not (see plan 01).
3. **Page handlers render two ways.** Tab navigation uses HTMX
   (`hx-target="#main-content"`), so every page handler must render only the
   inner content when the request is from HTMX and the full page otherwise.
   Follow the existing pattern in `internal/handlers/pages/pages.go`:
   ```go
   if r.Header.Get("HX-Request") == "true" {
       pages.PromoContent(items).Render(r.Context(), w)
       return
   }
   pages.Promo(items).Render(r.Context(), w)
   ```
   Every new page gets two components: `XPage(...)`, which wraps
   `@layouts.AppPage(title, activeTab)`, and `XContent(...)` with the body.
4. **Links inside the customer app** should navigate like the tab bar does,
   so the page doesn't fully reload:
   ```templ
   <a href={ templ.SafeURL(url) } hx-get={ url } hx-target="#main-content" hx-push-url="true" hx-swap="innerHTML">
   ```
5. **Database schema changes go in two places**, and must be idempotent
   (`CREATE TABLE IF NOT EXISTS`, `CREATE INDEX IF NOT EXISTS`):
   - `internal/db/conn.go`: the `statements` slice in
     `runMigrationStatements`. This is what actually runs at startup.
   - `db/schema.sql`: used by Docker to initialise a new database.
6. **Services** live in `internal/services/`, take `*pgxpool.Pool`, and are
   registered in `internal/services/services.go`. Copy the scan style of
   `items.go`: the column list in the `SELECT` must match the `Scan` order.
   For "not found", check `errors.Is(err, pgx.ErrNoRows)` (import
   `github.com/jackc/pgx/v5`) and return HTTP 404.
7. **Logged-in user:** `auth.GetSession(r.Context())` returns
   `*auth.SessionData` or `nil` for guests. Do **not** use
   `h.Auth.RequireAuth`, which redirects to the *admin* login. Plan 03 adds
   `auth.RequireUser` for customer pages.
8. **Ownership:** any query that reads or changes a user's data (cart,
   wishlists, receipts, reviews) must include `user_id = $N` in the `WHERE`
   clause, so a user can never read or change another user's rows by
   guessing an ID.
9. **User feedback** for HTMX actions uses the existing toast trigger:
   ```go
   w.Header().Set("HX-Trigger", `{"showToast": {"message": "Added to cart", "type": "success"}}`)
   ```
10. **CSS** goes in `static/css/app.css` (customer) or `static/css/admin.css`
    (admin), under a `/* Section name */` comment. Use the variables from
    plan 02 (`--space-*`, `--text-*`). No `<style>` blocks in templates, no
    `style="..."` attributes, and no fixed pixel widths for layout.
11. **Stay in scope.** Don't refactor unrelated code, rename things, or add
    Go modules or JS libraries unless a plan says so.

## Verify (used by every plan)

From the repo root, all of these must succeed with no errors:

```powershell
templ generate
go vet ./...
go build -o bin/server.exe ./cmd/server
```

To run the app, you need Docker Desktop for the database:

```powershell
docker compose up -d db
$env:DATABASE_URL = "postgres://goshop:goshop@localhost:5432/goshop?sslmode=disable"
$env:ENV = "development"
$env:DATA_DIR = "./data"
go run ./cmd/server
```

Then open http://localhost:8080. The first run redirects to `/setup` to
create an admin. Add a few items with barcodes and images in
`/admin/inventory` so the pages have something to show.

Each plan lists extra manual checks to do in the browser.
