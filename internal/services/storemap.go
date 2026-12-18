package services

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/models"
)

type StoreMapService struct {
	pool *pgxpool.Pool
}

func NewStoreMapService(pool *pgxpool.Pool) *StoreMapService {
	return &StoreMapService{pool: pool}
}

func (s *StoreMapService) GetMap(ctx context.Context, storeID string) (*models.MapData, error) {
	var storeMap models.StoreMap
	err := s.pool.QueryRow(ctx, `
		SELECT id, store_id, map_width, map_height, created_at, updated_at
		FROM store_maps WHERE store_id = $1
	`, storeID).Scan(
		&storeMap.ID, &storeMap.StoreID, &storeMap.MapWidth, &storeMap.MapHeight,
		&storeMap.CreatedAt, &storeMap.UpdatedAt,
	)
	if err == pgx.ErrNoRows {
		// Return empty map data
		return &models.MapData{
			StoreMap: &models.StoreMap{
				StoreID:   storeID,
				MapWidth:  10,
				MapHeight: 10,
			},
			Aisles: []models.Aisle{},
			Walls:  []models.Wall{},
		}, nil
	}
	if err != nil {
		return nil, err
	}

	// Get aisles
	aisleRows, err := s.pool.Query(ctx, `
		SELECT id, store_map_id, coordinate_x, coordinate_y, label, created_at
		FROM aisles WHERE store_map_id = $1
	`, storeMap.ID)
	if err != nil {
		return nil, err
	}
	defer aisleRows.Close()

	var aisles []models.Aisle
	for aisleRows.Next() {
		var aisle models.Aisle
		err := aisleRows.Scan(
			&aisle.ID, &aisle.StoreMapID, &aisle.CoordinateX, &aisle.CoordinateY,
			&aisle.Label, &aisle.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		aisles = append(aisles, aisle)
	}

	// Get walls
	wallRows, err := s.pool.Query(ctx, `
		SELECT id, store_map_id, coordinate_x, coordinate_y, created_at
		FROM walls WHERE store_map_id = $1
	`, storeMap.ID)
	if err != nil {
		return nil, err
	}
	defer wallRows.Close()

	var walls []models.Wall
	for wallRows.Next() {
		var wall models.Wall
		err := wallRows.Scan(
			&wall.ID, &wall.StoreMapID, &wall.CoordinateX, &wall.CoordinateY, &wall.CreatedAt,
		)
		if err != nil {
			return nil, err
		}
		walls = append(walls, wall)
	}

	return &models.MapData{
		StoreMap: &storeMap,
		Aisles:   aisles,
		Walls:    walls,
	}, nil
}

type SaveMapInput struct {
	StoreID string
	Width   int
	Height  int
	Aisles  []AisleInput
	Walls   []Coordinate
}

type Coordinate struct {
	X int `json:"x"`
	Y int `json:"y"`
}

// AisleInput is one aisle cell plus the items assigned to it.
type AisleInput struct {
	X       int
	Y       int
	ItemIDs []uuid.UUID
}

type gridCoord struct {
	x int
	y int
}

// SaveMap writes the map layout and its item assignments in one transaction.
//
// Aisles are synced by coordinate rather than deleted and recreated, so an
// aisle that stays on the map keeps its row (and its aisle_products survive the
// ON DELETE CASCADE). Each submitted aisle's item list replaces that aisle's
// products. Aisle labels are auto-numbered 1..N ordered by row, left to right.
func (s *StoreMapService) SaveMap(ctx context.Context, input SaveMapInput) error {
	if input.Width < 5 || input.Width > 50 || input.Height < 5 || input.Height > 50 {
		return fmt.Errorf("invalid map dimensions: %dx%d", input.Width, input.Height)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	// Upsert store map
	var mapID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO store_maps (store_id, map_width, map_height)
		VALUES ($1, $2, $3)
		ON CONFLICT (store_id) DO UPDATE SET
			map_width = EXCLUDED.map_width,
			map_height = EXCLUDED.map_height,
			updated_at = NOW()
		RETURNING id
	`, input.StoreID, input.Width, input.Height).Scan(&mapID)
	if err != nil {
		return err
	}

	// Load the aisles that already exist so surviving coordinates keep their IDs.
	existing := make(map[gridCoord]uuid.UUID)
	rows, err := tx.Query(ctx, `
		SELECT id, coordinate_x, coordinate_y
		FROM aisles WHERE store_map_id = $1
	`, mapID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id uuid.UUID
		var c gridCoord
		if err := rows.Scan(&id, &c.x, &c.y); err != nil {
			rows.Close()
			return err
		}
		existing[c] = id
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	desired := make(map[gridCoord]uuid.UUID, len(input.Aisles))
	itemsByAisle := make(map[gridCoord][]uuid.UUID, len(input.Aisles))
	for _, aisle := range input.Aisles {
		if aisle.X < 0 || aisle.X >= input.Width || aisle.Y < 0 || aisle.Y >= input.Height {
			continue
		}
		c := gridCoord{aisle.X, aisle.Y}
		if _, dup := desired[c]; dup {
			continue
		}
		id, ok := existing[c]
		if !ok {
			if err := tx.QueryRow(ctx, `
				INSERT INTO aisles (store_map_id, coordinate_x, coordinate_y)
				VALUES ($1, $2, $3)
				RETURNING id
			`, mapID, c.x, c.y).Scan(&id); err != nil {
				return err
			}
		}
		desired[c] = id
		itemsByAisle[c] = aisle.ItemIDs
	}

	// Remove aisles that no longer exist (their aisle_products cascade away).
	for c, id := range existing {
		if _, keep := desired[c]; keep {
			continue
		}
		if _, err := tx.Exec(ctx, `DELETE FROM aisles WHERE id = $1`, id); err != nil {
			return err
		}
	}

	// Replace each aisle's product assignments with the submitted list.
	for c, id := range desired {
		if _, err := tx.Exec(ctx, `DELETE FROM aisle_products WHERE aisle_id = $1`, id); err != nil {
			return err
		}
		itemIDs := itemsByAisle[c]
		if len(itemIDs) == 0 {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO aisle_products (aisle_id, item_id)
			SELECT $1, id FROM items WHERE id = ANY($2)
			ON CONFLICT (aisle_id, item_id) DO NOTHING
		`, id, itemIDs); err != nil {
			return err
		}
	}

	// Auto-number aisle labels 1..N in reading order.
	if _, err := tx.Exec(ctx, `
		UPDATE aisles
		SET label = numbered.rn::text
		FROM (
			SELECT id, row_number() OVER (ORDER BY coordinate_y, coordinate_x) AS rn
			FROM aisles
			WHERE store_map_id = $1
		) numbered
		WHERE aisles.id = numbered.id
		  AND aisles.label IS DISTINCT FROM numbered.rn::text
	`, mapID); err != nil {
		return err
	}

	// Walls have no dependents: replace them wholesale.
	if _, err := tx.Exec(ctx, `DELETE FROM walls WHERE store_map_id = $1`, mapID); err != nil {
		return err
	}
	for _, coord := range input.Walls {
		if coord.X < 0 || coord.X >= input.Width || coord.Y < 0 || coord.Y >= input.Height {
			continue
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO walls (store_map_id, coordinate_x, coordinate_y)
			VALUES ($1, $2, $3)
			ON CONFLICT (store_map_id, coordinate_x, coordinate_y) DO NOTHING
		`, mapID, coord.X, coord.Y); err != nil {
			return err
		}
	}

	return tx.Commit(ctx)
}

// AisleItems returns the item IDs assigned to each aisle, keyed by "x,y".
func (s *StoreMapService) AisleItems(ctx context.Context, storeMapID uuid.UUID) (map[string][]uuid.UUID, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT a.coordinate_x, a.coordinate_y, ap.item_id
		FROM aisle_products ap
		JOIN aisles a ON a.id = ap.aisle_id
		WHERE a.store_map_id = $1
		ORDER BY a.coordinate_y, a.coordinate_x, ap.created_at
	`, storeMapID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make(map[string][]uuid.UUID)
	for rows.Next() {
		var x, y int
		var itemID uuid.UUID
		if err := rows.Scan(&x, &y, &itemID); err != nil {
			return nil, err
		}
		key := fmt.Sprintf("%d,%d", x, y)
		result[key] = append(result[key], itemID)
	}
	return result, rows.Err()
}

// likeEscaper escapes LIKE wildcards so a search for "50%" matches literally.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

type ProductLocation struct {
	Item models.Item
	X    int
	Y    int
}

// SearchProducts finds items in storeMapID's aisles whose name contains
// query (case-insensitive). At most 20 results, ordered by name.
func (s *StoreMapService) SearchProducts(ctx context.Context, storeMapID uuid.UUID, query string) ([]ProductLocation, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.barcode, i.name, i.category, i.image_link, i.price, i.promo,
		       i.stock, i.is_recipe, i.created_at, i.updated_at,
		       a.coordinate_x, a.coordinate_y
		FROM aisle_products ap
		JOIN aisles a ON a.id = ap.aisle_id
		JOIN items i ON i.id = ap.item_id
		WHERE a.store_map_id = $1 AND i.name ILIKE '%' || $2 || '%'
		ORDER BY i.name
		LIMIT 20
	`, storeMapID, likeEscaper.Replace(query))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var results []ProductLocation
	for rows.Next() {
		var result ProductLocation
		err := rows.Scan(
			&result.Item.ID, &result.Item.Barcode, &result.Item.Name, &result.Item.Category,
			&result.Item.ImageLink, &result.Item.Price, &result.Item.Promo, &result.Item.Stock,
			&result.Item.IsRecipe, &result.Item.CreatedAt, &result.Item.UpdatedAt,
			&result.X, &result.Y,
		)
		if err != nil {
			return nil, err
		}
		results = append(results, result)
	}
	return results, nil
}

func (s *StoreMapService) GetAisleProducts(ctx context.Context, storeMapID uuid.UUID, x, y int) ([]models.Item, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.barcode, i.name, i.category, i.image_link, i.price, i.promo, i.stock, i.is_recipe, i.created_at, i.updated_at
		FROM items i
		JOIN aisle_products ap ON i.id = ap.item_id
		JOIN aisles a ON ap.aisle_id = a.id
		WHERE a.store_map_id = $1 AND a.coordinate_x = $2 AND a.coordinate_y = $3
	`, storeMapID, x, y)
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
