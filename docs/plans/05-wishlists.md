# 05 — Wishlists

## Goal

Signed-in users can keep named wishlists, add items to them from the item
page, and view and edit them from Account. This replaces the
`/account/wishlists` link, which currently leads to a 404.

The tables `wishlists` and `wishlist_items` already exist after plan 00.

## Steps

### 1. Service

Create `internal/services/wishlists.go` with `WishlistsService`, and register
it as `Wishlists` in `services.go`.

```go
type Wishlist struct {
	ID        uuid.UUID
	UserID    uuid.UUID
	Name      string
	ItemCount int
	CreatedAt time.Time
}

type WishlistDetail struct {
	Wishlist
	Items []models.Item
}

func (s *WishlistsService) ListForUser(ctx context.Context, userID uuid.UUID) ([]Wishlist, error)
func (s *WishlistsService) Get(ctx context.Context, userID, wishlistID uuid.UUID) (*WishlistDetail, error)
func (s *WishlistsService) Create(ctx context.Context, userID uuid.UUID, name string) (*Wishlist, error)
func (s *WishlistsService) Rename(ctx context.Context, userID, wishlistID uuid.UUID, name string) error
func (s *WishlistsService) Delete(ctx context.Context, userID, wishlistID uuid.UUID) error
func (s *WishlistsService) AddItem(ctx context.Context, userID, wishlistID, itemID uuid.UUID) error
func (s *WishlistsService) RemoveItem(ctx context.Context, userID, wishlistID, itemID uuid.UUID) error
```

**Every** method takes `userID` and must only touch lists owned by that
user (README rule 8):

- `Get`, `Rename` and `Delete`: `WHERE id = $1 AND user_id = $2`. If no row
  matches, return `pgx.ErrNoRows`.
- `AddItem` and `RemoveItem`: check ownership in the same statement, for
  example:
  ```sql
  INSERT INTO wishlist_items (wishlist_id, item_id)
  SELECT w.id, $3 FROM wishlists w WHERE w.id = $1 AND w.user_id = $2
  ON CONFLICT (wishlist_id, item_id) DO NOTHING
  ```
  If no list matched (zero rows affected and the list doesn't belong to
  the user), return `pgx.ErrNoRows`. Adding an item that's already on the
  list is not an error.
- `ListForUser` includes `ItemCount` using a `LEFT JOIN` and
  `COUNT(wi.id)`, ordered by `created_at`.
- `Get` loads the items with the same column list as `items.go`, ordered
  by when they were added (`wi.created_at`).

Names: trim with `strings.TrimSpace`. They must be 1–100 characters; if
not, return an error that the handler shows as "Name must be 1–100
characters".

### 2. Pages

Add to `internal/handlers/pages/pages.go`. Each starts with
`auth.RequireUser` (README rule 7):

- `Wishlists`, for `GET /account/wishlists`: the user's lists, each linking
  to its page, showing its name and item count. Below them, a form to
  create a new list (`hx-post="/partials/wishlists"`).
- `Wishlist`, for `GET /account/wishlists/{id}`: the list's name, a rename
  form, its items (image, name linking to `/item/{id}?from=account`, price,
  and a Remove button), and a Delete list button with
  `hx-confirm="Delete this list?"`. Return 404 if `Get` returns
  `pgx.ErrNoRows`. Show an empty state if the list has no items.

Both use `ActiveTab` `"account"`, with page and content components
(README rule 3). Put the templates in `templates/pages/wishlists.templ`.

### 3. Partials

Add to `internal/handlers/partials/partials.go`. Each starts with
`auth.RequireUser`, and returns 404 when the service returns
`pgx.ErrNoRows`:

| Route | Handler | Does | Responds with |
|---|---|---|---|
| `POST /partials/wishlists` | `WishlistCreate` | Create from form field `name`. If form field `item_id` is set, also add that item. | If `item_id` was set, the picker (step 4) with a toast. Otherwise `HX-Redirect` to the new list's page. |
| `PATCH /partials/wishlists/{id}` | `WishlistRename` | Rename from form field `name` | The list's header, with a toast |
| `DELETE /partials/wishlists/{id}` | `WishlistDelete` | Delete | `HX-Redirect: /account/wishlists` |
| `POST /partials/wishlists/{id}/items` | `WishlistAddItem` | Add `item_id` (form field) | The picker, with a toast saying "Added to <list name>" |
| `DELETE /partials/wishlists/{id}/items/{itemID}` | `WishlistRemoveItem` | Remove | Empty body, so the row disappears (`hx-swap="outerHTML"` on the row) |
| `GET /partials/item/{id}/wishlist-picker` | `WishlistPicker` | — | The picker |

Add all of them to the `/partials` group in `router.go`, and the two pages
next to `/account`.

### 4. Add to wishlist from the item page

In `templates/pages/item.templ`, fill the `#item-wishlist` placeholder from
plan 03 with a button:

```templ
<div id="item-wishlist">
	<button class="btn btn-secondary"
		hx-get={ "/partials/item/" + data.Item.ID.String() + "/wishlist-picker" }
		hx-target="#item-wishlist" hx-swap="innerHTML">
		Add to wishlist
	</button>
</div>
```

`WishlistPicker` calls `auth.RequireUser` too, so guests are sent to sign
in. For signed-in users it renders `WishlistPicker(itemID, lists)`:

- One button per list, posting to `/partials/wishlists/{listID}/items`
  with `hx-vals` holding `item_id` and `hx-target="#item-wishlist"`.
- A small form for a new list: a text input `name`, a hidden `item_id`,
  and a Create button posting to `/partials/wishlists`.
- A Cancel button that puts the original "Add to wishlist" button back.
  Make that button a separate component, `WishlistButton(itemID)`, so both
  places render the same markup.

### 5. Account page links

In `templates/pages/account.templ`, the Wishlists link already points to
`/account/wishlists`. Change it to use the HTMX link pattern (README rule
4). Leave the Receipts link for plan 06.

### 6. Styles

Add a `/* Wishlists */` section to `app.css`: list rows, the picker as a
column of full-width buttons, and an empty state. Use the plan 02 variables.

## Verify

1. Run the commands in the README's Verify section.
2. Signed in: on an item page, choose Add to wishlist, create a list named
   "Groceries" in the picker, and check the toast appears. Open
   `/account/wishlists`: "Groceries" shows 1 item.
3. Add the same item again. The count stays 1.
4. Open the list, remove the item, rename the list, and then delete it.
   Each works without a full page reload.
5. Ownership: create a second user in another browser (or a private
   window). Copy a wishlist URL from user 1 and open it as user 2: it must
   return 404. Try
   `DELETE /partials/wishlists/{user1-list-id}` as user 2 (for example from
   devtools with `htmx.ajax('DELETE', '/partials/wishlists/<id>', {})`):
   the list must still exist for user 1.
6. Signed out: Add to wishlist sends you to `/login`, and
   `/account/wishlists` redirects to `/login`.
7. A list name of only spaces, or longer than 100 characters, shows the
   error and isn't saved.
