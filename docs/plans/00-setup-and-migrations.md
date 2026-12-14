# 00 — Setup and migrations

## Goal

Get the toolchain working on Windows, and make startup migrations create
**every** table the app uses.

## Why

`internal/db/conn.go` runs an inline list of `CREATE TABLE` statements at
startup. That list only creates 8 tables: `items`, `users`, `sessions`,
`cart_items`, `store_maps`, `aisles`, `walls` and `app_settings`.
`db/schema.sql` has 17. Code that already exists queries `recipes`,
`recipe_ingredients` and `aisle_products`, so on any database that wasn't
created by Docker's init script, the admin recipes page and the map's aisle
products fail. Later plans also need `price_history`, `reviews`,
`wishlists`, `wishlist_items`, `receipts` and `receipt_items`.

## Steps

### 1. Toolchain (the user may have done this already)

```powershell
winget install GoLang.Go
go install github.com/a-h/templ/cmd/templ@latest
```

Open a new terminal so `go` and `templ` are on PATH, then check with
`go version` and `templ version`.

Make sure the `templ` version matches the one in `go.mod`
(`github.com/a-h/templ vX.Y.Z`). If they differ, install that exact version
instead: `go install github.com/a-h/templ/cmd/templ@vX.Y.Z`.

### 2. Add the missing tables to the inline migrations

In `internal/db/conn.go`, `runMigrationStatements`, append these statements
to the `statements` slice **after** the existing ones, in this order (later
tables reference earlier ones). Copy each `CREATE TABLE` exactly from
`db/schema.sql`:

1. `price_history`
2. `reviews`
3. `wishlists`
4. `wishlist_items`
5. `receipts`
6. `receipt_items`
7. `aisle_products`
8. `recipes`
9. `recipe_ingredients`

Then append the indexes. Copy the existing `CREATE INDEX IF NOT EXISTS`
lines from the bottom of `db/schema.sql` that aren't already in
`conn.go`, and add these new ones:

```sql
CREATE UNIQUE INDEX IF NOT EXISTS idx_reviews_item_reviewer ON reviews(item_id, reviewer_id);
CREATE INDEX IF NOT EXISTS idx_wishlists_user ON wishlists(user_id);
CREATE INDEX IF NOT EXISTS idx_receipts_user ON receipts(user_id);
CREATE INDEX IF NOT EXISTS idx_aisle_products_item ON aisle_products(item_id);
```

Each statement is its own string in the slice. Don't put several statements
in one string.

### 3. Keep `db/schema.sql` in sync

Add the four new `CREATE INDEX` lines above to the end of `db/schema.sql`.

### 4. Check the inline table definitions match

Compare each table that already exists in `conn.go` with its definition in
`db/schema.sql`. If a column is missing from the `conn.go` version (for
example `items.location_id` or `aisles.label`), add it to the `conn.go`
version so both match. Report any difference you change.

## Verify

1. Run the commands in the README's Verify section.
2. Start the database and the app as described in the README.
3. Check every table exists:
   ```powershell
   docker compose exec db psql -U goshop -d goshop -c "\dt"
   ```
   The list must include all 17 tables from `db/schema.sql`.
4. Stop the app and start it again. It must start cleanly a second time
   (the migrations are idempotent).
5. Open `/admin/recipes`. It must load without an error.
