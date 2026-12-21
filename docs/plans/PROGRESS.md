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
