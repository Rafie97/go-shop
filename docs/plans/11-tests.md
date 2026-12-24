# 11 — Tests that run on our own machine

Status: draft for review. `scripts/test.sh` exists; the phases below are not
built. Run both phases before plan 10, phase 2, so all later work uses them.

## Goal

- Every check runs on the developer's machine, in containers that are thrown
  away. GitHub Actions runs `scripts/test.sh` and `race` on `main` and on pull
  requests. It is free for this public repository, and nothing depends on it.
  When a new command such as `fuzz` or `browser` exists, add it to the
  workflow's list of checks if it finishes within 15 minutes.
- One command runs the everyday checks in about a minute. Slower checks have
  their own commands and run before a release.
- A bug in money, permissions or stock prices fails a test before a person
  finds it.

## Commands

| Command | What it runs | When |
|---|---|---|
| `scripts/test.sh` | Templates, vet, build, Go tests, browser-side unit tests | Every commit |
| `scripts/test.sh go <args>` | `go test` with a throwaway database | While working |
| `scripts/test.sh race` | Go tests with the race detector, in a container | End of every phase |
| `scripts/test.sh browser` (phase 2) | Real pages in headless Chrome, in a container | End of every phase |
| `scripts/test.sh fuzz` (phase 1) | Random input, 30 seconds for each target | End of every phase |
| `scripts/test.sh images` (phase 2) | The Docker images, HTTPS setup and NixOS module | Before a release |

Each command starts its own containers and removes them, even after a failure
or Ctrl+C. Nothing uses the development database.

## Limits

Tests stay small and quick, so two commands can run at once and the everyday
command stays near a minute. `scripts/test.sh` enforces the first three.

- **Time.** Each top-level Go test finishes in 2 seconds, five times that under
  the race detector. A test that must wait longer gets a line in
  `scripts/test-budgets.txt` with its limit and the reason. That list should
  shrink, not grow. Each package times out after 2 minutes, the race run after
  10, and each browser page test after 10 seconds.
- **Machine.** Each command uses at most half the CPUs. The test Postgres gets
  1 GiB of memory and 512 MiB of disk, and the race container 4 GiB.
- **Two runs at once.** Containers have names unique to the run, and only one
  run writes the generated templates at a time. Never use a fixed port or a
  fixed container name.
- **Scope.** A test uses only its own schema from `internal/testdb`, its own
  `t.TempDir()`, and fakes listening on `127.0.0.1:0`. It never reads or
  writes the repository, the development database or the network outside the
  machine, and it never changes global state without undoing it in
  `t.Cleanup`.
- **One thing each.** A test checks one behaviour. Shared setup goes in a
  helper, not in a longer test.

## Rules for every test

1. A bug fix starts with a test that fails. Run it, see it fail, then fix.
2. Test through HTTP where a person would notice the problem, and wrap the
   router in `testhttp.Strict`.
3. Never call a real wallet, price feed or DNS service. Use the fakes in
   `internal/fakes`.
4. Never wait for real time. Pass in a clock, so "5 minutes later" is instant.
5. Anything that changes money, orders or owners gets a test where two requests
   arrive at once, and a test where the server stops halfway.
6. A test that fails now and then is a bug. Fix it or the code; do not retry it.
7. Keep to the limits above. A slow test is a bug, like a test that fails now
   and then.
8. Tests run with cheap password hashing (the `testcost` build tag). Name a test
   that needs the real cost `TestProductionCost…` and give its file
   `//go:build !testcost`.

## Phases

### Phase 1: foundations

1. **Faster databases.** Migrate one template per test run and copy it for each
   test. Run tests in parallel where they do not measure time. The everyday
   command should stay near one minute as tests are added.
2. **Two schemas, one result.** Load `db/schema.sql` into one database and run
   the startup migrations on another. Fail if any table, column, default, check,
   foreign key or index differs. Then run the migrations on the first one and
   check that nothing changes.
3. **Upgrades.** Save the schema and a few sample rows from before plan 10 as a
   fixture, and add one for each release. Every fixture must upgrade without
   losing a row, and upgrading twice must change nothing.
4. **Every route, automatically.** Walk the router and check each route for:
   - the security headers
   - no 5xx for a bad ID, an empty body, a huge body or invalid UTF-8
   - no database change from any GET, judged by comparing the tables
   - a login redirect for staff pages without a session
5. **Hostile text.** Put `<script>` and quote characters in every text field a
   shopper or staff member can fill, then open every page and fail if any of it
   appears unescaped.
6. **Missing areas.** Add tests for the store map, the scan result, item search,
   promos, the account and receipt fragments, wishlists, `/connect`, the JSON
   API and the price history.
7. **Fuzzing.** Use Go's built-in fuzzing for the cart, wishlist and receipt
   JSON, the map save, the review form and the forwarded-address parser. Keep
   every input that ever failed, and replay them in the everyday command.
8. **Price sums.** Check totals with thousands of random carts against a simple
   whole-cent calculation: no negative totals, no lost cents.
9. **Coverage.** Print the covered share for each package. Plans 09 and 10 ask
   for 90% in the payment, refund and permission code.

### Phase 2: real browser and real containers

1. **Browser.** Run the Linux build, Postgres and headless Chrome in containers
   that share one network, so the page is on `localhost` and the camera works.
   Drive Chrome from Node with its built-in WebSocket and no npm packages.
   - Shopper: scan a barcode with a fake camera, search, use the cart, double-tap
     "Place order", open the receipt, use wishlists, and leave a review.
   - Staff: first setup, login, item and recipe forms, each form error shown as
     a message, orders, reviews, users and roles.
   - Every page at 320, 360, 768 and 1280 pixels: nothing wider than the screen
     and no button under 40 pixels tall on phones.
   - No console errors and no blocked scripts on any page.
   - Save a screenshot when a test fails.
2. **Images.** Build `Dockerfile`, start it with Compose, and check that it
   reports healthy, runs as a non-root user, and keeps its data after a restart.
3. **HTTPS.** Start the Caddy setup with Caddy's own test certificates. Check the
   redirect, the `Secure` cookies, and that a forged `X-Forwarded-For` is
   ignored.
4. **NixOS.** Run `nix flake check` and a NixOS virtual machine test that logs in
   through nginx, in a `nixos/nix` container. Skip it with a clear message when
   the machine has no `/dev/kvm`.

### `CLAUDE.md`

Keep the commands and the rules above there, in short form. Remove anything
from "Not verifiable without real hardware" that a container now checks.

## Still checked by hand

Camera scanning on real phones, a real certificate through DuckDNS, two devices
on one store network, and a payment with real bitcoin.
