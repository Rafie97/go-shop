# 10 — Owner account and staff permissions

Status: draft for review. Nothing here is built. Run this before plan 09, which
depends on it.

## Goal

- The owner runs the store from the admin app and rarely needs the server.
- Each staff member can do their job and nothing more.
- A stolen password alone cannot redirect sales, change permissions or copy the
  database. The most it can spend is the shop's daily refund limit.

## Today

There are two staff roles. Admins and managers can both edit items, prices,
promos, the map, recipes, orders and reviews. Only admins manage users. Any
admin can create another admin, so there is no single person in charge.

## Roles

A store has exactly **one owner**, and everyone else is below them. The other
roles are lists of permissions that the owner controls. Go Shop starts with
three:

| Permission | Cashier | Manager | Admin |
|---|---|---|---|
| See, finish and cancel orders | Yes | Yes | Yes |
| Refund within the limits | | Yes | Yes |
| Refund above the limits | | | Yes |
| Edit items, prices, promos, recipes and the map | | Yes | Yes |
| Moderate reviews | | Yes | Yes |
| Manage staff below them | | | Yes |
| Turn bitcoin off in an emergency | | | Yes |
| See the activity log | | | Yes |

The owner can tick or clear any of these for any role, rename or delete a role,
and create new ones, such as "Stocker" with only the items permission. To change
what one person can do, the owner moves them to another role or makes a new one.

**Owner only.** These never appear as checkboxes, so they cannot be given away:

- creating, changing or deleting roles and their permissions
- setting the bitcoin address, the refund wallet and the refund limits
- backing up and updating the server
- transferring ownership

**Who can manage whom.** Someone with "Manage staff" can create, reset, disable or
move only people whose role has fewer permissions than their own, and can give
them only such roles. So an admin cannot create another admin, and nobody can
raise themselves.

**Deleting a role** is refused while anyone holds it.

**Transferring ownership.** The owner picks a staff member and confirms. That
person becomes the owner and the old owner becomes an admin, in one step, so
there is never a moment with two owners or none. This covers selling the store.

## The owner's second step

The owner links an authenticator app, such as Google Authenticator or Aegis, by
scanning a QR code. These actions then need the owner's password **and** a
6-digit code, even when already logged in:

- setting or changing the bitcoin address or the refund wallet
- raising a refund limit
- changing a role's permissions, and transferring ownership
- downloading a backup

Logging in from a new device also needs a code. The owner must link the app
before turning on bitcoin. Other staff may link one too.

Linking the app shows 8 one-time recovery codes to print, for a lost phone. An
owner who loses those too, or forgets the password, runs
`./install.sh reset-owner` on the server. It prints a one-time link to set a new
password and link a new app. Nobody else can reset the owner, so the owner's
guide must explain both.

## What the admin app manages

| In the admin app | Still on the server |
|---|---|
| Staff, roles and permissions | Installing |
| Bitcoin address, test payment, on and off switch | Restoring a backup on a new server |
| Refund limits and refund wallet | Recovering a lost owner login |
| Activity log | |
| Backups, updates and server health | |

**Updates and backups.** The app must not control Docker, because that is the
same as full control of the server, and strangers use the app. A small helper
program on the server does the work. The app leaves a request in the database,
and the helper accepts only "back up" and "update to the latest release", with
no options. It reports the result back to the page.

## Why not authentik

authentik manages logins for many apps and many people. A store has one app and
a few staff. authentik would add at least two more services to install, update
and back up, and its own documents ask for 2 CPU cores and 2 GB of memory. If it
stopped, nobody could log in. It also would not decide who may refund $50: the
shop must check that itself either way.

A chain that already has a login system may want to connect it. That could be
added later with OpenID Connect, without changing the permissions here.

## Phases

### Phase 1: permissions and the owner

1. Add a `roles` table (`id`, `name` UNIQUE, `permissions`) to `db/schema.sql`
   and `internal/db/conn.go`, seeded once with the three roles above. Add
   `users.role_id` and `users.is_owner`, with a unique index that allows only
   one owner. Move existing staff to the matching role, then stop using
   `users.role`. Old `user` accounts get no permissions.
2. Define the permissions as constants in `internal/auth`. Ignore any stored
   permission that is not on the list. Keep owner-only actions in code as a
   check of `is_owner`, so no role can grant them.
