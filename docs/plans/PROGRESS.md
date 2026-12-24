# Progress on the overnight build

Each entry records one step from `docs/plans/README.md`: the step and commit,
what was built, the last lines of each check, what is missing, the questions
with the choice made, and what to check by hand.

## Step 2 — Plan 11, phase 1: Test foundations

Commit: this step's commit on `overnight-build`.

What was built:
- `internal/testdb` migrates one template schema per test process, then copies
  its tables, constraints, indexes and seeded rows for each test.
- `TestSchemaSQLMatchesStartupMigrations` loads `db/schema.sql` and the startup
  migrations into two schemas and fails on any table, column, default, check,
  foreign key, index or sequence difference; migrating the schema.sql schema
  changes nothing.
- Upgrade fixtures in `internal/db/testdata/upgrades/` (`before-plan-10.sql`,
  `plan-10-phase-1.sql`) load, upgrade without losing a row, and a second
  upgrade changes no schema or row.
- Route sweep tests check security headers, no 5xx for bad IDs, empty, huge and
  invalid-UTF-8 bodies, a login redirect on every staff route without a session,
  and that no GET changes any table.
- A hostile-text test fills shopper and staff text fields and opens every page
  and fragment, failing on unescaped script or quote-injected HTML.
- Area tests cover the store map, scan result, item search, promos, account and
  receipt fragments, wishlists, `/connect`, the JSON API and price history.
- Fuzz targets for cart, wishlist and receipt JSON, the map save, the review
  form and the forwarded-address parser, plus `scripts/test.sh fuzz`.
- Whole-cent cart and receipt arithmetic. The random-cart test found a lost
  cent at $8690.00 (8.25% of 869000 is exactly 940692.5): the old float
  calculation rounded down to 940692 instead of 940693. Both the cart quote and
  checkout now use integer cent arithmetic, rounding half up.
- `scripts/test.sh` prints the covered statement share per package
  (`scripts/coverage.js`).

Checks:
- `scripts/test.sh`: all checks passed.
  Last lines: Slowest: TestKnownDeviceLoginSurvivesGuessFlood 7.71s,
  TestAdminSessionMutationRoutesHandleBadInput 1.71s,
  TestSchemaSQLMatchesStartupMigrations 1.31s; 12.6% all packages.
- `scripts/test.sh race`: race check passed.
  Last lines: Slowest: TestKnownDeviceLoginSurvivesGuessFlood 7.78s,
  TestAdminSessionMutationRoutesHandleBadInput 1.75s,
  TestDeviceCookieInvalidation 0.83s.
- `scripts/test.sh fuzz`: fuzz checks passed (30 seconds per target).
  Last lines: `ok github.com/rafa/go-shop/internal/reqinfo 31.900s`,
  `== Fuzz checks passed`.

What is missing: nothing from this phase.

Questions:
- Parallel DB tests: marking them `t.Parallel()` made individual tests exceed
  the 2-second limit because schema copies and DDL share one Postgres catalog.
  I kept DB tests sequential in a package (packages still run in parallel with
  `-p half`) and marked only pure tests parallel; the everyday command is about
  a minute.

To check by hand: none for this phase. Real browser and container checks come
in phase 2.

## Step 3 — Plan 11, phase 2: Real browser and container tests

Commit: this step's commit on `overnight-build`.

What was built:
- `scripts/test.sh browser` and `scripts/browser-tests/`: the Linux server,
  Postgres and headless Chrome (`chromedp/headless-shell`) in containers on
  one network, with the app in Chrome's network namespace so the shop is on
  localhost and the fake camera works. Node drives Chrome over CDP with its
  built-in WebSocket and fetch only; `make-barcode-y4m.js` generates the
  EAN-13 fake-camera video.
