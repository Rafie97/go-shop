-- Items table
CREATE TABLE IF NOT EXISTS items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    barcode VARCHAR(255) UNIQUE,
    name VARCHAR(255) NOT NULL,
    category VARCHAR(255),
    image_link TEXT,
    price DECIMAL(10, 2) NOT NULL DEFAULT 0,
    promo BOOLEAN NOT NULL DEFAULT FALSE,
    stock INTEGER NOT NULL DEFAULT 0,
    location_id UUID,
    is_recipe BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Price history for tracking changes
CREATE TABLE IF NOT EXISTS price_history (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    price DECIMAL(10, 2) NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Reviews for items
CREATE TABLE IF NOT EXISTS reviews (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    reviewer_id UUID,
    reviewer_name VARCHAR(255),
    review_text TEXT,
    rating INTEGER CHECK (rating >= 1 AND rating <= 5),
    approved BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Users table
CREATE TABLE IF NOT EXISTS users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email VARCHAR(255) UNIQUE,
    username VARCHAR(255) UNIQUE NOT NULL,
    password_hash VARCHAR(255) NOT NULL,
    name VARCHAR(255),
    role VARCHAR(50) NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin', 'manager')),
    disabled BOOLEAN NOT NULL DEFAULT FALSE,
    device_epoch INTEGER NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Sessions for authentication
CREATE TABLE IF NOT EXISTS sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token VARCHAR(255) UNIQUE NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Cart items
CREATE TABLE IF NOT EXISTS cart_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    quantity INTEGER NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(user_id, item_id)
);

-- Wishlists
CREATE TABLE IF NOT EXISTS wishlists (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name VARCHAR(255) NOT NULL DEFAULT 'My Wishlist',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Wishlist items
CREATE TABLE IF NOT EXISTS wishlist_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    wishlist_id UUID NOT NULL REFERENCES wishlists(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(wishlist_id, item_id)
);

-- Receipts
CREATE TABLE IF NOT EXISTS receipts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    amount DECIMAL(10, 2) NOT NULL,
    paid_full_amount BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Receipt items
CREATE TABLE IF NOT EXISTS receipt_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    receipt_id UUID NOT NULL REFERENCES receipts(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    quantity INTEGER NOT NULL DEFAULT 1,
    price_at_purchase DECIMAL(10, 2) NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Store maps
CREATE TABLE IF NOT EXISTS store_maps (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    store_id VARCHAR(255) UNIQUE NOT NULL DEFAULT 'main',
    map_width INTEGER NOT NULL DEFAULT 10,
    map_height INTEGER NOT NULL DEFAULT 10,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Aisles on the map
CREATE TABLE IF NOT EXISTS aisles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    store_map_id UUID NOT NULL REFERENCES store_maps(id) ON DELETE CASCADE,
    coordinate_x INTEGER NOT NULL,
    coordinate_y INTEGER NOT NULL,
    label VARCHAR(50),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(store_map_id, coordinate_x, coordinate_y)
);

-- Products in aisles
CREATE TABLE IF NOT EXISTS aisle_products (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    aisle_id UUID NOT NULL REFERENCES aisles(id) ON DELETE CASCADE,
    item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(aisle_id, item_id)
);

-- Walls on the map
CREATE TABLE IF NOT EXISTS walls (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    store_map_id UUID NOT NULL REFERENCES store_maps(id) ON DELETE CASCADE,
    coordinate_x INTEGER NOT NULL,
    coordinate_y INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(store_map_id, coordinate_x, coordinate_y)
);

-- Recipes (extends items)
CREATE TABLE IF NOT EXISTS recipes (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    item_id UUID UNIQUE NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    feeds INTEGER NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Recipe ingredients
CREATE TABLE IF NOT EXISTS recipe_ingredients (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    recipe_id UUID NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
    ingredient_item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
    quantity DECIMAL(10, 2) NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(recipe_id, ingredient_item_id)
);

-- Guest orders. Names and prices are copied, and item_id deliberately has no
-- foreign key, so editing or deleting an item never changes an old order.
CREATE TABLE IF NOT EXISTS orders (
    id UUID PRIMARY KEY,
    order_number BIGINT GENERATED ALWAYS AS IDENTITY (START WITH 1001) UNIQUE,
    checkout_key UUID NOT NULL UNIQUE,
    guest_id TEXT,
    status VARCHAR(20) NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'done', 'cancelled')),
    subtotal NUMERIC(18, 2) NOT NULL,
    tax NUMERIC(18, 2) NOT NULL,
    total NUMERIC(18, 2) NOT NULL,
    item_count INTEGER NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    closed_at TIMESTAMPTZ
);

CREATE TABLE IF NOT EXISTS order_items (
    order_id UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    position INTEGER NOT NULL,
    item_id UUID NOT NULL,
    name TEXT NOT NULL,
    image_link TEXT NOT NULL DEFAULT '',
    quantity INTEGER NOT NULL,
    unit_price NUMERIC(10, 2) NOT NULL,
    PRIMARY KEY (order_id, position)
);

-- App settings (for setup status, etc)
CREATE TABLE IF NOT EXISTS app_settings (
    key VARCHAR(255) PRIMARY KEY,
    value TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Indexes for performance
CREATE INDEX IF NOT EXISTS idx_items_barcode ON items(barcode);
CREATE INDEX IF NOT EXISTS idx_items_promo ON items(promo) WHERE promo = TRUE;
CREATE INDEX IF NOT EXISTS idx_items_category ON items(category);
CREATE INDEX IF NOT EXISTS idx_sessions_token ON sessions(token);
CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);
CREATE INDEX IF NOT EXISTS idx_cart_items_user ON cart_items(user_id);
CREATE INDEX IF NOT EXISTS idx_price_history_item ON price_history(item_id);
CREATE INDEX IF NOT EXISTS idx_reviews_item ON reviews(item_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_reviews_item_reviewer ON reviews(item_id, reviewer_id);
CREATE INDEX IF NOT EXISTS idx_wishlists_user ON wishlists(user_id);
CREATE INDEX IF NOT EXISTS idx_receipts_user ON receipts(user_id);
CREATE INDEX IF NOT EXISTS idx_aisle_products_item ON aisle_products(item_id);
CREATE INDEX IF NOT EXISTS idx_orders_open ON orders(created_at) WHERE status = 'open';

-- Sample store data from before plan 10.
INSERT INTO app_settings (key, value) VALUES
    ('guest_cookie_key', '00112233445566778899aabbccddeeff00112233445566778899aabbccddeeff');

INSERT INTO users (id, email, username, password_hash, name, role, disabled, created_at) VALUES
    ('11111111-1111-1111-1111-111111111111', 'boss@example.org', 'boss', 'fixture-hash', 'Boss', 'admin', FALSE, '2026-01-01T00:00:00Z'),
    ('22222222-2222-2222-2222-222222222222', NULL, 'mia', 'fixture-hash', 'Mia', 'manager', FALSE, '2026-01-02T00:00:00Z'),
    ('33333333-3333-3333-3333-333333333333', NULL, 'shopper', 'fixture-hash', 'Shopper', 'user', FALSE, '2026-01-03T00:00:00Z');

INSERT INTO sessions (user_id, token, expires_at) VALUES
    ('22222222-2222-2222-2222-222222222222', 'fixture-session-token', '2030-01-01T00:00:00Z');

INSERT INTO items (id, barcode, name, category, price, promo, stock) VALUES
    ('aaaaaaaa-0000-0000-0000-000000000001', '111', 'Apples', 'Fruit', 1.50, FALSE, 10),
    ('aaaaaaaa-0000-0000-0000-000000000002', '222', 'Beans', 'Pantry', 2.00, TRUE, 5),
    ('aaaaaaaa-0000-0000-0000-000000000003', '123', 'Barcode 123', 'Legacy', 1.00, FALSE, 1),
    ('aaaaaaaa-0000-0000-0000-000000000004', ' 123 ', 'Padded barcode 123', 'Legacy', 1.00, FALSE, 1),
    ('aaaaaaaa-0000-0000-0000-000000000005', ' 456 ', 'Padded barcode 456 first', 'Legacy', 1.00, FALSE, 1),
    ('aaaaaaaa-0000-0000-0000-000000000006', '', 'Empty barcode', 'Legacy', 1.00, FALSE, 1),
    ('aaaaaaaa-0000-0000-0000-000000000007', '   ', 'Spaces-only barcode', 'Legacy', 1.00, FALSE, 1),
    ('aaaaaaaa-0000-0000-0000-000000000008', '  456', 'Padded barcode 456 second', 'Legacy', 1.00, FALSE, 1),
    ('aaaaaaaa-0000-0000-0000-000000000009', ' 789 ', 'Noncolliding padded barcode', 'Legacy', 1.00, FALSE, 1);

INSERT INTO price_history (item_id, price) VALUES
    ('aaaaaaaa-0000-0000-0000-000000000001', 1.25),
    ('aaaaaaaa-0000-0000-0000-000000000001', 1.50);

INSERT INTO reviews (item_id, reviewer_id, reviewer_name, review_text, rating, approved) VALUES
    ('aaaaaaaa-0000-0000-0000-000000000001', '44444444-4444-4444-4444-444444444444', 'Shopper', 'Good apples', 5, TRUE),
    ('aaaaaaaa-0000-0000-0000-000000000002', '55555555-5555-5555-5555-555555555555', 'Shopper', 'Wait for moderation', 4, FALSE);

INSERT INTO orders (id, checkout_key, guest_id, status, subtotal, tax, total, item_count) VALUES
    ('bbbbbbbb-0000-0000-0000-000000000001', 'cccccccc-0000-0000-0000-000000000001', 'guest-fixture', 'open', 3.50, 0.29, 3.79, 2);

INSERT INTO order_items (order_id, position, item_id, name, image_link, quantity, unit_price) VALUES
    ('bbbbbbbb-0000-0000-0000-000000000001', 0, 'aaaaaaaa-0000-0000-0000-000000000001', 'Apples', '', 1, 1.50),
    ('bbbbbbbb-0000-0000-0000-000000000001', 1, 'aaaaaaaa-0000-0000-0000-000000000002', 'Beans', '', 1, 2.00);