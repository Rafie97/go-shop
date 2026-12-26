# Go Shop — Claude Code Guide

Self-hosted grocery shopping assistant. One Go binary serves both a mobile-first
customer app and an admin portal from the same origin. Runs as a simple container
or as a NixOS module from this flake, normally on a LAN server so any device on
the network can reach the shop (by IP or LAN hostname) — including the closest
router / WAN edge.

Keep this file current: when behavior, config, or deployment changes, update it
in the same commit. `docs/plans/STATUS.md` is history, not current truth.

## Writing (required)

Apply the writing skill below to everything you write in this repo: chat
replies, docs, commit messages, pull requests, code comments and text in the
app. Check the draft against the rules before you send or save it. Quoted text,
code and command output stay exact. Leave existing text alone unless the task
changes it.

@.claude/skills/writing-clearly-and-concisely/SKILL.md

## What Go Shop is

These are decisions, not suggestions. If a task seems to need breaking one,
stop and ask, or in an unattended run leave that part out and record it. Items
marked *planned* are decided but not built; the plan has the
details. Remove the mark when the feature lands.

1. **Open source software that each store runs for itself.** The project
   operates no servers, holds no accounts and collects no data. Nothing may
   depend on a service run by the project.
2. **Made for a store owner, not an engineer.** Installing takes one command
   (*planned*, plan 09). After that the owner works in the admin app and needs
   the server only to install, to restore a backup or to recover a lost owner
   login (*planned*, plan 10).
3. **Strangers share the network.** Every request from a phone is untrusted,
   and the store is never reachable from the internet. Details are in the next
   section.
4. **Shoppers are guests.** They have no accounts, and their cart, lists and
   receipts stay on their phone.
5. **The server decides.** Prices, totals, permissions, and whether an order is
   paid or refunded are always checked on the server.
6. **Paying at the till always works.** Bitcoin is optional, and any failure in
   it sends the shopper to the till.
7. **Go Shop never runs a wallet** (*planned*, plan 09). Owners bring their
   own. The shop knows only the main wallet's address and can never spend from
   it. Refunds come from a second, small wallet with a balance cap.
8. **One owner, then roles.** The owner alone creates roles and changes
   permissions. Everyone else has fewer permissions than the owner, and nobody
   can raise their own.
9. **A stolen password is not enough** to redirect sales, change permissions or
   copy the database. Those need the owner's authenticator code, and signing
   in from a new device also needs one. The most a stolen staff password can
   spend is the daily refund limit.
10. **Few moving parts.** Prefer a little code here to another service or
    library. The app never gets control of Docker or the host.
11. **Mobile first.** Pages grow and shrink smoothly from a small phone to a
    desktop, with sizes set by the CSS variables.

## Scope and threat model

- Production runs in a store on the store's LAN (a host near the router/WAN
  edge). Customers are shoppers on the store Wi-Fi and are **strangers**: every
  client is untrusted input. There is no customer signup/login (guest mode).
- The app is **never reachable from the internet**: no port forwarding. HTTPS
  is obtained with ACME DNS-01 (no HTTP-01), so the server needs no inbound
  public ports beyond the LAN.
