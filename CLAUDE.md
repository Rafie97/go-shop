# Go Shop — Claude Code Guide

Self-hosted grocery shopping assistant. One Go binary serves both a mobile-first
customer app and an admin portal from the same origin. Runs as a simple container
or as a NixOS module from this flake, normally on a LAN server so any device on
the network can reach the shop (by IP or LAN hostname) — including the closest
router / WAN edge.

Keep this file current: when behavior, config, or deployment changes, update it
in the same commit. `docs/plans/STATUS.md` is history, not current truth.

## Scope and threat model

- Production runs in a store on the store's LAN (a host near the router/WAN
  edge). Customers are shoppers on the store Wi-Fi and are **strangers**: every
  client is untrusted input. There is no customer signup/login (guest mode).
- The app is **never reachable from the internet**: no port forwarding. HTTPS
  is obtained with ACME DNS-01 (no HTTP-01), so the server needs no inbound
  public ports beyond the LAN.
- Admin/staff accounts are the only authenticated users; only `admin` manages
  users and roles. Admins can create staff, reset passwords and disable
  accounts; staff change their own password.
- Guest identity: each browser gets a random guest ID in a server-signed
  `goshop_guest` cookie (HttpOnly, SameSite=Lax, Secure when `PUBLIC_URL` is
  https; signed with a key derived (`internal/keys`, purpose
  `guest-cookie`) from the secret generated once and stored in
  `app_settings` under `guest_cookie_key`). The guest ID is used **only** for rate limits — carts
  and receipts stay in localStorage and review authorship still uses the
  `X-Guest-Id` header. A client that discards the cookie is not trusted; it
  just falls back to the per-IP limits.
- LANs are hostile: setup, login, reviews and the other public POST routes are
  guarded (one-time setup code, throttling, per-IP rate limits, body limits),
  and `X-Forwarded-*` headers are trusted only from configured proxy addresses.
  Limits: staff login has no per-IP failure lockout — attempts for one
  username run one at a time, failures for that account add a growing delay
  (500ms doubling to 8s, reset on success, 15-minute expiry), at most 4
  password checks run at once (3 shared, 1 reserved for known staff
  devices), and the waiting queue is capped per username
  (3) and per IP (5); total waiting (queue plus delay) is capped at 9s, and
  a full queue or a wait past that budget renders the login page with a
  "try again" message and status 429. Known staff devices: after a
  successful staff login the browser gets a signed per-user
  `goshop_staff_device_<user id prefix>` cookie (user ID, random device ID,
  the `users.device_epoch` read by that login; HttpOnly, SameSite=Strict,
  Path=/admin, Secure when `PUBLIC_URL` is https, 400 days; key derived with
  purpose `staff-device`), so several staff on one shared computer are each
  remembered. A login with a valid device cookie for that username uses its
  own lane keyed by device — own queue, own failure delay, the reserved
  password-check slot, no IP queue — so guesses without the cookie (even
  from the same IP) cannot delay or block it. A wrong password from a known
  device also counts against the account lane (no extra guessing lane), but
  account-lane failures never slow the device lane. The cookie never
  replaces the password; a password reset/change or disabling the account
  bumps `device_epoch`, which invalidates every device cookie of that user.
  Usernames over 100
  characters are rejected before the throttle; unknown usernames still do a
  dummy bcrypt compare so they take as long as wrong passwords; every limiter
  map is hard-capped and expired entries are removed by janitor timers; IPv6
  clients are grouped by /64 for every IP-based limit; public POSTs are
  capped at 240/min per guest ID plus an overall 1200/min per IP; review
  posts at 10/min per guest ID plus 30/min per IP; requests without a valid
  guest cookie count only against the IP cap; every non-GET request body is
  capped at 1 MiB.
