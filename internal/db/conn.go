package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

func Connect(databaseURL string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parsing database URL: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(context.Background(), config)
	if err != nil {
		return nil, fmt.Errorf("creating connection pool: %w", err)
	}

	if err := pool.Ping(context.Background()); err != nil {
		return nil, fmt.Errorf("pinging database: %w", err)
	}

	return pool, nil
}

func Migrate(pool *pgxpool.Pool) error {
	return runMigrationStatements(pool)
}

func runMigrationStatements(pool *pgxpool.Pool) error {
	// Inline essential schema for when embed doesn't work
	statements := []string{
		`CREATE TABLE IF NOT EXISTS items (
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
		)`,
		`CREATE TABLE IF NOT EXISTS roles (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			name VARCHAR(255) UNIQUE NOT NULL,
			permissions TEXT[] NOT NULL DEFAULT '{}',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS users (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			email VARCHAR(255) UNIQUE,
			username VARCHAR(255) UNIQUE NOT NULL,
			password_hash VARCHAR(255) NOT NULL,
			name VARCHAR(255),
			role_id UUID REFERENCES roles(id) ON DELETE RESTRICT,
			is_owner BOOLEAN NOT NULL DEFAULT FALSE,
			disabled BOOLEAN NOT NULL DEFAULT FALSE,
			device_epoch INTEGER NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token VARCHAR(255) UNIQUE NOT NULL,
			expires_at TIMESTAMPTZ NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS cart_items (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			quantity INTEGER NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(user_id, item_id)
		)`,
		`CREATE TABLE IF NOT EXISTS store_maps (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			store_id VARCHAR(255) UNIQUE NOT NULL DEFAULT 'main',
			map_width INTEGER NOT NULL DEFAULT 10,
			map_height INTEGER NOT NULL DEFAULT 10,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS aisles (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			store_map_id UUID NOT NULL REFERENCES store_maps(id) ON DELETE CASCADE,
			coordinate_x INTEGER NOT NULL,
			coordinate_y INTEGER NOT NULL,
			label VARCHAR(50),
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(store_map_id, coordinate_x, coordinate_y)
		)`,
		`CREATE TABLE IF NOT EXISTS walls (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			store_map_id UUID NOT NULL REFERENCES store_maps(id) ON DELETE CASCADE,
			coordinate_x INTEGER NOT NULL,
			coordinate_y INTEGER NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(store_map_id, coordinate_x, coordinate_y)
		)`,
		`CREATE TABLE IF NOT EXISTS app_settings (
			key VARCHAR(255) PRIMARY KEY,
			value TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// Append-only audit trail. The app never updates or deletes rows.
		`CREATE TABLE IF NOT EXISTS activity_log (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			actor_id UUID,
			actor_username TEXT NOT NULL,
			action VARCHAR(100) NOT NULL,
			target TEXT NOT NULL DEFAULT '',
			old_value TEXT NOT NULL DEFAULT '',
			new_value TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS price_history (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			price DECIMAL(10, 2) NOT NULL,
			recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS reviews (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			reviewer_id UUID,
			reviewer_name VARCHAR(255),
			review_text TEXT,
			rating INTEGER CHECK (rating >= 1 AND rating <= 5),
			approved BOOLEAN NOT NULL DEFAULT TRUE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS wishlists (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name VARCHAR(255) NOT NULL DEFAULT 'My Wishlist',
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS wishlist_items (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			wishlist_id UUID NOT NULL REFERENCES wishlists(id) ON DELETE CASCADE,
			item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(wishlist_id, item_id)
		)`,
		`CREATE TABLE IF NOT EXISTS receipts (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			amount DECIMAL(10, 2) NOT NULL,
			paid_full_amount BOOLEAN NOT NULL DEFAULT TRUE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS receipt_items (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			receipt_id UUID NOT NULL REFERENCES receipts(id) ON DELETE CASCADE,
			item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			quantity INTEGER NOT NULL DEFAULT 1,
			price_at_purchase DECIMAL(10, 2) NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS aisle_products (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			aisle_id UUID NOT NULL REFERENCES aisles(id) ON DELETE CASCADE,
			item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(aisle_id, item_id)
		)`,
		`CREATE TABLE IF NOT EXISTS recipes (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			item_id UUID UNIQUE NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			feeds INTEGER NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS recipe_ingredients (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			recipe_id UUID NOT NULL REFERENCES recipes(id) ON DELETE CASCADE,
			ingredient_item_id UUID NOT NULL REFERENCES items(id) ON DELETE CASCADE,
			quantity DECIMAL(10, 2) NOT NULL DEFAULT 1,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			UNIQUE(recipe_id, ingredient_item_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_items_barcode ON items(barcode)`,
		`CREATE INDEX IF NOT EXISTS idx_items_promo ON items(promo) WHERE promo = TRUE`,
		`CREATE INDEX IF NOT EXISTS idx_items_category ON items(category)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_token ON sessions(token)`,
		`CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at)`,
		`CREATE INDEX IF NOT EXISTS idx_cart_items_user ON cart_items(user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_price_history_item ON price_history(item_id)`,
		`CREATE INDEX IF NOT EXISTS idx_reviews_item ON reviews(item_id)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_reviews_item_reviewer ON reviews(item_id, reviewer_id)`,
		`CREATE INDEX IF NOT EXISTS idx_wishlists_user ON wishlists(user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_receipts_user ON receipts(user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_aisle_products_item ON aisle_products(item_id)`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS disabled BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE reviews ADD COLUMN IF NOT EXISTS approved BOOLEAN NOT NULL DEFAULT TRUE`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS device_epoch INTEGER NOT NULL DEFAULT 0`,
		// Guest orders. Names and prices are copied, and item_id deliberately has no
		// foreign key, so editing or deleting an item never changes an old order.
		`CREATE TABLE IF NOT EXISTS orders (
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
		)`,
		`CREATE TABLE IF NOT EXISTS order_items (
			order_id UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
			position INTEGER NOT NULL,
			item_id UUID NOT NULL,
			name TEXT NOT NULL,
			image_link TEXT NOT NULL DEFAULT '',
			quantity INTEGER NOT NULL,
			unit_price NUMERIC(10, 2) NOT NULL,
			PRIMARY KEY (order_id, position)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_orders_open ON orders(created_at) WHERE status = 'open'`,
		// Older code stored '' (or padded values) when these fields were
		// cleared; empty now always means NULL. Idempotent. A padded barcode
		// is only trimmed when no other item's trimmed barcode is the same,
		// so an upgrade never collides on the unique barcode or takes one
		// item's barcode for another.
		`UPDATE items SET barcode = NULL WHERE barcode IS NOT NULL AND btrim(barcode) = ''`,
		`UPDATE items AS i SET barcode = btrim(i.barcode)
		WHERE i.barcode IS NOT NULL
		  AND btrim(i.barcode) <> ''
		  AND i.barcode <> btrim(i.barcode)
		  AND NOT EXISTS (
			SELECT 1 FROM items AS j
			WHERE j.id <> i.id
			  AND j.barcode IS NOT NULL
			  AND btrim(j.barcode) = btrim(i.barcode)
		  )`,
		`UPDATE items SET category = NULLIF(btrim(category), '') WHERE category IS DISTINCT FROM NULLIF(btrim(category), '')`,
		`UPDATE items SET image_link = NULLIF(btrim(image_link), '') WHERE image_link IS DISTINCT FROM NULLIF(btrim(image_link), '')`,
		`CREATE INDEX IF NOT EXISTS idx_activity_log_created ON activity_log(created_at DESC)`,
		// Roles and the single owner (plan 10). The three starting roles keep
		// fixed IDs so setup and ownership transfer can find them after a
		// rename. They are seeded once; the marker in app_settings keeps a
		// restart from re-creating renamed or deleted roles.
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS role_id UUID REFERENCES roles(id) ON DELETE RESTRICT`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS is_owner BOOLEAN NOT NULL DEFAULT FALSE`,
		`DO $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM app_settings WHERE key = 'roles_seeded') THEN
				INSERT INTO roles (id, name, permissions) VALUES
					('11111111-1111-4111-8111-111111111111', 'Cashier', ARRAY['orders']),
					('22222222-2222-4222-8222-222222222222', 'Manager', ARRAY['orders', 'refund_within_limits', 'items', 'reviews']),
					('33333333-3333-4333-8333-333333333333', 'Admin', ARRAY['orders', 'refund_within_limits', 'refund_above_limits', 'items', 'reviews', 'manage_staff', 'bitcoin_emergency', 'activity_log'])
				ON CONFLICT DO NOTHING;
				INSERT INTO app_settings (key, value) VALUES ('roles_seeded', '1')
				ON CONFLICT (key) DO NOTHING;
			END IF;
		END $$`,
		// Move old users.role values to the matching roles, then drop the
		// column. Old 'user' accounts keep no role, so they get no permissions.
		`DO $$
		BEGIN
			IF EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema = current_schema() AND table_name = 'users' AND column_name = 'role'
			) THEN
				UPDATE users SET role_id = '33333333-3333-4333-8333-333333333333'
					WHERE role_id IS NULL AND role = 'admin';
				UPDATE users SET role_id = '22222222-2222-4222-8222-222222222222'
					WHERE role_id IS NULL AND role = 'manager';
				ALTER TABLE users DROP COLUMN role;
			END IF;
		END $$`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_users_one_owner ON users(is_owner) WHERE is_owner`,
		// Authenticator apps (TOTP) and one-time recovery codes (plan 10,
		// phase 2). secret and pending_secret hold the encrypted base32 secret;
		// pending_secret exists only while linking a new app.
		`CREATE TABLE IF NOT EXISTS user_authenticators (
			user_id UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			secret TEXT,
			pending_secret TEXT,
			last_step BIGINT NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			confirmed_at TIMESTAMPTZ
		)`,
		`CREATE TABLE IF NOT EXISTS recovery_codes (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			code_hash VARCHAR(255) NOT NULL,
			used_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		// One-time links printed by the reset-owner command.
		`CREATE TABLE IF NOT EXISTS owner_resets (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			user_id UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			token_hash VARCHAR(255) NOT NULL UNIQUE,
			expires_at TIMESTAMPTZ NOT NULL,
			used_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE INDEX IF NOT EXISTS idx_recovery_codes_user ON recovery_codes(user_id)`,
		`CREATE INDEX IF NOT EXISTS idx_owner_resets_user ON owner_resets(user_id)`,
		// Lightning payments (plan 09, phase 1). Paid is separate from the
		// open, done and cancelled order status.
		`ALTER TABLE orders ADD COLUMN IF NOT EXISTS paid_at TIMESTAMPTZ`,
		`ALTER TABLE orders ADD COLUMN IF NOT EXISTS overpaid BOOLEAN NOT NULL DEFAULT FALSE`,
		`ALTER TABLE orders ADD COLUMN IF NOT EXISTS paid_sat BIGINT NOT NULL DEFAULT 0`,
		`CREATE TABLE IF NOT EXISTS payments (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			order_id UUID REFERENCES orders(id) ON DELETE CASCADE,
			address TEXT NOT NULL,
			payment_hash TEXT NOT NULL UNIQUE,
			invoice TEXT NOT NULL,
			verify_url TEXT NOT NULL,
			amount_sat BIGINT NOT NULL,
			usd_per_btc NUMERIC(18, 2) NOT NULL,
			status VARCHAR(20) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'paid', 'expired')),
			expires_at TIMESTAMPTZ NOT NULL,
			paid_at TIMESTAMPTZ,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			checked_at TIMESTAMPTZ,
			final_checked_at TIMESTAMPTZ
		)`,
		`ALTER TABLE payments ADD COLUMN IF NOT EXISTS checked_at TIMESTAMPTZ`,
		`ALTER TABLE payments ADD COLUMN IF NOT EXISTS final_checked_at TIMESTAMPTZ`,
		`CREATE INDEX IF NOT EXISTS idx_payments_order ON payments(order_id)`,
		`CREATE INDEX IF NOT EXISTS idx_payments_pending ON payments(status, created_at)`,
	}

	for _, stmt := range statements {
		if _, err := pool.Exec(context.Background(), stmt); err != nil {
			if !strings.Contains(err.Error(), "already exists") {
				return fmt.Errorf("running migration: %w", err)
			}
		}
	}

	return nil
}