- Admin/staff accounts are the only authenticated users. A store has one
  owner; everyone else holds a role made of permissions. Owner-only actions
  (roles and permissions, bitcoin address and refund wallet, backups and
  updates, transferring ownership) are checked with `users.is_owner`, never a
  permission. Someone with `manage_staff` can create, reset, disable or move
  only accounts whose role has strictly fewer permissions than their own.
  Staff change their own password. Staff may link an authenticator app (TOTP:
  RFC 6238, SHA-1, 6 digits, 30-second steps, one step of drift, each code
  once). Linking shows the secret's QR code and key only while linking and
  shows eight one-time recovery codes once (stored hashed; regenerating
  replaces them). The secret is stored encrypted with a key derived through
  `internal/keys` from the app secret in `app_settings`, so a database copy or
  backup holds what is needed to decrypt it: treat backups as secret. Signing
  in from a new device needs an authenticator or recovery code; a valid staff
  device cookie skips it. Sensitive actions use the shared "confirm it's you"
  step: the user's password and, when linked, an authenticator or recovery
  code, for one action only. Wrong codes wait in the login throttle, and a
  known device uses its reserved lane. Codes have their own per-account limit:
  after 5 wrong authenticator or recovery codes in a row, code entry (login
  code step, confirm step and linking) is refused for 15 minutes, doubling
  with each further lockout up to 24 hours; a right code clears the count, and
  every lockout is recorded as `auth.code_lock` in the activity log.
  `server reset-owner` prints a one-time
  link to set a new password and link a new app. The owner must link an
  authenticator before bitcoin can be turned on.
- Guest identity: each browser gets a random guest ID in a server-signed
  `goshop_guest` cookie (HttpOnly, SameSite=Lax, Secure when `PUBLIC_URL` is
  https; signed with a key derived (`internal/keys`, purpose
  `guest-cookie`) from the secret generated once and stored in
  `app_settings` under `guest_cookie_key`). The guest ID is used **only** for rate limits and
  to label stored orders (per-phone order cap) — carts and the shopper's
  receipts stay in localStorage and review authorship still uses the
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
  posts at 10/min per guest ID plus 30/min per IP; checkouts at 5/min per
  guest ID plus 10/min per IP, with at most 5 open orders per guest ID and
  500 in the shop (orders from the last 24 hours count); requests without a valid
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
  live in the browser's `localStorage` (`static/js/store.js`). The server
  prices that state, renders HTML fragments from `POST /partials/...`, and
  stores orders at checkout.
  Clearing site data erases everything; nothing syncs between devices.