- Scanner: camera access is only available in a secure context; the app works
  over plain HTTP for development but browsing on the LAN is expected to use
  the HTTPS `PUBLIC_URL`. `scanner.js` shows an explicit "Camera needs HTTPS"
  card when `window.isSecureContext` is false, uses the native
  `BarcodeDetector` where available, and otherwise loads the vendored
  `@zxing/browser` 0.2.1 UMD build (`static/js/zxing-browser.min.js`, global
  `ZXingBrowser`). There is no CDN dependency. `scanner.js` is loaded by the
  customer base layout (not the scan page) so HTMX navigation from another tab
  to Scan starts the camera; leaving the page stops the stream, the ZXing
  controls and the BarcodeDetector animation-frame loop (generation guard).
  Every `initScanner` bumps the generation first; after `getUserMedia` (and
  the ZXing load) resolves it checks the generation and that its video
  element is still in the page, and stops the new stream's tracks instead of
  attaching them if the shopper left during the permission prompt.

## Current state (2026-12)

- **Customer app (guest mode, no accounts)**: `/` redirects to `/scan`;
  `/scan` (camera barcode scanner), `/promo`, `/promo/all`, `/map`, `/cart`,
  `/account`, `/account/wishlists`, `/account/wishlists/{id}`,
  `/account/receipts`, `/account/receipts/{id}`, `/item/{id}`, `/connect`
  (QR code for phones). Cart, wishlists, receipts and the review author id
  live in the browser's `localStorage` (`static/js/store.js`). The server only
  prices that state and renders HTML fragments from `POST /partials/...`.
  Clearing site data erases everything; nothing syncs between devices.
- **Admin portal** (`/admin/*`): username + password (bcrypt cost 12), session
  token in Postgres, cookie `session` (HttpOnly, SameSite=Lax). Roles `admin`
  and `manager` pass `RequireAdmin`; user and role management is admin-only
  (`RequireAdminRole`). Admins create staff, reset passwords and disable
  accounts; staff change their own password at `/admin/password`. A role
  change, password change or disabling an account ends that user's sessions,
  disabled accounts cannot log in, and the last enabled admin cannot be
  demoted, disabled or removed (demoting it re-renders the row and shows the
  real reason as a toast). Managers do not see the Users sidebar link or
  dashboard card. Passwords are 8+ characters and at most 72 bytes (bcrypt
  limit; rejected with a clear message in setup and every account form);
  password inputs carry `autocomplete="new-password"` and the current/login
  password `autocomplete="current-password"`. Pages: dashboard, inventory,
  promos, store map editor, recipes, users, reviews, device preview.
- **Reviews**: new and edited reviews are stored with `approved = FALSE` and
  stay hidden from the item page until staff approve them at `/admin/reviews`
  (which also deletes). Reviews that existed before moderation was added keep
  `approved = TRUE` via the column default. Approval is optimistic: the form
  carries the review's `updated_at` and a stale value is refused with "This
  review changed, please check it again." Authors still see their own pending
  review on the item page, marked "WAITING FOR APPROVAL", and it is excluded
  from the public list and average. Pending reviews are capped at 100
  (`services.MaxPendingReviews`; editing one's own pending review is still
  allowed), and `/admin/reviews` is paginated 25 per page
  (`services.ModerationPageSize`). Bulk clean-up: pending rows have
  checkboxes for "Delete selected" (`POST /admin/reviews/delete-selected`),
  and "Delete all pending" (`POST /admin/reviews/delete-pending`) shows a
  confirmation page first. Both post `<id>|<updated_at>` tokens taken when
  the page loaded and only delete reviews that are still pending with that
  same `updated_at`; anything approved, edited or new since then is kept
  and counted in the result message.
- **First run**: requests are redirected to `/setup`, which creates the first
  admin. `POST /setup/admin` requires the one-time setup code printed in the
  server log at startup, is rejected once an admin exists, and serialises
  concurrent requests with a Postgres advisory lock.
- **JSON API**: `/api/health`, `/api/setup/status`,
  `/api/items/barcode/{barcode}`.
