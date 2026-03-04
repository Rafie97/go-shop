-- name: GetAllItems :many
SELECT * FROM items ORDER BY name;

-- name: GetItemByID :one
SELECT * FROM items WHERE id = $1;

-- name: GetItemByBarcode :one
SELECT * FROM items WHERE barcode = $1;

-- name: GetPromoItems :many
SELECT * FROM items WHERE promo = TRUE ORDER BY name;

-- name: GetLowStockItems :many
SELECT * FROM items WHERE stock < 10 ORDER BY stock ASC;

-- name: SearchItems :many
SELECT * FROM items
WHERE name ILIKE '%' || $1 || '%'
   OR barcode ILIKE '%' || $1 || '%'
   OR category ILIKE '%' || $1 || '%'
ORDER BY name;

-- name: CreateItem :one
INSERT INTO items (barcode, name, category, image_link, price, promo, stock)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: UpdateItem :one
UPDATE items SET
    barcode = COALESCE($2, barcode),
    name = COALESCE($3, name),
    category = COALESCE($4, category),
    image_link = COALESCE($5, image_link),
    price = COALESCE($6, price),
    promo = COALESCE($7, promo),
    stock = COALESCE($8, stock),
    updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: DeleteItem :exec
DELETE FROM items WHERE id = $1;

-- name: SetItemPromo :one
UPDATE items SET promo = $2, updated_at = NOW() WHERE id = $1 RETURNING *;

-- name: CountItems :one
SELECT COUNT(*) FROM items;

-- name: CountPromoItems :one
SELECT COUNT(*) FROM items WHERE promo = TRUE;

-- name: CountLowStockItems :one
SELECT COUNT(*) FROM items WHERE stock < 10;

-- name: GetPriceHistory :many
SELECT * FROM price_history WHERE item_id = $1 ORDER BY recorded_at DESC LIMIT 40;

-- name: AddPriceHistory :exec
INSERT INTO price_history (item_id, price) VALUES ($1, $2);

-- name: GetItemReviews :many
SELECT * FROM reviews WHERE item_id = $1 ORDER BY created_at DESC;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = $1;

-- name: GetUserByUsername :one
SELECT * FROM users WHERE username = $1;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = $1;

-- name: GetAllUsers :many
SELECT id, username, email, name, role, created_at FROM users ORDER BY created_at DESC;

-- name: CreateUser :one
INSERT INTO users (username, email, password_hash, name, role)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: UpdateUserRole :one
UPDATE users SET role = $2, updated_at = NOW() WHERE id = $1 RETURNING *;

-- name: CountUsers :one
SELECT COUNT(*) FROM users;

-- name: CreateSession :one
INSERT INTO sessions (user_id, token, expires_at)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetSessionByToken :one
SELECT s.*, u.username, u.email, u.name, u.role
FROM sessions s
JOIN users u ON s.user_id = u.id
WHERE s.token = $1 AND s.expires_at > NOW();

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token = $1;

-- name: DeleteExpiredSessions :exec
DELETE FROM sessions WHERE expires_at < NOW();

-- name: GetCartItems :many
SELECT ci.*, i.name, i.price, i.image_link, i.promo
FROM cart_items ci
JOIN items i ON ci.item_id = i.id
WHERE ci.user_id = $1
ORDER BY ci.created_at DESC;

-- name: AddToCart :one
INSERT INTO cart_items (user_id, item_id, quantity)
VALUES ($1, $2, $3)
ON CONFLICT (user_id, item_id)
DO UPDATE SET quantity = cart_items.quantity + EXCLUDED.quantity
RETURNING *;

-- name: UpdateCartItemQuantity :one
UPDATE cart_items SET quantity = $3 WHERE user_id = $1 AND item_id = $2 RETURNING *;

-- name: RemoveFromCart :exec
DELETE FROM cart_items WHERE user_id = $1 AND item_id = $2;

-- name: ClearCart :exec
DELETE FROM cart_items WHERE user_id = $1;

-- name: GetStoreMap :one
SELECT * FROM store_maps WHERE store_id = $1;

-- name: GetOrCreateStoreMap :one
INSERT INTO store_maps (store_id, map_width, map_height)
VALUES ($1, $2, $3)
ON CONFLICT (store_id) DO UPDATE SET
    map_width = EXCLUDED.map_width,
    map_height = EXCLUDED.map_height,
    updated_at = NOW()
RETURNING *;

-- name: GetAisles :many
SELECT * FROM aisles WHERE store_map_id = $1;

-- name: GetWalls :many
SELECT * FROM walls WHERE store_map_id = $1;

-- name: ClearAisles :exec
DELETE FROM aisles WHERE store_map_id = $1;

-- name: ClearWalls :exec
DELETE FROM walls WHERE store_map_id = $1;

-- name: CreateAisle :one
INSERT INTO aisles (store_map_id, coordinate_x, coordinate_y, label)
VALUES ($1, $2, $3, $4)
RETURNING *;

-- name: CreateWall :one
INSERT INTO walls (store_map_id, coordinate_x, coordinate_y)
VALUES ($1, $2, $3)
RETURNING *;

-- name: GetAisleProducts :many
SELECT i.* FROM items i
JOIN aisle_products ap ON i.id = ap.item_id
JOIN aisles a ON ap.aisle_id = a.id
WHERE a.coordinate_x = $1 AND a.coordinate_y = $2 AND a.store_map_id = $3;

-- name: GetRecipes :many
SELECT i.*, r.feeds FROM items i
JOIN recipes r ON i.id = r.item_id
WHERE i.is_recipe = TRUE;

-- name: GetRecipeIngredients :many
SELECT i.*, ri.quantity FROM items i
JOIN recipe_ingredients ri ON i.id = ri.ingredient_item_id
WHERE ri.recipe_id = $1;

-- name: GetAppSetting :one
SELECT value FROM app_settings WHERE key = $1;

-- name: SetAppSetting :exec
INSERT INTO app_settings (key, value)
VALUES ($1, $2)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW();

-- name: IsSetupComplete :one
SELECT EXISTS(SELECT 1 FROM users WHERE role = 'admin') AS setup_complete;