- **Admin portal** (`/admin/*`): username + password (bcrypt cost 12), session
  token in Postgres, cookie `session` (HttpOnly, SameSite=Lax). One owner
  (`users.is_owner`) and roles listed in `roles` (`name`, `permissions`).
  Starting roles: Cashier (`orders`), Manager (`orders`, `refund_within_limits`,
  `items`, `reviews`) and Admin (every permission); an old `user` account has
  no role and is refused at login. Permissions: `orders` (see, finish and cancel
  orders), `refund_within_limits`, `refund_above_limits`, `items` (edit items,
  prices, promos, recipes and the map), `reviews`, `manage_staff`,
  `bitcoin_emergency` and `activity_log`. Stored permission names that are not
  on the list are ignored. Every admin route names exactly one permission or
  the owner check (`RequirePermission(name)` / `RequireOwner`); only the login
  page, logout, the signed-in password page and `/admin` itself do not.
  `/admin` shows the dashboard or sends staff to the first page they may open. The owner passes every
  permission and alone can change roles, transfer ownership, change the bitcoin
  address, refund wallet and limits, or back up and update the server. The
  roles page (`/admin/roles`) has the permission checkboxes and the ownership
  transfer with a confirmation step. "Who can manage whom": someone with
  `manage_staff` can create, reset, disable or move only people whose role has
  strictly fewer permissions than their own, and can give them only such roles;
  the owner cannot be disabled, demoted, reset or deleted, and a role held by
  anyone cannot be deleted. Transferring ownership makes the new person the
  owner and the old owner an admin in one transaction. Roles and permissions
  are read on every request, so a change applies on the next request; a role
  change, password change or disabling an account still ends that user's
  sessions, and disabled accounts cannot log in. Login, challenge completion
  and the owner-reset session lock the user row and re-check `device_epoch`
  and `disabled` when inserting the session, so an in-flight sign-in cannot
  leave a session behind a password reset or disable. Pages hide links and buttons
  the signed-in user cannot use. Staff change their own password at
  `/admin/password`. The activity log (`/admin/activity`, `activity_log` table)
  is append-only: who, what, when and the old and new value for role,
  permission, staff and price changes; it never stores secrets and the app has
  no way to edit or delete entries. Authenticator (`/admin/authenticator`,
  signed-in self-service): link or replace an app from its QR code or key
  while linking, show eight recovery codes once, regenerate them (old ones
  stop working); no page shows the secret or codes after linking. Signing in
  from a new device needs a code or recovery code unless the device cookie is
  valid. Owner-only mutations are wrapped by the shared "confirm it's you"
  step (password plus code or recovery code when linked); other sensitive
  routes add their key to `sensitiveRouteKeys`. `cmd/server reset-owner` prints
  a one-time `/reset-owner#token` link that sets a new password, clears the
  authenticator and recovery codes, ends sessions and device cookies, and
  signs the owner in to link a new app. The reset POST checks the link is
  unused, unexpired and belongs to an enabled owner before hashing the
  password, and takes the same shared password-check cap as login (429 and
  a message to reopen the original link when it waits past the budget). If
  the account changes again before its new session is issued, the reset is
  kept and the page says to sign in with the new password or request a fresh
  link.
  Recipes (`/admin/recipes`): `GET /new`, `GET /{id}`
  (editor in the side panel), `GET /search-items?q=` (non-recipe items,
  20 max, marks ingredients already in the form), `POST /` and `PUT /{id}`
  (name 1–255 chars, serves 1–100, optional http(s) image URL, up to 50
  distinct ingredients that must be existing non-recipe items); a save
  re-renders the grid, resets the panel out of band and shows a toast;
  there is no delete yet. Passwords are 8+ characters and at most 72 bytes (bcrypt
  limit; rejected with a clear message in setup and every account form);
  password inputs carry `autocomplete="new-password"` and the current/login
  password `autocomplete="current-password"`. Pages: dashboard, inventory,
  promos, store map editor, recipes, users, roles, reviews, activity,
  authenticator, device preview.

  A self-service password change checks the current password, then updates only
  if the checked password hash, `device_epoch` and enabled state still match,
  so a concurrent reset or disable wins and the stale change fails.
