# 09 — Bitcoin payments and a one-command install

Status: draft for review. Nothing here is built. Run
[plan 10](10-owner-and-permissions.md) phases 1 and 2 first: they add the owner
role, the permissions and the authenticator code this plan uses.

## Goal

Go Shop is open source. Each store installs it on its own server and runs it
alone.

- **Owners bring their own Lightning wallet.** They type its Lightning address,
  such as `mystore@example.com`, into the admin portal. Shoppers pay that
  wallet directly.
- **The shop can never spend from the owner's main wallet.** It knows only that
  wallet's address.
- **Refunds come from a second, small wallet** that the owner also brings. A
  break-in can cost only what that wallet holds.
- **Installing takes one command and one question.**

Paying at the till stays available on every order.

## How a payment works

1. The shopper places an order and taps "Pay with bitcoin".
2. The server converts the total to sats and asks the owner's wallet service
   for an invoice for exactly that amount.
3. The phone shows an "Open in wallet" button, a copy button and a QR code.
   The button comes first because a shopper cannot scan their own screen.
4. The shopper approves the payment in their own wallet.
5. The server asks the wallet service for proof of payment, then marks the
   order Paid. It never takes the phone's word for it.

**The proof.** Every Lightning invoice contains the SHA-256 hash of a secret,
and the payer's side learns the secret only by paying. The server marks an
order paid only after it receives a secret that matches the invoice's hash.

**What the store needs.** The server and the shopper's phone both need the
internet, because Lightning cannot settle a payment without it. If the internet
or the wallet service is down, the shopper pays at the till.

**What it costs.** Go Shop adds no fee. The shopper pays a small routing fee.
The owner pays whatever their wallet charges, which is often nothing to
receive.

## Which wallets work

The wallet must give the owner a Lightning address and support LUD-21, the
standard for checking that an invoice was paid.

| Reported to work | Reported not to work |
|---|---|
| Alby, Blink, Blitz, Breez, Cake Wallet, Coinos, Lexe, Minibits, Speed | Wallet of Satoshi, Strike, Cash App, Phoenix, ZBD, Primal |

ZEUS Pay is reported to confirm payments without the secret, so the shop would
refuse it. These reports come from other projects, not from our own tests. The
admin portal tests each wallet before turning bitcoin on, so the list is only a
guide.

Owners choose a wallet and take responsibility for it. The guide should say
that a hosted wallet's company holds the money, and that the owner must be able
to recover the wallet. Go Shop cannot return money from a lost one.

## Setting the address

- **First time.** The owner opens Admin > Bitcoin, types the address, and
  confirms with their password and a code from their authenticator app.
- **Testing.** The page shows an invoice for 1,000 sats. The owner pays it from
  another wallet. The shop checks the proof, and the owner confirms that the
  money arrived. Only then does "Pay with bitcoin" appear to shoppers.
- **Locked.** After the test, the address cannot be changed with a password
  alone.
- **Changing it.** The owner confirms with their password and an authenticator
  code, and the new address must pass the same test. Every admin sees a banner
  for 7 days.
- **Turning bitcoin off.** Any admin can do this at once, without a code. If
  the owner loses the wallet, they do this first. Only the owner can turn it on
  again.

The old wallet does not approve changes. The shop cannot send money, so it has
no reliable way to ask that wallet a question. The owner's authenticator takes
its place.

**Limit of this protection.** Someone who takes over the server can show
shoppers their own invoices without changing the address. The owner's guide
must say to keep the server locked up and updated.

## Refunds

The owner connects a second wallet, the **refund wallet**, which works like petty
cash. The owner puts in a small amount, such as $100, and tops it up as needed.
The shop pays refunds from it when a staff member with permission clicks "Pay
refund".

- Staff never hold the wallet or see its connection, so they cannot get around
  the limits in the app.
- The shop must be allowed to spend from this wallet, so someone who breaks into
  the shop could take what is in it, and no more. That is why it is separate
  from the main wallet and stays small.
