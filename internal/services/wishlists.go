package services

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/models"
)

var ErrInvalidWishlistName = errors.New("Name must be 1–100 characters")

type WishlistsService struct {
	pool *pgxpool.Pool
}

func NewWishlistsService(pool *pgxpool.Pool) *WishlistsService {
	return &WishlistsService{pool: pool}
}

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

func (s *WishlistsService) ListForUser(ctx context.Context, userID uuid.UUID) ([]Wishlist, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT w.id, w.user_id, w.name, w.created_at, COUNT(wi.id)
		FROM wishlists w
		LEFT JOIN wishlist_items wi ON wi.wishlist_id = w.id
		WHERE w.user_id = $1
		GROUP BY w.id
		ORDER BY w.created_at
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var wishlists []Wishlist
	for rows.Next() {
		var wishlist Wishlist
		if err := rows.Scan(&wishlist.ID, &wishlist.UserID, &wishlist.Name, &wishlist.CreatedAt, &wishlist.ItemCount); err != nil {
			return nil, err
		}
		wishlists = append(wishlists, wishlist)
	}
	return wishlists, nil
}

func (s *WishlistsService) Get(ctx context.Context, userID, wishlistID uuid.UUID) (*WishlistDetail, error) {
	var detail WishlistDetail
	err := s.pool.QueryRow(ctx, `
		SELECT id, user_id, name, created_at
		FROM wishlists
		WHERE id = $1 AND user_id = $2
	`, wishlistID, userID).Scan(&detail.ID, &detail.UserID, &detail.Name, &detail.CreatedAt)
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.barcode, i.name, i.category, i.image_link, i.price, i.promo, i.stock, i.is_recipe, i.created_at, i.updated_at
		FROM items i
		JOIN wishlist_items wi ON i.id = wi.item_id
		WHERE wi.wishlist_id = $1
		ORDER BY wi.created_at
	`, wishlistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var item models.Item
		if err := rows.Scan(
			&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
			&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		detail.Items = append(detail.Items, item)
	}
	return &detail, nil
}

func (s *WishlistsService) Create(ctx context.Context, userID uuid.UUID, name string) (*Wishlist, error) {
	clean, err := cleanWishlistName(name)
	if err != nil {
		return nil, err
	}

	var wishlist Wishlist
	err = s.pool.QueryRow(ctx, `
		INSERT INTO wishlists (user_id, name)
		VALUES ($1, $2)
		RETURNING id, user_id, name, created_at
	`, userID, clean).Scan(&wishlist.ID, &wishlist.UserID, &wishlist.Name, &wishlist.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &wishlist, nil
}

func (s *WishlistsService) Rename(ctx context.Context, userID, wishlistID uuid.UUID, name string) error {
	clean, err := cleanWishlistName(name)
	if err != nil {
		return err
	}

	tag, err := s.pool.Exec(ctx, `
		UPDATE wishlists SET name = $3
		WHERE id = $1 AND user_id = $2
	`, wishlistID, userID, clean)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (s *WishlistsService) Delete(ctx context.Context, userID, wishlistID uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM wishlists
		WHERE id = $1 AND user_id = $2
	`, wishlistID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// AddItem adds itemID to the user's wishlist. It returns pgx.ErrNoRows when
// the list does not exist or belongs to another user. Adding an item that is
// already on the list is not an error.
func (s *WishlistsService) AddItem(ctx context.Context, userID, wishlistID, itemID uuid.UUID) error {
	var owned bool
	err := s.pool.QueryRow(ctx, `
		WITH owned AS (
			SELECT id FROM wishlists WHERE id = $1 AND user_id = $2
		), ins AS (
			INSERT INTO wishlist_items (wishlist_id, item_id)
			SELECT id, $3 FROM owned
			ON CONFLICT (wishlist_id, item_id) DO NOTHING
			RETURNING wishlist_id
		)
		SELECT EXISTS (SELECT 1 FROM owned)
	`, wishlistID, userID, itemID).Scan(&owned)
	if err != nil {
		return err
	}
	if !owned {
		return pgx.ErrNoRows
	}
	return nil
}

// RemoveItem removes itemID from the user's wishlist. It returns pgx.ErrNoRows
// when the list does not exist or belongs to another user.
func (s *WishlistsService) RemoveItem(ctx context.Context, userID, wishlistID, itemID uuid.UUID) error {
	var owned bool
	err := s.pool.QueryRow(ctx, `
		WITH owned AS (
			SELECT id FROM wishlists WHERE id = $1 AND user_id = $2
		), del AS (
			DELETE FROM wishlist_items wi
			USING owned o
			WHERE wi.wishlist_id = o.id AND wi.item_id = $3
			RETURNING wi.id
		)
		SELECT EXISTS (SELECT 1 FROM owned)
	`, wishlistID, userID, itemID).Scan(&owned)
	if err != nil {
		return err
	}
	if !owned {
		return pgx.ErrNoRows
	}
	return nil
}

func cleanWishlistName(name string) (string, error) {
	clean := strings.TrimSpace(name)
	if n := utf8.RuneCountInString(clean); n < 1 || n > 100 {
		return "", ErrInvalidWishlistName
	}
	return clean, nil
}