- **Bitcoin payments (backend, plan 09 phase 1)**: `payments` table
  (`order_id` is NULL for the owner's test invoice; `payment_hash` UNIQUE;
  status `pending`, `paid` or `expired`) and `orders.paid_at` / `overpaid`
  (`paid` is separate from the open/done/cancelled status). `internal/lightning`
  turns a Lightning address into its LNURL-pay request, checks the wallet's
  min/max sendable, fetches an invoice, decodes BOLT11 (amount, network,
  payment hash, expiry; fixed field lengths, one `p` and one `s`, exactly one
  of `d`/`h`, valid features, recovery id and low-S with `n`, recoverable R)
  and checks the `verify` URL (LUD-21), reporting paid only when a returned
  secret hashes to the invoice's payment hash; a settled answer whose preimage
  is missing, malformed or does not match is an error (indeterminate), not an
  unpaid answer, so the invoice stays eligible for a later check and no
  replacement code is made. `PaymentsService` reuses an
  order's pending invoice only from the current verified address and only when
  it was created at or after `bitcoin_address_at`, under 5 minutes old and
  unexpired; it allows 5 invoices per order and 200 unpaid invoices under 5
  minutes old shop-wide, and refuses orders that are paid, closed or over 24
  hours old. Before making a replacement invoice it checks every unpaid invoice
  of the order concurrently within 4 seconds: any paid answer refuses the code
  (the order is now paid); any check error refuses a new code and tells the
  shopper to ask staff before paying again. It marks the payment and order
  paid in one transaction (a second paid invoice sets `overpaid`). Concurrent
  checks of one invoice in one process share one wallet call; two processes
  still serialise on the row lock. It polls every unpaid invoice, including
  expired ones, on a fast lane (16 concurrent slots, every 3 seconds for
  invoices under 7 minutes old) and
  a slow lane (4 workers, every minute: every 10 minutes to an hour old, hourly
  to 24 hours, then at once and every 6 hours until 30 days old). Both lanes
  order by `checked_at NULLS FIRST, created_at`. `final_checked_at` is set only
  after the wallet answers "not paid" when the invoice is past both 24 hours
  and its expiry; a wallet error is not an answer. An invoice the wallet
  answers costs at most 30 wallet checks after its first 7 minutes; retries for
  an unanswered final reconciliation every 6 hours until 30 days are on top of
  that ordinary schedule bound. The poller starts at startup so a restart loses
  nothing: a proof the wallet reports late still marks an expired invoice (and
  its order) paid. `internal/price` fetches USD/BTC from the Coinbase Exchange
  ticker and Kraken's last trade, takes the quote time from each reply (not the
  HTTP `Date` header), caches for 60 seconds or until the older source quote
  passes its age limit (even when the newer quote's price is used), refuses
  quote times missing,
  invalid, older than 10 minutes or more than 2 minutes in the future, refuses
  sources more than 2% apart, and rounds sats up with exact rational math.
  `internal/safehttp` is the one client for outside URLs:
  HTTPS only, public IPs only (private, loopback, link-local, IPv6-mapped and
  the IPv4-in-IPv6 ranges 64:ff9b::/96, 64:ff9b:1::/48 and 2002::/16 refused,
  all resolved addresses checked, checked again after every redirect),
  5-second limit and 64 KiB reply cap; tests use `ForTests` with fakes in
  `internal/fakes`. `/admin/bitcoin` (owner, or any admin with `bitcoin_emergency`
  who may also turn bitcoin off at once with no code): the owner saves their
  Lightning address, gets a 1,000-sat test invoice, and confirms with their
  password and authenticator code that the money arrived; only then (and only
  after the wallet's proof) does "Pay with bitcoin" appear to shoppers. Owner
  writes recheck ownership and write their audit entry in the same transaction
  as the settings change (saving the same versioned address changes and logs
  nothing; legacy verified rows with no `bitcoin_address_at` recover by
  re-saving the same address, recording a fresh version, clearing
  verified/enabled and writing the audit entry atomically, and the admin page
  shows unversioned rows as unverified and off and asks the owner to save
  the address again before testing); creating a test invoice requires a
  versioned address and rechecks ownership and that the address version
  did not change across the wallet call. Emergency off rechecks the actor's
  current `bitcoin_emergency` permission and still turns bitcoin off when the
  audit entry cannot be written, after rechecking that permission. A changed
  address needs a new test and every admin sees a banner for 7 days; an old
  paid test invoice never re-verifies an address (only an invoice created after
  the current address was saved does). After emergency off, only the owner
  sees the button to turn bitcoin back on for a verified address. The button
  still requires confirmation. Shoppers' receipts (`POST
  /partials/receipts/detail`) show "Pay with bitcoin" only when bitcoin is on
  and a price is available; `POST /partials/orders/{id}/pay` (own rate limit,
  random order ID is the permission) makes or reuses an invoice and shows the
  dollar and sat amounts, a 5-minute countdown, QR code, "Open in wallet" and
  copy; `GET /partials/orders/{id}/payment` is polled with a plain `every 3s`
  trigger, only reads the database (the background poller asks the wallet),
  says "Paid" (and marks the browser's saved receipt paid) or, after
  5 minutes, hides the invoice and offers a new code; while the payment is
  under 7 minutes old the hidden screen still polls with `late=1` ("If you
  already paid, wait here") until the late check window ends. Inside the
  payment box `PaymentWaiting` and `PaymentLateCheck` replace themselves
  (`outerHTML`); expired/paid answers target `#bitcoin-pay` on the receipt.
  `POST /partials/orders/{id}/pay` gives invoice creation a 12-second context
  but renders with the request context. On an error it shows "Paid" when the
  order is paid (including when reconciliation found an earlier payment); when
  the previous invoice could not be checked it shows "We could not check your
  earlier payment. Ask staff before paying again." in the payment box and
  tells the shopper to ask staff in the receipt status. It shows no new QR
  and keeps the late poller on the last invoice while it is under 7 minutes
  old, so a later paid answer updates both the box and status to Paid. Other
  wallet, price or bitcoin failures answer "pay at the till", never an error
  page. Staff pages show a PAID badge, the sat amount and a warning that
  cancelling a paid order is not a refund; a second paid invoice marks the order PAID TWICE with
  `orders.paid_sat` summed.
- **Orders**: `POST /partials/cart/checkout` re-prices the cart and stores an
  unpaid order in `orders`/`order_items` (`services.OrdersService`), then
  returns the receipt the browser keeps. Names, prices and totals are copied
  and `order_items.item_id` has no foreign key, so later item edits or
  deletes never change an order. Each checkout carries a browser-made
  `checkout_key` UUID (kept in localStorage for up to 15 minutes while the
  cart is unchanged); a repeated key returns the stored order, so double taps
  and retries create one order. Order numbers are sequential from 1001. Staff
  (admin and manager) see `/admin/orders` (newest first, 25 per page) and
  `/admin/orders/{id}`, and close an open order once with `POST …/done` or
  `POST …/cancel`; closed orders cannot be reopened. The app takes no
  payment; the shopper may then pay by bitcoin on their receipt when the
  owner has bitcoin on (above), otherwise the receipt says "Not paid, pay at
  the till". A paid order shows "Paid" on the receipt after a reload (the
  server's order is the truth) and a PAID badge for staff. Checkout does not
  change stock and does not notify staff; a closed order keeps its status and
  only the paid flag changes if a shopper pays it afterwards (staff are warned
  that cancelling a paid order is not a refund).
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
- **First run**: requests are redirected to `/setup`, which creates the owner
  (in the Admin role). `POST /setup/admin` requires the one-time setup code
  printed in the server log at startup, is rejected once an owner exists, and
  serialises concurrent requests with a Postgres advisory lock. On startup an
  upgraded store without an owner makes the oldest enabled admin the owner and
  logs that. The three starting roles are seeded once (`roles_seeded` marker in
  `app_settings`).
- **JSON API**: `/api/health`, `/api/setup/status`,
  `/api/items/barcode/{barcode}`.
- **Backend**: Go 1.23+ (chi, pgx/v5, templ, skip2/go-qrcode), PostgreSQL.
  Schema is created idempotently at startup and by `db/schema.sql` for Docker.
- **Ownership transfer**: transferring ownership requires the target account to
  have a confirmed authenticator linked, rechecked inside the transfer
  transaction before the owner changes.

## Layout

```
cmd/server/main.go        entry point, HTTP server, graceful shutdown
internal/config           env config
internal/db/conn.go       pgx pool + startup migrations (schema lives here)
internal/auth             sessions (DB tokens), middleware, bcrypt
internal/router           chi routes + middleware (Logger, Recoverer, Compress, noCache)
internal/handlers         pages/, partials/, admin/, api/
internal/services         SQL, pricing, stored orders (pgxpool)
internal/models           domain types
templates/                templ files (layouts/, pages/, admin/, components/)
static/css/app.css        customer styles; admin.css = admin styles
static/js/store.js        guest localStorage store + hydration
static/js/scanner.js      camera + BarcodeDetector / ZXing
static/js/app.js          toasts, grid vars, map fit, HTMX glue
db/schema.sql             Docker init schema (must mirror internal/db/conn.go)
internal/safehttp         the checked client for outside URLs (HTTPS, public IPs, 5s, 64 KiB)
internal/lightning        LNURL-pay, BOLT11 decoder and LUD-21 payment proof
internal/price            USD/BTC from two sources, cached, sats rounded up
internal/fakes            fake wallet and price feeds for tests
internal/testdb           per-test Postgres schemas copied from one template
internal/testhttp         Strict response writer for handler tests
docs/plans/               current plans (start at README.md) and finished ones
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
7. Items: barcode, category and image link are nullable. In
   `UpdateItemInput` (and `PUT /admin/inventory/{id}`) a field that is not
   sent is left unchanged and a field sent empty (or whitespace) is cleared
   to NULL (startup migrations turn old `''`/whitespace-only values into
   NULL and trim padded ones; padded barcodes are left unchanged when
   trimming would collide with another item's barcode), so any number of
   items can have no barcode; the inventory edit form leaves the stored
   barcode unchanged only when it submits the exact stored value (a
   preserved padded barcode included), while any other submitted value is an
   explicit change and is trimmed and validated; the edit
   form's promo checkbox only counts when `promo_present` is sent; a barcode already
   used by another item returns `services.ErrDuplicateBarcode`, shown as a
   toast. Admin form errors use `toastNoSwap` (toast + `HX-Reswap: none`)
   so the form keeps what staff typed. Item search escapes LIKE wildcards.
8. Services live in `internal/services`, take `*pgxpool.Pool`, keep SELECT
   column order identical to the `Scan` order, and map `pgx.ErrNoRows` to 404
   in the handler.
9. Schema changes go in both `internal/db/conn.go` (`runMigrationStatements`)
   and `db/schema.sql`, and must be idempotent. `CREATE TABLE IF NOT EXISTS`
   does not alter existing tables; future column changes need explicit
   `ALTER TABLE ... ADD COLUMN IF NOT EXISTS`.
10. CSS goes in `static/css/app.css` (customer) or `static/css/admin.css`,
   under a `/* Section */` comment, using `--space-*` / `--text-*` variables.
   No `<style>` blocks and no inline `style=` for layout. Viewport-specific
   layout switches use media queries (see scan page and map page).
11. No new dependencies unless required; run `go mod vendor` after adding one.
12. Stay in scope; verify before finishing (commands below).
13. No inline `<script>` blocks, no templ `script` templates and no `on*=`
    attributes. The CSP is `script-src 'self'`; put behavior in `static/js/*`
    and wire it with `data-*` attributes or delegated listeners (see
    `app.js`, `map-editor.js`, `preview.js`, `recipes.js`, `scanner.js`).
    Build DOM text with `textContent`, never `innerHTML` with user data.
    Do not use HTMX `hx-on`, `hx-vals`/`hx-vars` or `js:` expressions either:
    htmx evaluates them with `eval`/`new Function`, which the CSP blocks.
14. Every new admin route must name exactly one permission or the owner check
    in `adminRoutes()` (`internal/router/router.go`); a test fails when a route
    has none. New permissions start switched off for existing roles: add the
    constant and checkbox, but do not add it to existing roles in a migration.
15. Any new action touching money, permissions or backups uses the shared
    "confirm it's you" step (`ConfirmRequired`): every owner-only non-GET route
    is wrapped automatically; put any other sensitive route in
    `sensitiveRouteKeys` and make sure a test shows it asks for confirmation.
    Never put an authenticator secret or any code in a page after linking, in
    a log or in the activity log; the reset-owner token travels in the URL
    fragment only.
16. Every call to an outside URL (wallets, prices, and later relays) uses
    `internal/safehttp.New()`: HTTPS only, public IPs only, redirects checked
    again, 5 seconds and 64 KiB. Never use `http.Get` or another client for
    outside calls; tests use the fakes in `internal/fakes` with
    `safehttp.ForTests()`, never a real wallet, price feed or DNS service.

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
    every `/admin`, `/setup` and `/reset-owner` route (including
    `POST /admin/login`, `POST /setup/admin` and `POST /reset-owner`) returns
    404 to client IPs outside these networks,
    judged by the trusted-proxy client IP (IPv4-mapped IPv6 is unmapped; an
    unknown client IP is denied). Empty means no restriction. It only helps
    when staff devices and shoppers are on different networks (for example
    shopper Wi-Fi on a guest network/VLAN); on one shared Wi-Fi it adds
    nothing.
  - `RATE_LIMIT_PUBLIC_GUEST` / `RATE_LIMIT_PUBLIC_IP` (per-minute public POST
    budgets, defaults 240 and 1200) and `RATE_LIMIT_REVIEW_GUEST` /
    `RATE_LIMIT_REVIEW_IP` (defaults 10 and 30) and `RATE_LIMIT_ORDER_GUEST` /
    `RATE_LIMIT_ORDER_IP` (defaults 5 and 10). Values must be positive integers.
- **HTTPS and the camera**: barcode scanning needs `getUserMedia`, which
  browsers only expose in a secure context (HTTPS or localhost). Phones on
  `http://<lan-ip>` can browse, use the cart and admin, but cannot scan. A LAN
  deployment sets `PUBLIC_URL=https://…` and terminates TLS in a reverse proxy
  (nginx on NixOS, Caddy in the compose TLS override) with ACME DNS-01.
  Without `PUBLIC_URL` the app runs over plain HTTP for development only.
- `noCache` middleware sends `Cache-Control: no-cache` for everything; static
  filenames are not hashed, so do not add long-lived immutable caching for
  `/static/`. Conditional requests for `/static/` are ignored (always 200,
  in Go and in the NixOS nginx location) because Nix store files all have
  mtime 1, so a changed file could otherwise get a 304.
- Request log: one line per request after `reqinfo`, ending in
  `client=<real client IP> peer=<RemoteAddr>`; the deployment check reads
  `client=` from two devices.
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

# Tests (need Docker; they use their own Postgres container, then remove it):
scripts/test.sh                        # templates, vet, build, Go and JS tests
scripts/test.sh go ./internal/router   # only go test, with any arguments
scripts/test.sh race                   # Go tests with the race detector, in a container
scripts/test.sh fuzz                   # each fuzz target for 30 seconds
scripts/test.sh browser                # real pages in headless Chrome, in containers
scripts/test.sh images                 # Docker image, HTTPS setup and NixOS module

# Local run against the docker compose dev database:
DATABASE_URL="postgres://goshop:goshop@localhost:5432/goshop?sslmode=disable" go run ./cmd/server

# Recover a lost owner login (prints a one-time reset link; needs DATABASE_URL):
go run ./cmd/server reset-owner

# Windows local preview (starts docker db, builds, runs):
powershell -ExecutionPolicy Bypass -File scripts/dev-windows.ps1
```

Browser-side lifecycle tests (no npm dependencies, Node 18+):
`node --test scripts/js-tests/*.test.js` loads `static/js/scanner.js` and
`static/js/store.js` into a tiny fake DOM.

Every test runs on the developer's machine. GitHub Actions
(`.github/workflows/tests.yml`) runs `scripts/test.sh` and `race` on pushes to
`main` and on pull requests, with the same script; keep it that way, so a
check that passes locally passes there. Pin each action to a commit, keep
`permissions: contents: read`, and never use `pull_request_target` or secrets. `scripts/test.sh` sets `TEST_DATABASE_URL` to its throwaway
database. A plain `go test ./...` skips the DB-backed tests without it; never
point it at the development database. Each DB-backed test gets its own schema
from `internal/testdb`.

The script builds tests with the `testcost` tag, which lowers the bcrypt cost
from 12 to 4 so they run quickly. Never build the server with that tag. Tests
that need the real cost have `//go:build !testcost` and a name starting with
`TestProductionCost`; the script runs them separately.

Each top-level Go test must finish in 2 seconds (10 under the race
detector); the few exceptions are listed in `scripts/test-budgets.txt`. A
test uses only its own schema, temp directory and fakes on `127.0.0.1:0`,
so two runs of the script can go at once.

`internal/testdb` migrates one template schema per test process and copies its
tables, constraints, indexes and seeded rows for each test; DB tests stay
sequential in a package because they share the test database. Each run prints
the covered statement share for every package (`scripts/coverage.js`). The
fuzz targets are `FuzzParseCartLines`, `FuzzParseWishlistSummaries`,
`FuzzParseReceipt`, `FuzzParseReviewFields`, `FuzzParseMapSave`,
`FuzzForwardedClient` and `FuzzDecodeInvoice`; an input that fails is kept
under `testdata/fuzz` and replayed by the everyday command.

Browser tests (`scripts/test.sh browser`) run the Linux build, Postgres and
headless Chrome in containers sharing one network (the app in Chrome's
network namespace, so the shop is on localhost and the fake camera video
decodes). Node drives Chrome over CDP with its built-in WebSocket only. Each
test has 10 seconds and a failure saves a screenshot; pages are checked at
320, 360, 768 and 1280 pixels for horizontal overflow, console errors,
blocked scripts and phone controls under 40 pixels tall (`.role-btn`,
`.device-btn` and `.chip-remove` get the touch height on phones).
`scripts/test.sh images` builds the image through Compose (healthy, non-root,
data kept across a restart), checks the Caddy TLS setup with Caddy's test
certificates (redirect, Secure cookies, ignored forged X-Forwarded-For) and
runs `nix flake check` with the nginx-login VM test in `nixos/nix`, skipping
them with a message when `/dev/kvm` is missing.

Test rules (the full list is in `docs/plans/11-tests.md`): a bug fix starts
with a test that fails. Test through HTTP where a person would notice the
problem, and wrap routers in `testhttp.Strict`, which fails when a header is
set too late to reach the browser. Use fakes, never real outside services.
Pass in a clock instead of waiting. Anything that changes money, orders or
owners gets a test with two requests arriving at once and one where the server
stops halfway. A flaky test is a bug: fix it or the code, never retry. Keep to
the time limits and never raise a budget to pass. The coming browser and image
tests are in `docs/plans/11-tests.md`.

## Known gaps (reviewed 2026-12-19)

Fixed in the 2026-12 hardening work (see git history): setup guard, PUBLIC_URL
and trusted proxies, vendored ZXing, staff accounts and login protections,
review moderation, CSP, Postgres bound to localhost in dev, NixOS listen and
firewall options with DNS-01 only ACME, nginx static caching, dead secret
options and sqlc removed, Nix files consolidated, templ pinned everywhere,
non-root Docker image with HEALTHCHECK and a Caddy TLS override, README and
`docs/DEPLOYMENT.md`.

Still open:

- [ ] **P1** The public repo has no `LICENSE` file, so nobody else has clear
      permission to use the code. The maintainer must choose one.
- [ ] **P2** `cart_items`, `wishlists`, `wishlist_items`, `receipts`,
      `receipt_items` tables are unused since guest mode.
- [ ] Not verifiable without real hardware: ACME certificate issuance through
      a real DNS provider, the two-device client IP check on a real LAN, and
      camera scanning on real phones. The container tests cover the Docker
      image, the Caddy TLS setup with test certificates, and (with
      `/dev/kvm`) the NixOS VM through nginx.

## Reference

- `docs/DEPLOYMENT.md` — deploying on a store LAN (NixOS or Docker + Caddy).
- `docs/plans/README.md` — current work: the run order, the Cline prompt and how
  to write a new plan. Plans 00–08 are finished history; do not follow their
  rules.
- `docs/plans/STATUS.md` — implementation history and manual verification.
- `../Scan-Expo` — the app Go Shop was first ported from. It is not a target:
  do not copy its features or behavior unless a plan says so.