- The owner can skip it. Refunds are then paid in cash or by the owner.

1. Staff open the paid order, click "Refund", and enter the dollar amount: all
   of it, or part for a single returned item.
2. The shopper's receipt asks where to send the money. They paste a Lightning
   address, or an invoice for the amount shown. Only a phone with that receipt
   can answer.
3. The staff member checks the amount and clicks "Pay refund". The shop pays
   from the refund wallet.
4. The shop records the refund, and the shopper's receipt shows it.

**Rules**

- The store pays the network fee, so the shopper receives the full amount.
- Refunds are worth the same **dollars** as the purchase, converted at the
  price on the day of the refund. The payment screen says this before the
  shopper pays.
- Refunds for an order can never add up to more than the shopper paid. An order
  paid twice can be refunded for the second payment.
- The owner sets three limits: per refund (default $50), per person per day
  (default $100) and for the whole shop per day (default $200). "Refund above
  the limits" is its own permission, which admins have by default. It lifts the
  first two limits, never the third.
- When a refund is above a limit, or the refund wallet is empty, offline or not
  connected, the page offers "Copy for the owner". Staff text the invoice to the
  owner, who can pay it from their main wallet, from anywhere.
- Admin > Bitcoin shows the refund wallet's balance, recent refunds by staff
  member, and a warning when the balance is low.
- Cash refunds from the till count toward the same limits.
- If the shopper has no receipt or no suitable wallet, staff refund them
  another way, such as cash, and click "Refunded another way".

**Proof.** When the shop pays, the refund wallet returns the secret, and the shop
checks it. When the owner pays, the shop checks the shopper's wallet if it
supports LUD-21. Otherwise staff click "The owner paid it", and the order shows
their name.

## Installing

```bash
git clone https://github.com/Rafie97/go-shop.git
cd go-shop
./install.sh
```

The installer asks one question, the web address: a free DuckDNS name and its
token, or a domain the owner already has. Phones need HTTPS to use the camera,
and a trusted certificate needs a real name.

Then it does the rest:

1. Checks for Linux, Docker and free ports, and offers to install Docker.
2. Finds the server's LAN address and points the DuckDNS name at it.
3. Generates the database password and stores it in a file only the services
   that need it can read.
4. Starts everything and waits until each service reports healthy.
5. Prints a setup link with the one-time code already filled in. Opening it
   leaves one form: the owner's name, username and password.

Running it again must be safe. It keeps every password and the database.
`./install.sh update` fetches a new version and restarts.

## Facts this plan relies on

Checked on 2026-12-19:

- LUD-21 adds a `verify` URL to the answer that carries the invoice. That URL
  returns `settled`, the invoice and, once paid, the secret (`preimage`).
- With a Lightning address, the wallet service chooses how long an invoice
  lasts. The shop cannot shorten or cancel it.
- DuckDNS is free, can point a name at a private LAN address and supports the
  TXT records DNS-01 needs. Caddy has a `duckdns` module.

Still unknown, and settled in the phase that needs it: which wallets pass our
own test, how often each one lets us check an invoice, and the current price
feed addresses.

## Phases

Run each phase as its own Cline task and commit it separately. Follow
`CLAUDE.md`.

### Phase 1: invoices and payments