- **Backend**: Go 1.23+ (chi, pgx/v5, templ, skip2/go-qrcode), PostgreSQL.
  Schema is created idempotently at startup and by `db/schema.sql` for Docker.

## Layout

```
cmd/server/main.go        entry point, HTTP server, graceful shutdown
internal/config           env config
internal/db/conn.go       pgx pool + startup migrations (schema lives here)
internal/auth             sessions (DB tokens), middleware, bcrypt
internal/router           chi routes + middleware (Logger, Recoverer, Compress, noCache)
internal/handlers         pages/, partials/, admin/, api/
internal/services         SQL, pricing, receipt snapshots (pgxpool)
internal/models           domain types
templates/                templ files (layouts/, pages/, admin/, components/)
static/css/app.css        customer styles; admin.css = admin styles
static/js/store.js        guest localStorage store + hydration
static/js/scanner.js      camera + BarcodeDetector / ZXing
static/js/app.js          toasts, grid vars, map fit, HTMX glue
db/schema.sql             Docker init schema (must mirror internal/db/conn.go)
docs/plans/               historical implementation plans + STATUS.md
```

`*_templ.go` files are generated, gitignored and NOT committed (except the
ones inside `vendor/`, which belong to vendored modules): run
`make generate` (= `go run github.com/a-h/templ/cmd/templ generate`) after
editing `.templ`; the Dockerfile and flake do it at build time. The templ CLI
is pinned by `go.mod` and vendored through `internal/tools/tools.go`, so the
generator always matches the vendored templ runtime — never use a templ from
`go install …@latest` or nixpkgs. `vendor/` IS committed (`go mod vendor`).
There is no sqlc (it was removed; services write SQL by hand).

## Rules for changes

1. Never edit `*_templ.go`; edit the `.templ` file and run `make generate`.
2. Never build HTML with `fmt.Sprintf`, string concatenation or `w.Write` —
   render a templ component (templ escapes automatically). Plain-text and JSON
   responses are the only exceptions.
3. Page handlers render two ways: full page, or inner content wrapped in
   `layouts.PageWrapper()` when `r.Header.Get("HX-Request") == "true"`.
   New pages get an `XPage(...)` (wraps `layouts.AppPage`) and `XContent(...)`.
4. Customer links navigate inside the shell:
   `hx-get` + `hx-target="#main-content"` + `hx-push-url="true"` +
   `hx-swap="innerHTML"`.
5. State posted from the browser (`/partials/*`) is untrusted input: parse,
   validate, clamp and re-price server-side. Never trust prices, totals, names
   or ids from localStorage. Caps live at the top of
   `internal/handlers/partials/partials.go`.
6. Admin mutations are non-GET HTMX requests with the cookie session;
   SameSite=Lax is the CSRF defense. Do not add state-changing GET routes.
   Feedback uses the `HX-Trigger` `showToast` payload.
7. Services live in `internal/services`, take `*pgxpool.Pool`, keep SELECT
   column order identical to the `Scan` order, and map `pgx.ErrNoRows` to 404
   in the handler.
8. Schema changes go in both `internal/db/conn.go` (`runMigrationStatements`)
   and `db/schema.sql`, and must be idempotent. `CREATE TABLE IF NOT EXISTS`
   does not alter existing tables; future column changes need explicit
   `ALTER TABLE ... ADD COLUMN IF NOT EXISTS`.
9. CSS goes in `static/css/app.css` (customer) or `static/css/admin.css`,
   under a `/* Section */` comment, using `--space-*` / `--text-*` variables.
   No `<style>` blocks and no inline `style=` for layout. Viewport-specific
   layout switches use media queries (see scan page and map page).