- Browser flows: first setup (wrong code message, then owner), login (wrong
  and right password), item form (create, duplicate barcode toast), recipe
  form (server error toast, ingredient search, save), users and roles forms
  (create, duplicate and empty-name messages), fake-camera scan and add to
  cart, map search, cart quantity, double-tap "Place order" with one receipt,
  receipt, wishlist picker/list/detail, review, staff order done and review
  approval.
- Every customer and admin page at 320, 360, 768 and 1280 pixels: no
  horizontal overflow, no console errors or blocked scripts, and no control
  under 40 pixels tall on phones. Added a phone media query in admin.css for
  `.role-btn`, `.device-btn` and `.chip-remove`; Chrome's vibrate intervention
  log is ignored.
- `scripts/test.sh images` and `scripts/image-tests/`: Compose builds the
  Dockerfile and checks healthy status, user goshop (10001), and data kept
  after `down` + `up`; the TLS override runs with stock `caddy:2.10` and a
  test Caddyfile (`tls internal`) on a unique subnet and random host ports,
  checking the HTTP 308 redirect, Caddy's certificate against its own root,
  Secure login cookies, and that a forged X-Forwarded-For never reaches the
  app log.
- Added `checks.go-shop-vm` to `flake.nix` (a NixOS VM test that logs in
  through nginx) and `nixos.sh`, which runs `nix flake check` in `nixos/nix`
  when `/dev/kvm` exists and otherwise prints a clear skip message.
- `CLAUDE.md` has the new commands and rules and no longer lists Docker image
  builds or Caddy TLS as unverifiable without hardware.

Checks:
- `scripts/test.sh browser`: 103 passed, 0 failed (11 flows and 88 page-width
  checks); `== Browser checks passed`.
- `scripts/test.sh images`: image checks passed (runs as goshop (10001), data
  survived restart), HTTPS checks passed (certificate, 308 redirect, Secure
  cookies, forged XFF ignored), NixOS checks skipped: this machine has no
  `/dev/kvm`; exit 0.
- `scripts/test.sh`: all checks passed; 12.6% all packages.
- `scripts/test.sh race`: race check passed; Slowest:
  TestKnownDeviceLoginSurvivesGuessFlood 7.8s,
  TestAdminSessionMutationRoutesHandleBadInput 1.74s,
  TestDeviceCookieInvalidation 0.87s.
- `scripts/test.sh fuzz`: fuzz checks passed (30 seconds per target); last
  lines: `ok github.com/rafa/go-shop/internal/reqinfo 31.499s`,
  `== Fuzz checks passed`.
- `flake.nix` parses in a `nixos/nix` container (`nix-instantiate --parse`).

What is missing: nothing from this phase that can run here. The NixOS VM test
is defined but was skipped because this machine has no `/dev/kvm`.

Questions:
- The HTTPS test uses stock `caddy:2.10` with a temporary Caddyfile
  (`tls internal`) so no ACME DNS provider is needed; the repo's
  `docker-compose.tls.yml` override, trusted-proxy address and ports are
  exercised with a unique subnet and random host ports.
- The NixOS VM test is defined for x86_64 and aarch64 Linux; it could only be
  syntax-checked here.

To check by hand:
- Run `scripts/test.sh images` on a Linux machine with `/dev/kvm` to execute
  `nix flake check` and the VM login through nginx.
- Real ACME certificate issuance, two-device client IP checks on a LAN, and
  camera scanning on real phones still need real hardware.

## Step 4 — Plan 10, phase 2: Authenticator codes

Commit: this step's commit on `overnight-build`.

What was built:
- RFC 6238 TOTP (SHA-1, 6 digits, 30-second steps) in `internal/auth/totp.go`,
  checked against the RFC's examples; one step of clock drift each way; each
  code accepted once by advancing `user_authenticators.last_step` atomically.
- Linking page `/admin/authenticator` (any signed-in staff): pending secret
  and QR code (skip2/go-qrcode) shown only while linking; first code confirms
  it and shows eight one-time recovery codes once; replacing the app keeps
  the old one until the new one is confirmed. Recovery codes are stored as
  HMAC-SHA256 hashes, work once, and regenerating cancels the old ones.
