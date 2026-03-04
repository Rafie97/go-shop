package services

import (
	"context"
	"database/sql"

	"github.com/google/uuid"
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

func (s *ItemsService) Search(ctx context.Context, query string) ([]models.Item, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
		FROM items
		WHERE name ILIKE '%' || $1 || '%'
		   OR barcode ILIKE '%' || $1 || '%'
		   OR category ILIKE '%' || $1 || '%'
		ORDER BY name
	`, query)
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

func (s *ItemsService) Create(ctx context.Context, input CreateItemInput) (*models.Item, error) {
	var item models.Item
	err := s.pool.QueryRow(ctx, `
		INSERT INTO items (barcode, name, category, image_link, price, promo, stock)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING id, barcode, name, category, image_link, price, promo, stock, is_recipe, created_at, updated_at
	`,
		nullableString(input.Barcode),
		input.Name,
		nullableString(input.Category),
		nullableString(input.ImageLink),
		input.Price,
		input.Promo,
		input.Stock,
	).Scan(
		&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
		&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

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
			barcode = COALESCE($2, barcode),
			name = COALESCE($3, name),
			category = COALESCE($4, category),
			image_link = COALESCE($5, image_link),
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
		return nil, err
	}
	return &item, nil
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
	err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM items WHERE stock < 10`).Scan(&count)
	return count, err
}

func nullableString(s string) interface{} {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}
