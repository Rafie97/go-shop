package services

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/models"
)

type ItemsService struct {
	pool *pgxpool.Pool
}

func NewItemsService(pool *pgxpool.Pool) *ItemsService {
	return &ItemsService{pool: pool}
}

func (s *ItemsService) GetAll(ctx context.Context) ([]models.Item, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
		FROM items ORDER BY name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []models.Item
	for rows.Next() {
		var item models.Item
		err := rows.Scan(
			&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
			&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

func (s *ItemsService) GetByID(ctx context.Context, id uuid.UUID) (*models.Item, error) {
	var item models.Item
	err := s.pool.QueryRow(ctx, `
		SELECT id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
		FROM items WHERE id = $1
	`, id).Scan(
		&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
		&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *ItemsService) GetByBarcode(ctx context.Context, barcode string) (*models.Item, error) {
	var item models.Item
	err := s.pool.QueryRow(ctx, `
		SELECT id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
		FROM items WHERE barcode = $1
	`, barcode).Scan(
		&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
		&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// GetByIDs returns the items whose IDs are in ids. Unknown IDs are omitted.
func (s *ItemsService) GetByIDs(ctx context.Context, ids []uuid.UUID) ([]models.Item, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
		FROM items WHERE id = ANY($1)
	`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []models.Item
	for rows.Next() {
		var item models.Item
		if err := rows.Scan(
			&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
			&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *ItemsService) GetPromos(ctx context.Context) ([]models.Item, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
		FROM items WHERE promo = TRUE ORDER BY name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []models.Item
	for rows.Next() {
		var item models.Item
		err := rows.Scan(
			&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
			&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

// Search matches name, barcode or category (case-insensitive, LIKE
// wildcards in query are matched literally).
func (s *ItemsService) Search(ctx context.Context, query string) ([]models.Item, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
		FROM items
		WHERE name ILIKE '%' || $1 || '%' ESCAPE '\'
		   OR barcode ILIKE '%' || $1 || '%' ESCAPE '\'
		   OR category ILIKE '%' || $1 || '%' ESCAPE '\'
		ORDER BY name
	`, likeEscaper.Replace(query))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []models.Item
	for rows.Next() {
		var item models.Item
		err := rows.Scan(
			&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
			&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, nil
}

type CreateItemInput struct {
	Barcode   string
	Name      string
	Category  string
	ImageLink string
	Price     float64
	Promo     bool
	Stock     int
}

// ErrDuplicateBarcode is returned when another item already has the barcode.
var ErrDuplicateBarcode = errors.New("another item already uses this barcode")

// mapItemWriteError turns the barcode UNIQUE violation into ErrDuplicateBarcode.
func mapItemWriteError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && strings.Contains(pgErr.ConstraintName, "barcode") {
		return ErrDuplicateBarcode
	}
	return err
}

// Create inserts an item. Empty (or whitespace-only) barcode, category and
// image link are stored as NULL, so any number of items can have no barcode.
func (s *ItemsService) Create(ctx context.Context, input CreateItemInput) (*models.Item, error) {
	var item models.Item
	err := s.pool.QueryRow(ctx, `
		INSERT INTO items (barcode, name, category, image_link, price, promo, stock)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
	`,
		nullableString(strings.TrimSpace(input.Barcode)),
		strings.TrimSpace(input.Name),
		nullableString(strings.TrimSpace(input.Category)),
		nullableString(strings.TrimSpace(input.ImageLink)),
		input.Price,
		input.Promo,
		input.Stock,
	).Scan(
		&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
		&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return nil, mapItemWriteError(err)
	}
	if err := s.recordPrice(ctx, item.ID, item.Price); err != nil {
		return nil, err
	}
	return &item, nil
}

// UpdateItemInput changes only the fields that are set. For the nullable
// text fields (Barcode, Category, ImageLink) nil means "leave unchanged" and
// a pointer to an empty or whitespace-only string means "clear to NULL".
type UpdateItemInput struct {
	Barcode   *string
	Name      *string
	Category  *string
	ImageLink *string
	Price     *float64
	Promo     *bool
	Stock     *int
}

func (s *ItemsService) Update(ctx context.Context, id uuid.UUID, input UpdateItemInput) (*models.Item, error) {
	var item models.Item
	err := s.pool.QueryRow(ctx, `
		UPDATE items SET
			barcode = CASE WHEN $2::text IS NULL THEN barcode ELSE NULLIF(btrim($2::text), '') END,
			name = COALESCE(btrim($3::text), name),
			category = CASE WHEN $4::text IS NULL THEN category ELSE NULLIF(btrim($4::text), '') END,
			image_link = CASE WHEN $5::text IS NULL THEN image_link ELSE NULLIF(btrim($5::text), '') END,
			price = COALESCE($6, price),
			promo = COALESCE($7, promo),
			stock = COALESCE($8, stock),
			updated_at = NOW()
		WHERE id = $1
		RETURNING id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
	`,
		id, input.Barcode, input.Name, input.Category, input.ImageLink, input.Price, input.Promo, input.Stock,
	).Scan(
		&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
		&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return nil, mapItemWriteError(err)
	}
	if err := s.recordPrice(ctx, item.ID, item.Price); err != nil {
		return nil, err
	}
	return &item, nil
}

// recordPrice stores price for itemID unless it equals the latest recorded price.
func (s *ItemsService) recordPrice(ctx context.Context, itemID uuid.UUID, price float64) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO price_history (item_id, price)
		SELECT $1, $2
		WHERE NOT EXISTS (
			SELECT 1 FROM (
				SELECT price FROM price_history
				WHERE item_id = $1
				ORDER BY recorded_at DESC
				LIMIT 1
			) latest
			WHERE latest.price = $2
		)
	`, itemID, price)
	return err
}

type PricePoint struct {
	Price      float64
	RecordedAt time.Time
}

// PriceHistory returns up to the last 40 prices for itemID, oldest first.
func (s *ItemsService) PriceHistory(ctx context.Context, itemID uuid.UUID) ([]PricePoint, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT price, recorded_at FROM price_history
		WHERE item_id = $1
		ORDER BY recorded_at DESC
		LIMIT 40
	`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var points []PricePoint
	for rows.Next() {
		var point PricePoint
		if err := rows.Scan(&point.Price, &point.RecordedAt); err != nil {
			return nil, err
		}
		points = append(points, point)
	}

	for i, j := 0, len(points)-1; i < j; i, j = i+1, j-1 {
		points[i], points[j] = points[j], points[i]
	}

	return points, nil
}

func (s *ItemsService) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM items WHERE id = $1`, id)
	return err
}

func (s *ItemsService) SetPromo(ctx context.Context, id uuid.UUID, promo bool) (*models.Item, error) {
	var item models.Item
	err := s.pool.QueryRow(ctx, `
		UPDATE items SET promo = $2, updated_at = NOW() WHERE id = $1
		RETURNING id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
	`, id, promo).Scan(
		&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
		&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *ItemsService) Count(ctx context.Context) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM items`).Scan(&count)
	return count, err
}

func (s *ItemsService) CountPromos(ctx context.Context) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM items WHERE promo = TRUE`).Scan(&count)
	return count, err
}

func (s *ItemsService) CountLowStock(ctx context.Context) (int64, error) {
	var count int64
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM items WHERE stock < 10 AND NOT is_recipe`).Scan(&count)
	return count, err
}

func nullableString(s string) interface{} {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}