- Secrets stored encrypted with AES-256-GCM using a key derived through
  `internal/keys` (`authenticator-secret`); recovery hashes, login challenges
  and reset-owner tokens use their own derived keys.
- New-device login: password alone returns a short-lived signed challenge;
  the code step accepts a TOTP or recovery code; a valid staff device cookie
  still skips it. Wrong codes use the login throttle and the known-device
  lane. Password-only, code-only, old, future and reused codes all fail.
- Shared "confirm it's you" step (`ConfirmRequired`): password plus
  authenticator/recovery code when linked, per action. Every owner-only
  non-GET route is wrapped automatically (`POST /admin/roles`, role update,
  delete, ownership transfer replace the old confirm page); other sensitive
  routes can join `sensitiveRouteKeys`.
- `cmd/server reset-owner`: prints a one-time `/reset-owner#token` link
  (token in the fragment; app.js copies it into the form). Using it sets a
  new password, clears the authenticator and recovery codes, ends every
  session, bumps `device_epoch`, marks the link used, signs the owner in and
  sends them to link a new app. Links expire after one hour and work once.
- New tables `user_authenticators`, `recovery_codes`, `owner_resets` in
  `db/schema.sql` and `internal/db/conn.go`; upgrade fixture
  `plan-10-phase-2.sql`. `scripts/coverage-min.txt` requires 90% in
  `internal/auth` (currently 90.7%).
- CLAUDE.md lists the actions that need a code, removes the *planned* mark
  from item 9, and adds the confirmation-step rule.

Checks:
- `scripts/test.sh`: all checks passed; coverage 14.9% all packages,
  internal/auth 90.7% (above the 90% minimum).
- `scripts/test.sh race`: race check passed; Slowest:
  TestKnownDeviceLoginSurvivesGuessFlood 7.69s,
  TestAdminSessionMutationRoutesHandleBadInput 1.8s,
  TestResetOwnerThroughRouter 0.87s.
- `scripts/test.sh browser`: 114 passed, 0 failed (adds linking the app,
  signing in from a second device with a recovery code, and changing a role
  with an authenticator code).
- `scripts/test.sh fuzz`: fuzz checks passed (30 seconds per target); last
  lines: `ok github.com/rafa/go-shop/internal/reqinfo 31.085s`,
  `== Fuzz checks passed`.
- `scripts/test.sh images`: image checks passed, HTTPS checks passed (forged
  X-Forwarded-For ignored), NixOS checks skipped: this machine has no
  `/dev/kvm`; exit 0.

What is missing: actions that do not exist yet (bitcoin address, refund
wallet/limits, backup download) cannot use the confirmation step until plans
09 and 10 phase 3 add them; the router wraps every owner-only mutation
automatically, and the rule in CLAUDE.md covers the rest.

Questions:
- The confirmation step is per request and has no token table: the action
  itself posts to the shared confirm page (password + code) and runs only
  after `VerifyReauth` succeeds, so a code confirmed for one action cannot
  confirm another (codes are single-use anyway).
- Existing confirmation pages for role creation/deletion and ownership
  transfer were replaced by the shared step; role creation/deletion now ask
  for the password (and code when linked) too.

To check by hand:
- NixOS VM test and real ACME/phone checks remain as in step 3.

## Step 5 — Plan 09, phase 1: Invoices and payments

Commit: this step's commit on `overnight-build`.

What was built:
- `internal/safehttp`: the one client for outside URLs. HTTPS only, public IPs
  only (private, loopback, link-local, CGNAT, documentation ranges and
  IPv6-mapped private addresses refused; every resolved address checked
  before dialing; checked again after each redirect), 5-second whole-request
  limit, 64 KiB reply cap, no environment proxy. `ForTests` allows HTTP on
  127.0.0.1 for fakes; `GetWithHeader` returns Date for price freshness.