10. No new dependencies unless required; run `go mod vendor` after adding one.
11. Stay in scope; verify before finishing (commands below).
12. No inline `<script>` blocks, no templ `script` templates and no `on*=`
    attributes. The CSP is `script-src 'self'`; put behavior in `static/js/*`
    and wire it with `data-*` attributes or delegated listeners (see
    `app.js`, `map-editor.js`, `preview.js`, `recipes.js`, `scanner.js`).
    Build DOM text with `textContent`, never `innerHTML` with user data.
    Do not use HTMX `hx-on`, `hx-vals`/`hx-vars` or `js:` expressions either:
    htmx evaluates them with `eval`/`new Function`, which the CSP blocks.

## Deployment model

- One process, one listener serves the customer app and `/admin` to the LAN.
- **Container**: `Dockerfile` (Alpine, `CGO_ENABLED=0`, pinned templ, runs
  as non-root `goshop`, `HEALTHCHECK` on `/api/health`) +
  `docker-compose.yml` (development: app on `:8080` over plain HTTP,
  Postgres published on `127.0.0.1:5432` only). Production TLS:
  `docker-compose.tls.yml` override + `.env` (from `.env.example`) adds Caddy
  (`docker/caddy/`, built with a caddy-dns module, default Cloudflare) on
  80/443 with an ACME DNS-01 certificate, removes the app's and Postgres'
  host ports, gives Caddy the fixed address `172.30.0.10` and sets
  `TRUSTED_PROXIES=172.30.0.10/32`, `PUBLIC_URL=https://$SHOP_DOMAIN` and the
  database password from `.env`. `Dockerfile.nix` builds the flake package
  with Nix and copies the static binary into the same Alpine runtime.
  - Docker Desktop (Windows/macOS) NAT does not preserve client addresses: the
    app container's logs show the Docker gateway (for example `172.19.0.1`)
    for every request, so every LAN client shares one IP-based rate limit and
    login IP key. Production Docker therefore needs a **Linux host** (where
    published ports keep the client IP; use host networking if the bridge
    rewrites it), verified from a second device by checking the request log
    line in the app container.
- **NixOS**: `flake.nix` exports `packages.go-shop` (from `nix/package.nix`,
  static `CGO_ENABLED=0` binary, templ generated with the vendored CLI) and
  `nixosModules.go-shop` (from `nix/module.nix`; these two files are the only
  Nix definitions). The module runs the app as system user `goshop` (same
  name as the database role, for peer auth on the local PostgreSQL), sets
  `LISTEN_ADDR`, `STATIC_DIR`, `TRUSTED_PROXIES` (local nginx by default),
  `PUBLIC_URL` (`https://<domain>` when ACME is on) and
  `ADMIN_ALLOWED_NETWORKS`, and has `listenAddress` (default 127.0.0.1 behind
  nginx, 0.0.0.0 without it), `openFirewall` (80/443 with nginx, else the app
  port) and `environment` for extra variables. TLS: `acme.enable` issues the
  certificate with DNS-01 only (`acme.dnsProvider` + `acme.credentialsFile`,
  a lego environment file kept outside the store; assertions refuse
  HTTP-01, `localhost` and a missing email). The module never sets
  `security.acme.acceptTerms`: the machine owner sets it. nginx serves
  `/static/` from the package with `Cache-Control: no-cache` and
  `nosniff` (no immutable caching: file names are not hashed).