3. Replace `RequireAdmin` and `RequireAdminRole` with
   `RequirePermission(name)` and `RequireOwner`. Give every admin route exactly
   one of them, except login, logout and changing your own password. A test must
   fail if a route has none.
4. `/setup` creates an owner. On an existing store, the oldest enabled admin
   becomes the owner, and the server log says so.
5. Add a Roles page for the owner with the checkboxes, and the transfer step.
   The owner cannot be disabled, demoted or deleted. Enforce "Who can manage
   whom" in the service, inside the transaction that makes the change.
6. Hide links and buttons a person cannot use, and still check every request on
   the server. A permission change takes effect on the next request.
7. Add an `activity_log` table and page: who, what, when, and the old and new
   value. Log role, permission, staff, price, refund and bitcoin changes. Never
   log secrets. The app has no way to edit or delete entries.

### Phase 2: the authenticator

1. Implement time-based codes (RFC 6238) with the Go standard library, and test
   them against the RFC's examples. Show the QR code with the library
   `/connect` already uses.
2. Store only hashes of the recovery codes, and accept each once. Accept each
   authenticator code once too, allow one step of clock drift, and slow down
   wrong codes the way login does.
3. Encrypt the stored secret with a key derived through `internal/keys`. A
   copied database alone contains that key's source, so treat backups as secret
   and say so on the download page.
4. Add one shared "confirm it's you" step and use it for every action listed
   above. It covers one action, not the whole session.
5. Add the `reset-owner` command.

### Phase 3: server controls

Build this with the installer (plan 09, phase 5).

1. Add the helper, its request table and a Server page: version, available
   update, disk space, certificate expiry and last backup.
2. Back up every night, keep 14 days, and let the owner download one. Back up
   before each update, and go back to the old version if the new one does not
   report healthy.
3. NixOS stores update through their flake, so hide the update button there.

### `CLAUDE.md`, in every phase

Update it in the same commit, and say only what the code now does:

- **Phase 1:** replace the role descriptions with the permission list, the
  three starting roles, the owner-only actions and "Who can manage whom". Add a
  rule that every new admin route names one permission, and that new
  permissions start switched off for existing roles. Remove the `users.role`
  entry from "Known gaps".
- **Phase 2:** list the actions that need a code. Add a rule that any new
  action touching money, permissions or backups uses the "confirm it's you"
  step.
- **Phase 3:** describe the helper, the two requests it accepts, and the rule
  that the app never controls Docker.
- Remove the matching *planned* marks from "What Go Shop is".

## Verify

Run `scripts/test.sh` while working, and `race`, `browser` and `fuzz` at the end
of every phase. Follow the rules in [plan 11](11-tests.md). Reach 90% coverage
in the permission and authenticator code.

**Phase 1: permissions** (done)

- Every role is refused every route outside its permissions, including when the
  request is made by hand.
- Nobody but the owner can create, edit or delete a role, whatever their
  permissions.
- Nobody can create, edit or promote someone to a role equal to or above their
  own, including a custom role.
- No stored permission grants an owner-only action.
- The database refuses a second owner, and two transfers at once leave one.
- The owner cannot be disabled, demoted or removed.
- Upgrading a store with several admins leaves exactly one owner and locks
  nobody out.

**Phase 2: the authenticator**

- The codes match every example in RFC 6238.
- A sensitive action fails with only a password, only a code, an old code, a
  future code and a code already used.
- Two requests with the same code at once: one passes.
- A code for one action cannot confirm a different one.
- Walk every owner-only route that the plan lists as sensitive, and fail if one
  accepts a request without a confirmation. A new sensitive route must not be
  able to skip this.
- Guessing codes gets slower and cannot lock out the owner on a known device.
- A recovery code works once. Making new ones cancels the old ones.
- `reset-owner` links work once, expire, and end every old session.
- Neither the stored secret nor any code appears in a page, a log or the
  activity log. The secret's QR code shows only while linking.
- In the browser: link the app, log in from a second device, and change a role
  with a code.

**Phase 3: server controls**

- The helper refuses anything other than its two requests, including extra
  fields, odd text and a request written straight into the database by the app.
- Two clicks on "Update" run one update.
- A backup that fails or fills the disk is reported, and older ones are kept.
- Only the 14 newest nightly backups remain.
- The app's container cannot reach Docker or the backup files.
- The helper's failure never stops the shop.