- `internal/lightning`: `AddressURL` (user@domain to LNURL-pay, strict),
  `RequestInvoice` (checks tag, min/max sendable, callback HTTPS/same scheme,
  status, verify URL, decodes and checks the invoice), `DecodeInvoice` (BOLT11
  bech32, amount multipliers, payment hash, expiry, field lengths, duplicate
  field rules, features, recovery id, R/S bounds, low-S with `n`, cheap
  recoverable-R check) and `CheckPayment` (LUD-21: paid only when
  SHA-256(preimage) equals the invoice's payment hash; settled alone ignored).
- `internal/price`: Coinbase and Kraken, 60-second cache, refuses a down,
  malformed, zero, negative, non-number, stale (over 10 minutes) or over 2%
  apart answer; `SatsForCents` rounds up with exact rational math.
- `internal/fakes`: fake LNURL-pay/LUD-21 wallet (slow, down, bad data, wrong
  amount, no verify URL, twice, lying verify) and fake price feed, plus a
  BOLT11 builder for tests. No real wallet, price feed or DNS is touched.
- `payments` table and `orders.paid_at` / `overpaid` in `db/schema.sql` and
  `internal/db/conn.go`; upgrade fixture `plan-09-phase-1.sql`.
- `PaymentsService`: invoice reuse under 5 minutes, 5 invoices per order,
  200 unpaid invoices under 5 minutes shop-wide (re-checked under an advisory
  lock after the wallet call, so 50 parallel requests cannot pass them),
  refuses paid, closed or over-24-hour orders, 1000-sat owner test invoice,
  and `CheckPayment` marking payment and order paid in one transaction
  (repeat and concurrent checks count once; a second paid invoice sets
  `overpaid`). `CheckDue`/`StartPoller` run at startup and then every 3
  seconds for new invoices and once a minute up to 24 hours for the rest, so a
  payment still counts after the shopper leaves, after 5 minutes, after a
  restart or after the address changes.
- Fuzz target `FuzzDecodeInvoice` added to `scripts/test.sh fuzz`; coverage
  floor now also requires 90% in `internal/lightning`, `internal/price` and
  `internal/safehttp`.

Checks:
- `scripts/test.sh go ./internal/lightning ./internal/price ./internal/safehttp ./internal/services ./internal/db`:
  all pass. Coverage: lightning 90.0%, price 95.7%, safehttp 95.5%, services
  54.1% (payments code 100% on payments.go, 69-83% on the longer functions).
- `scripts/test.sh`: all checks passed; coverage 17.9% all packages;
  internal/lightning 90.0%, internal/price 95.7%, internal/safehttp 95.5%,
  internal/auth 90.7%.
- `scripts/test.sh race`: race check passed; Slowest:
  TestKnownDeviceLoginSurvivesGuessFlood 7.8s,
  TestAdminSessionMutationRoutesHandleBadInput 1.9s,
  TestResetOwnerThroughRouter 0.94s.
- `scripts/test.sh fuzz`: fuzz checks passed, including the new
  `FuzzDecodeInvoice` (last lines: `ok github.com/rafa/go-shop/internal/lightning 31.216s`,
  `== Fuzz checks passed`).
- `scripts/test.sh browser`: 114 passed, 0 failed (no UI changes this step).

What is missing: the screens (plan 09 phase 2) are not built, so nothing in
the app calls `PaymentsService` yet. The BOLT11 decoder checks structure,
features and the cheap signature rules; it does not verify the ECDSA
signature itself (nothing is paid from the invoice, and the key comes from
the invoice), and the plan's verify list is met by the other checks.

Questions:
- `orders.paid_at` is set even when the order is already done/cancelled (a
  shopper can pay an invoice from before staff closed the till order); the
  staff pages will show it in phase 2 as "warn staff who cancel a paid order".
- `payments.usd_per_btc` is 0 for the owner's test invoice (no price needed).

To check by hand:
- With real wallets and real money in phase 5's by-hand check list.

## Step 6 — Plan 09, phase 2: Bitcoin screens

Commit: this step's commit on `overnight-build`.

What was built:
- `BitcoinService` stores the address, verified/enabled flags and the change
  time in `app_settings`. `/admin/bitcoin` shows the state; the owner saves
  the address, gets a 1,000-sat test invoice (QR + invoice) and confirms "the
  money arrived" only after `CheckPayment` proves it; that sets verified and
  on. A changed address turns bitcoin off, needs a new test, and shows every
  admin a 7-day banner. Any admin with `bitcoin_emergency` can turn bitcoin
  off at once without a code; only the owner (with a linked authenticator)
  changes the address, starts the test, confirms it or turns bitcoin back on.
  Everything owner-only rides the shared confirm step; changes are logged.
- Shopper receipt (`POST /partials/receipts/detail`) shows "Pay with bitcoin"
  only when bitcoin is on and a price is available, "Paid" when the order is
  paid; `POST /partials/orders/{id}/pay` (own rate limit, order ID is the
  permission) answers `PaymentPending` with dollar and sat amounts, 5-minute
  countdown data, QR, "Open in wallet" and copy, or `PaymentFallback` ("Not
  paid, pay at the till") for any failure. `GET /partials/orders/{id}/payment`
  checks the wallet, answers `PaymentWaiting` (self-replacing, plain `every 3s`
  trigger), `PaymentPaid` (marks the localStorage receipt paid) or
  `PaymentExpired` (hides the invoice, offers a new code, warns not to pay the
  old one). A payment is only shown for the order it belongs to.
- Staff orders show PAID / PAID TWICE badges, the sat total (`orders.paid_sat`
  summed on each paid invoice), a refund warning on paid orders and on cancel.
- Upgrade fixture `plan-09-phase-2.sql`; CLAUDE.md updated; browser responsive
  page list includes `/admin/bitcoin`.

Checks:
- `scripts/test.sh go ./internal/services ./internal/router`: all pass,
  including the new bitcoin service and router tests.
- `scripts/test.sh`: all checks passed; coverage 17.4% all packages.
- `scripts/test.sh race`: race check passed; Slowest: TestKnownDeviceLoginSurvivesGuessFlood 7.7s, TestAdminSessionMutationRoutesHandleBadInput 1.83s, TestBitcoinAddressNeedsConfirmAndAuthenticator 0.96s.
- `scripts/test.sh fuzz`: fuzz checks passed (`== Fuzz checks passed`).
- `scripts/test.sh browser`: 118 passed, 0 failed (adds /admin/bitcoin on four viewports).
- `scripts/test.sh images`: passed alone (image and HTTPS checks passed, NixOS skipped without /dev/kvm); it failed once when run at the same time as fuzz because the port lookup raced, so run it on its own.

What is missing: the browser suite has no bitcoin flow because the real
server binary uses the HTTPS-only wallet client; the shopper flow is covered
by router tests with the fake wallet.

Questions:
- The 5-minute hide uses the invoice's created time; a wallet invoice that
  expires sooner is hidden at its expiry.
- "Pay with bitcoin" appears on the receipt page only for orders (not the
  owner's test).

To check by hand:
- A real wallet at a phone (phase 5 list).

## Review fixes after step 6

Commit: this commit on `overnight-build` (after the reviewer's findings).

What was fixed, each with a test that failed first:
- Expired invoices are checked again: `CheckPayment` keeps asking the wallet
  about unpaid invoices, expired ones included, and marks them (and the order)
  paid when the wallet proves a late payment; `CheckDue` polls `pending` and
  `expired` invoices for 24 hours after creation. (`payments_expired_db_test.go`)
- Per-account code limit: after 5 wrong authenticator or recovery codes in a
  row, code entry is refused with `ErrCodeLocked` for 15 minutes, doubling
  with each further lockout up to 24 hours; a right code clears the count and
  each lockout is written to `activity_log` as `auth.code_lock`. Covers the
  login code step, the confirm step and linking; the pages show a clear
  message. (`codeguard_db_test.go`, `codeguard_test.go`, `codelock_db_test.go`)
- `GET /partials/orders/{id}/payment` only reads the database; the poller asks
  the wallet. 50 requests make no wallet call. (`bitcoin_shop_db_test.go`)
- Confirm-page labels are keyed by the real route patterns (`POST /roles`), and
  a test fails when an owner-only mutation has no friendly label.
  (`confirm_labels_db_test.go`)
- Confirming a test payment accepts only a test invoice created no earlier than
  the current address was saved (`bitcoin_address_at`), so an old paid test
  cannot re-verify an address changed away and back.
  (`bitcoin_reverify_db_test.go`)
- `BitcoinAddress` handles a failed settings read with 500 instead of a nil
  dereference (`bitcoinAddressChange` helper + `bitcoin_dberror_db_test.go`).
- `safehttp` also blocks `64:ff9b::/96`, `64:ff9b:1::/48` and `2002::/16`.
- `/reset-owner` is covered by `ADMIN_ALLOWED_NETWORKS`.
- `TestAdminSessionMutationRoutesHandleBadInput` was split into login/logout,
  password, authenticator and bitcoin sweep tests so each stays well under 2
  seconds. `scripts/image-tests/image.sh` and `https.sh` read host ports after
  the containers are healthy, so `images` can run alongside other checks.
- `.github/workflows/tests.yml` now also runs `browser`, `fuzz` and `images`.

Checks (final state):
- `scripts/test.sh`: all checks passed; coverage 17.7% all packages,
  internal/auth 91.0% (above its 90% minimum). Slowest budgeted test unchanged.
- `scripts/test.sh race`: race check passed; Slowest:
  TestKnownDeviceLoginSurvivesGuessFlood 7.76s,
  TestBitcoinAddressNeedsConfirmAndAuthenticator 0.92s,
  TestResetOwnerThroughRouter 0.83s. The split sweep tests and the login sweep
  (0.51s with a fast login guard) are no longer among the slowest.
- `scripts/test.sh browser`, `fuzz` and `images` run at the same time:
  browser 118 passed, 0 failed; fuzz checks passed; images passed
  (image + HTTPS checks, NixOS skipped without /dev/kvm) alongside the other
  two runs, which used to fail.

## Abandoned invoice check backoff

Commit: this change on `overnight-build`.

What was built:
- `payments.checked_at` (nullable) in `db/schema.sql` and `internal/db/conn.go`
  (`ALTER TABLE payments ADD COLUMN IF NOT EXISTS checked_at TIMESTAMPTZ`).
- `CheckPayment` records the attempt in `checked_at` before asking the wallet.
- `CheckDue(ctx, true)` only picks invoices whose `checked_at` is old enough:
  every 10 minutes until the invoice is an hour old, then once an hour, up to
  24 hours after creation. The 3-second fast pass for the first 5 minutes is
  unchanged. A late proof still marks the invoice and its order paid.
- Tests with the injected clock: one abandoned invoice makes 28 wallet calls
  after its first 5 minutes over 24 hours (20 to 30 allowed), `checked_at` holds
  the last check time, and a proof the wallet first reports at hour 3 marks the
  expired invoice and its order paid (`payments_schedule_db_test.go`).
- `CLAUDE.md` polling description updated.

## Run status

Steps 4, 5 and 6 are Done and committed on `overnight-build` (commits 435b208, abca6a1, 0e06a20). The reviewer's findings after step 6 are fixed in the "Review fixes after step 6" commit above, with `.github/workflows/tests.yml` now running all, race, browser, fuzz and images. Steps 7 (refunds), 8 (refund wallet), 9 (installer, backups, updates) and 10 (CLAUDE.md check) are Not started: this session ran out of context after the review fixes, with every check passing and a clean working tree. Continue them in a fresh task with the same prompt, naming step 7 first.