- Env vars read by `internal/config`:
  - `LISTEN_ADDR` (default `:8080`)
  - `DATABASE_URL` (default NixOS Unix-socket `goshop`)
  - `STATIC_DIR` (default `static`); the router serves files from this directory.
  - `PUBLIC_URL` (optional canonical origin, e.g. `https://shop.example.org`).
    When set, requests for any other origin are redirected to it (except
    `/api/health`), session cookies carry `Secure` when its scheme is `https`,
    and `/connect` uses it. When unset the app works over plain HTTP for
    development.
  - `TRUSTED_PROXIES` (comma-separated IPs/CIDRs). `X-Forwarded-For` and
    `X-Forwarded-Proto` are honoured only when the immediate peer is in this
    list; the real client IP comes from the rightmost untrusted hop. The NixOS
    modules set `127.0.0.1/32,::1/128` for their local nginx proxy. The server
    refuses to start when `PUBLIC_URL` is https and no trusted proxy is set
    (the redirect would loop).
  - `ADMIN_ALLOWED_NETWORKS` (optional comma-separated IPs/CIDRs). When set,
    every `/admin` and `/setup` route (including `POST /admin/login` and
    `POST /setup/admin`) returns 404 to client IPs outside these networks,
    judged by the trusted-proxy client IP (IPv4-mapped IPv6 is unmapped; an
    unknown client IP is denied). Empty means no restriction. It only helps
    when staff devices and shoppers are on different networks (for example
    shopper Wi-Fi on a guest network/VLAN); on one shared Wi-Fi it adds
    nothing.
  - `RATE_LIMIT_PUBLIC_GUEST` / `RATE_LIMIT_PUBLIC_IP` (per-minute public POST
    budgets, defaults 240 and 1200) and `RATE_LIMIT_REVIEW_GUEST` /
    `RATE_LIMIT_REVIEW_IP` (defaults 10 and 30). Values must be positive
    integers.
- **HTTPS and the camera**: barcode scanning needs `getUserMedia`, which
  browsers only expose in a secure context (HTTPS or localhost). Phones on
  `http://<lan-ip>` can browse, use the cart and admin, but cannot scan. A LAN
  deployment sets `PUBLIC_URL=https://…` and terminates TLS in a reverse proxy
  (nginx on NixOS, Caddy in the compose TLS override) with ACME DNS-01.
  Without `PUBLIC_URL` the app runs over plain HTTP for development only.
- `noCache` middleware sends `Cache-Control: no-cache` for everything; static
  filenames are not hashed, so do not add long-lived immutable caching for
  `/static/`.
- Every response carries security headers: CSP (`script-src 'self'`,
  `style-src 'self' 'unsafe-inline'`, same-origin framing for the preview
  iframe), `X-Content-Type-Options: nosniff`, `X-Frame-Options: SAMEORIGIN`,
  `Referrer-Policy: same-origin`, `Permissions-Policy: camera=(self)`.
  `/` redirects to `/scan` server-side.

## Commands

```bash
nix develop              # or any Go 1.23+ toolchain
make generate            # pinned templ: go run github.com/a-h/templ/cmd/templ generate
go vet ./...
go build -o bin/server ./cmd/server
go test ./...            # unit tests; DB-backed tests skip without TEST_DATABASE_URL

# DB-backed tests (a throwaway schema is created and dropped per test):
TEST_DATABASE_URL="postgres://goshop:goshop@localhost:5432/goshop?sslmode=disable" go test ./...

# Local run against the docker compose dev database:
DATABASE_URL="postgres://goshop:goshop@localhost:5432/goshop?sslmode=disable" go run ./cmd/server

# Windows local preview (starts docker db, builds, runs):
powershell -ExecutionPolicy Bypass -File scripts/dev-windows.ps1
```

Browser-side lifecycle tests (no npm dependencies, Node 18+):
`node --test scripts/js-tests/*.test.js` loads `static/js/scanner.js` into a
tiny fake DOM.

DB-backed tests use `internal/testdb`, which creates and drops an isolated
Postgres schema per test and skips when `TEST_DATABASE_URL` is unset. Manual
checks are tracked in `docs/plans/STATUS.md`.

## Known gaps (reviewed 2026-12-18)

- [x] **P0** Setup guard: `POST /setup/admin` requires the one-time setup code
      printed in the server log, is rejected once an admin exists, and two
      concurrent requests cannot both succeed (advisory lock in
      `Auth.CreateFirstAdmin`). First-run redirect middleware sends other
      requests to `/setup` until an admin exists.