1. Add a `payments` table to `internal/db/conn.go` and `db/schema.sql`: `id`,
   `order_id` (empty for the owner's test), `address`, `payment_hash` UNIQUE,
   `invoice`, `verify_url`, `amount_sat`, `usd_per_btc`, `status` (`pending`,
   `paid`, `expired`), `expires_at`, `paid_at`, `created_at`. Add `paid_at` and
   `overpaid` to `orders`. Paid is separate from the open, done and cancelled
   status staff already use.
2. Add `internal/lightning`:
   - Turn an address into its LNURL-pay request, check the minimum and maximum
     amounts, and fetch an invoice.
   - Decode the invoice's amount, payment hash and expiry. Test the decoder
     against the examples in the BOLT11 spec. Refuse an invoice whose amount is
     not exactly what we asked for.
   - Check the `verify` URL. Report "paid" only if SHA-256 of the returned
     secret equals the invoice's payment hash. Ignore `settled: true` without
     a matching secret.
   - Treat every reply as hostile. Allow only HTTPS and public IP addresses,
     check the address again after each redirect, and limit time to 5 seconds
     and size to 64 KiB.
3. Add `internal/price`. Fetch USD per BTC from two public sources, cache it
   for 60 seconds, and round the sat amount up. Refuse to quote if the sources
   differ by more than 2% or the newest price is over 10 minutes old.
4. Add `PaymentsService`:
   - Reuse an order's invoice while it is under 5 minutes old.
   - Allow 5 invoices per order and 200 unpaid invoices under 5 minutes old for
     the shop.
   - Refuse orders that are paid, closed or over 24 hours old.
   - Mark the payment and the order paid in one transaction, so repeated
     checks count a payment once.
5. Check new invoices every 3 seconds in the background for 5 minutes, then
   once a minute until they expire, for 24 hours at most. A payment must be
   recorded even if the shopper closes the page, the server restarts or the
   owner changes the address.

### Phase 2: the screens

After this phase an owner can take bitcoin.

1. Add `/admin/bitcoin` behind the owner-only bitcoin permission, with the flow
   in "Setting the address". Store the address in `app_settings`.
2. Use plan 10's "confirm it's you" step for every change, and its activity log
   to record who made it.
3. Add `POST /partials/orders/{id}/pay` and `GET /partials/orders/{id}/payment`.
   The random order ID is the permission to pay it. Give the POST its own rate
   limit, like checkout.
4. On the receipt page, show "Pay with bitcoin" only when the address has
   passed its test and a price is available. Otherwise show today's "Not paid,
   pay at the till".
5. Show the dollar and sat amounts, a 5-minute countdown, the three ways to
   pay, and a status that HTMX refreshes every 3 seconds. Use a plain
   `every 3s` trigger, because the CSP blocks HTMX filter expressions.
6. After 5 minutes, hide the invoice and offer "Get a new code". Tell the
   shopper not to pay the old one, because it may still work.
7. When the order is paid, show "Paid" and update the receipt in localStorage.
8. On the staff pages, show a Paid badge and the sat amount. If an order is
   paid twice, set `overpaid` and show both payments. Warn staff who cancel a
   paid order that the shopper is owed a refund.

### Phase 3: refunds in cash or by the owner

1. Add a `refunds` table: `id`, `order_id`, `usd_cents`, `amount_sat`,
   `usd_per_btc`, `destination`, `invoice`, `payment_hash`, `verify_url`,
   `status` (`waiting`, `ready`, `paid`, `other`, `cancelled`), `proved`,
   `created_by`, `closed_by`, `expires_at`, `created_at`, `closed_at`.
2. Allow one open refund per order. Check the total refunded inside a
   transaction that locks the order, so two staff cannot refund it twice.
3. Fix the sat amount for 30 minutes. After that, staff click "Update amount".
   Never replace an invoice that may have been paid: if its proof is missing,
   tell staff to ask the owner to check their wallet first.
4. Accept the shopper's address or invoice only while staff have a refund open
   for that order, and give the route its own rate limit. A stranger chooses
   this address, so the URL rules in phase 1 matter most here.
5. Refuse a pasted invoice unless its amount is exact and it lasts at least
   10 more minutes.
6. Store the limits in `app_settings`, editable by the owner only. Check them on
   the server when the refund is created, and count open refunds toward the
   daily limits.
7. Show staff "Copy for the owner" with a QR code, the proof status, "The owner
   paid it", "Refunded another way" and "Cancel refund". Show the shopper each
   step on the receipt. Phase 4 adds "Pay refund".
8. Show an "Owed a refund" list on the Orders page: refunds not finished, orders
   paid twice, and paid orders that were cancelled.

### Phase 4: the refund wallet

1. Raise Go to 1.25 and vendor `fiatjaf.com/nostr` for Nostr Wallet Connect
   (NWC). Use its signing, relay and NIP-44 code, and do not write our own. Run
   the full test suite after the Go change, before adding anything else.
2. Add "Connect refund wallet" to Admin > Bitcoin, for the owner only, with the
   same confirmation that changes the main address. Never show a saved
   connection again or write it to a log. Any admin can disconnect it at once.
3. Protect the main wallet. Tell the owner to use a separate wallet, never a
   second connection to the main one. Refuse a connection that cannot report
   its balance, or whose balance is over a cap the owner sets (default $200).
   Check the balance before every refund, and stop and warn the admins if it is
   over the cap.
4. Pay only an invoice that belongs to an open refund, and check the permission
   and all three limits again at that moment.
5. Record a payment before sending it. After a timeout or a crash, look the
   payment up, and never pay again or make a new invoice while the result is
   unknown.
6. Show the balance and warn when it is low.

### Phase 5: the installer

1. Write `install.sh` as described in "Installing". Reuse
   `docker-compose.yml` and `docker-compose.tls.yml`.
2. Build Caddy with the DuckDNS and Cloudflare modules, so neither choice needs
   an edited file.
3. Add a small job that points the DuckDNS name at the server again if its LAN
   address changes. Test for routers that block public names with private
   addresses, and print the fix if one does.
4. Put the setup code in the link after `#`, so it never reaches a log. Fill
   the form from it in `static/js`.
5. Build plan 10's phase 3 here: the helper, nightly backups, updates from the
   admin app and `./install.sh reset-owner`.
6. NixOS: add a `duckdns` option and the same `reset-owner` command.
7. Add `scripts/release.sh`, which the maintainer runs on their own machine. It
   stops unless the branch is `main`, nothing is uncommitted, and every command
   in plan 11 passes. Then it builds the app and Caddy images for amd64 and
   arm64, uploads them with the maintainer's own login, and records their
   digests in a release file. The installer downloads images by digest, or
   builds from source if it cannot.
8. Add `scripts/test.sh install` with the installer tests in "Verify".

### Documents, in every phase

Update `CLAUDE.md`, `README.md` and `docs/DEPLOYMENT.md` in the same commit.
In `CLAUDE.md`, say only what the code now does:

- **Phase 1:** the `payments` table, the proof rule (no matching secret, no
  Paid), the limits, and the rules for calling outside URLs. Every later feature
  that calls an outside URL must use the same checked client.
- **Phase 2:** how the address is set, tested and changed. Replace "The app
  takes no payment" and "Not paid, pay at the till" in the Orders section.
- **Phase 3:** the refund steps, limits and proof.
- **Phase 4:** the refund wallet, its balance cap and the rule never to pay again
  while a result is unknown. Change the Go version.
- **Phase 5:** the install, update and recovery commands.
- Remove the matching *planned* marks from "What Go Shop is".

By the end of phase 5, the README opens with the three install commands. Add an
owner's guide in plain words, with pictures: install, choose a wallet, set the
address, connect a refund wallet, take a payment, refund a shopper, change the
address, update, and restore on a new server.

## Verify

Run `scripts/test.sh` while working, and `race`, `browser` and `fuzz` at the end
of every phase. Follow the rules in [plan 11](11-tests.md). Everything runs on
the developer's machine with fakes, never with real money. Reach 90% coverage
in the payment and refund code.

**The fakes.** Phase 1 adds a fake wallet service and a fake price feed to
`internal/fakes`. Phase 4 adds a fake NWC relay and wallet. Each can be told to
be slow, go down, send bad data, send the wrong amount, lie about being paid,
and answer twice.

**Phase 1: invoices and payments**

- Paying twice, checking repeatedly and restarting each record a payment once.
- Only a secret that matches the invoice marks an order paid. Try no secret, a
  wrong one, one from another order, and `settled: true` alone.
- An invoice is refused if its amount, network or expiry is wrong.
- The invoice decoder passes every example in the BOLT11 spec, valid and
  invalid, and survives fuzzing.
- A payment still counts if it arrives after the shopper leaves, after 5
  minutes, after a restart, or after the address changes.
- Dollars convert to sats correctly at extreme prices, always rounded up.
- No quote is given when a price source is down, old, zero, negative, not a
  number, or 2% away from the other.
- The wallet client refuses private, loopback, link-local and IPv6-mapped
  addresses, including when a name resolves to a public address first and a
  private one second, and after a redirect.
- It gives up on slow and oversized replies.
- The limits of 5 invoices per order and 200 per shop hold under 50 requests at
  once.

**Phase 2: the screens**

- A shopper, a manager, an admin, and an owner without an authenticator code
  cannot change a tested address.
- "Pay with bitcoin" is hidden until the test payment passes, and when the
  wallet, the price or bitcoin itself is off.
- One shopper cannot see or pay for another's order by guessing its ID.
- In the browser: pay, watch the page change to "Paid", and see it on the
  receipt after a reload. Let the countdown end and get a new code. Close the
  page, pay, and reopen it.
- A wallet or price failure at any step shows "pay at the till", never an error
  page.

**Phase 3: refunds**

- Two staff acting at once cannot refund more than was paid. Try it with many
  small refunds and with one large one.
- Nobody can pass a limit that applies to them, by opening several refunds at
  once, changing the request, or working across midnight.
- A shopper cannot name an address before staff open a refund, after it closes,
  or for someone else's order.
- An invoice that has the wrong amount or is about to expire is refused.
- Refunding dollars works when the bitcoin price has doubled or halved.

**Phase 4: the refund wallet**

- A refund is sent once. Stop the server before sending, during sending, and
  after sending but before saving, then restart it.
- A lost reply, a late reply and a repeated reply never cause a second payment.
- A forged reply, one with the wrong signature, and one for another request are
  ignored.
- A wallet over the balance cap is refused at setup and before each refund.
- The connection never appears in a page, a log, an error or the activity log.
- Permission removed between opening and paying a refund stops the payment.

**Phase 5: the installer**

Run these inside throwaway Debian and Ubuntu containers that have their own
Docker:

- Installing from nothing ends with a working setup link.
- Installing again keeps every password, order and setting.
- Stopping the installer after each step, then running it again, finishes the
  job.
- Missing Docker, a used port, no internet, a wrong DuckDNS token and a full disk
  each give a message that says what to do.
- An update that does not report healthy returns to the old version with its
  data.
- A backup restores onto a second, empty server with every order and login.
- Secret files can be read only by the service that needs them, and no secret
  appears in the installer's output or the logs.

**By hand, with the owner present** and a few dollars of real bitcoin: install
from nothing, set an address, connect a refund wallet, pay an order from a
phone, refund part of it, and change the address with an authenticator code.
Test at least three wallets from the list, and correct the list.

## Not included

A wallet inside Go Shop, refunds that no staff member approves, converting
bitcoin to dollars, other coins, and main wallets without LUD-21. Once phase 4
adds NWC, it could also accept those.

## Decisions for the maintainer

1. **License.** The repo is public but has no `LICENSE` file, so nobody else
   has clear permission to use, change or share the code. Choose one before
   inviting people to install it. MIT is short and lets anyone do nearly
   anything. AGPL makes people who change the code and offer it over a network
   share their changes. Both disclaim any warranty.
2. **Published images.** The maintainer builds and uploads images with
   `scripts/release.sh`, with no paid build service. The alternative is building
   on each store's server, which is slower and needs more memory.