- [x] **P1** LAN HTTP vs production: replaced `ENV` with optional `PUBLIC_URL`
      (HTTPS redirect, `Secure` cookies, `/connect` origin) and
      `TRUSTED_PROXIES`-gated `X-Forwarded-*` handling in `internal/reqinfo`.
- [x] **P1** Camera fallback: vendored `@zxing/browser` 0.2.1
      (`static/js/zxing-browser.min.js`, global `ZXingBrowser`), no CDN, and
      an explicit "Camera needs HTTPS" card when `!window.isSecureContext`.
- [ ] **P1** `docker-compose.yml` publishes Postgres `5432:5432` with
      `goshop/goshop` on every interface. Bind to `127.0.0.1` or drop the host
      port; the app reaches it over the compose network.
- [ ] **P1** NixOS module: `LISTEN_ADDR=127.0.0.1` and firewall ports are tied
      to `nginx.enable`; with nginx off the app is unreachable from the LAN.
      Add `listenAddress` / `openFirewall` options. Default `domain =
      "localhost"` with HTTP-01 ACME cannot work for a LAN box; document
      DNS-01 or add a plain-HTTP/hostname mode.
- [ ] **P1** nginx `/static/` in the flake module sends `expires 1y` +
      `immutable`, contradicting the no-cache policy and un-hashed names.
- [x] **P1** Removed `Config.SessionSecret` / `SESSION_SECRET` / `DATA_DIR` /
      `ENV`; `STATIC_DIR` is wired into the router. Still to remove in the
      NixOS module and Dockerfile (Phase 2): NixOS `sessionSecretFile` /
      `autoGenerateSessionSecret` / openssl key generation, `sqlc` +
      `internal/db/queries.sql` (Dockerfile installs and runs it for nothing),
      `nix/module.nix` + `nix/package.nix`.
- [ ] **P1** Pin `templ` in the Dockerfile to the version in `go.mod`
      (`v0.3.977`); `@latest` can emit code incompatible with the vendored
      templ runtime.
- [ ] **P2** Admin Recipes UI links to `/admin/recipes/new`,
      `/admin/recipes/{id}`, `/admin/recipes/search-items`, `POST
      /admin/recipes`, `PUT /admin/recipes/{id}` — none are routed (404).
- [x] **P2** Removed the broken `/static/js/sw.js` service-worker registration.
- [ ] **P2** `ItemsService.Update` writes `barcode = ''` when the field is
      cleared (Create maps empty to NULL); two such items violate the UNIQUE
      constraint. Normalise empty strings to NULL.
- [ ] **P2** `ItemsService.Search` does not escape LIKE wildcards (map search
      does).
- [x] **P2** Expired sessions are pruned at startup and daily; static
      directories return 404 instead of a file listing.
- [ ] **P2** Schema drift: `users.role` CHECK exists only in `db/schema.sql`;
      `cart_items`, `wishlists`, `wishlist_items`, `receipts`, `receipt_items`
      tables are unused since guest mode.
- [ ] **P2** Docker runtime runs as root, no HEALTHCHECK, `ENV=development`
      baked in. `Dockerfile.nix` copies a dynamically linked Nix binary into
      another nixos/nix image (fragile); prefer `CGO_ENABLED=0` / static build
      + alpine, or `dockerTools`.
- [ ] **P2** `SetupCreateAdmin` renders `err.Error()` into the page; the
      dashboard low-stock count includes recipe items (stock 0).
- [ ] **P2** No tests, no README, `docs/plans/STATUS.md` is historical.

## Reference

- `docs/plans/README.md` — rules used for plans 00–08. Rules about
  `RequireUser` and per-user carts/wishlists/receipts are obsolete: customer
  login was removed in b045517 and guest state is browser-local.
- `docs/plans/STATUS.md` — implementation history and manual verification.
- Original React Native app: `../Scan-Expo`.
