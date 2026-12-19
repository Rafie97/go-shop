package services

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/models"
)

type RecipesService struct {
	pool *pgxpool.Pool
}

func NewRecipesService(pool *pgxpool.Pool) *RecipesService {
	return &RecipesService{pool: pool}
}

type RecipeWithDetails struct {
	Recipe      models.Recipe
	Ingredients []models.Item
	TotalCost   float64
}

func (s *RecipesService) GetAll(ctx context.Context) ([]RecipeWithDetails, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.item_id, r.feeds, r.created_at,
		       i.id, i.barcode, i.name, i.category, i.image_link, i.price, i.promo, i.stock, i.is_recipe, i.created_at, i.updated_at
		FROM recipes r
		JOIN items i ON r.item_id = i.id
		ORDER BY i.name
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var recipes []RecipeWithDetails
	for rows.Next() {
		var r RecipeWithDetails
		var item models.Item
		err := rows.Scan(
			&r.Recipe.ID, &r.Recipe.ItemID, &r.Recipe.Feeds, &r.Recipe.CreatedAt,
			&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
			&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		r.Recipe.Item = &item

		// Get ingredients
		ingredients, totalCost, err := s.getIngredients(ctx, r.Recipe.ID)
		if err != nil {
			return nil, err
		}
		r.Ingredients = ingredients
		r.TotalCost = totalCost

		recipes = append(recipes, r)
	}
	return recipes, nil
}

func (s *RecipesService) GetByID(ctx context.Context, id uuid.UUID) (*RecipeWithDetails, error) {
	var r RecipeWithDetails
	var item models.Item
	err := s.pool.QueryRow(ctx, `
		SELECT r.id, r.item_id, r.feeds, r.created_at,
		       i.id, i.barcode, i.name, i.category, i.image_link, i.price, i.promo, i.stock, i.is_recipe, i.created_at, i.updated_at
		FROM recipes r
		JOIN items i ON r.item_id = i.id
		WHERE r.id = $1
	`, id).Scan(
		&r.Recipe.ID, &r.Recipe.ItemID, &r.Recipe.Feeds, &r.Recipe.CreatedAt,
		&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
		&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
	)
	if err != nil {
		return nil, err
	}
	r.Recipe.Item = &item

	ingredients, totalCost, err := s.getIngredients(ctx, r.Recipe.ID)
	if err != nil {
		return nil, err
	}
	r.Ingredients = ingredients
	r.TotalCost = totalCost

	return &r, nil
}

// GetByItemID returns the recipe whose item is itemID, or pgx.ErrNoRows.
func (s *RecipesService) GetByItemID(ctx context.Context, itemID uuid.UUID) (*RecipeWithDetails, error) {
	var recipeID uuid.UUID
	if err := s.pool.QueryRow(ctx, `SELECT id FROM recipes WHERE item_id = $1`, itemID).Scan(&recipeID); err != nil {
		return nil, err
	}
	return s.GetByID(ctx, recipeID)
}

func (s *RecipesService) getIngredients(ctx context.Context, recipeID uuid.UUID) ([]models.Item, float64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.barcode, i.name, i.category, i.image_link, i.price, i.promo, i.stock, i.is_recipe, i.created_at, i.updated_at
		FROM items i
		JOIN recipe_ingredients ri ON i.id = ri.ingredient_item_id
		WHERE ri.recipe_id = $1
	`, recipeID)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var ingredients []models.Item
	var totalCost float64
	for rows.Next() {
		var item models.Item
		err := rows.Scan(
			&item.ID, &item.Barcode, &item.Name, &item.Category, &item.ImageLink,
			&item.Price, &item.Promo, &item.Stock, &item.IsRecipe, &item.CreatedAt, &item.UpdatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		ingredients = append(ingredients, item)
		totalCost += item.Price
	}
	return ingredients, totalCost, nil
}

// ErrInvalidIngredients is returned when an ingredient ID is not an existing
// non-recipe item.
var ErrInvalidIngredients = errors.New("ingredients must be existing items that are not recipes")

// mapRecipeWriteError turns a foreign-key failure on an ingredient (deleted
// while the recipe was saved) into ErrInvalidIngredients.
func mapRecipeWriteError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23503" {
		return ErrInvalidIngredients
	}
	return err
}

// checkIngredients verifies that every ID is an existing non-recipe item.
func checkIngredients(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	var n int
	if err := q.QueryRow(ctx, `SELECT COUNT(*) FROM items WHERE id = ANY($1) AND NOT is_recipe`, ids).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return ErrInvalidIngredients
	}
	return nil
}

// CreateRecipeInput is validated by the caller (name, feeds, image link);
// Ingredients must be distinct.
type CreateRecipeInput struct {
	Name        string
	Feeds       int
	ImageLink   string
	Ingredients []uuid.UUID
}

func (s *RecipesService) Create(ctx context.Context, input CreateRecipeInput) (*RecipeWithDetails, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if err := checkIngredients(ctx, tx, input.Ingredients); err != nil {
		return nil, err
	}

	// Create item for recipe
	var itemID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO items (name, image_link, is_recipe, price)
		VALUES ($1, $2, TRUE, 0)
		RETURNING id
	`, input.Name, nullableString(input.ImageLink)).Scan(&itemID)
	if err != nil {
		return nil, err
	}

	// Create recipe
	var recipeID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO recipes (item_id, feeds)
		VALUES ($1, $2)
		RETURNING id
	`, itemID, input.Feeds).Scan(&recipeID)
	if err != nil {
		return nil, err
	}

	// Add ingredients
	for _, ingredientID := range input.Ingredients {
		_, err = tx.Exec(ctx, `
			INSERT INTO recipe_ingredients (recipe_id, ingredient_item_id)
			VALUES ($1, $2)
		`, recipeID, ingredientID)
		if err != nil {
			return nil, mapRecipeWriteError(err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, mapRecipeWriteError(err)
	}

	return s.GetByID(ctx, recipeID)
}

func (s *RecipesService) Update(ctx context.Context, id uuid.UUID, input CreateRecipeInput) (*RecipeWithDetails, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	// Get recipe to find item_id (pgx.ErrNoRows when the recipe is gone)
	var itemID uuid.UUID
	err = tx.QueryRow(ctx, `SELECT item_id FROM recipes WHERE id = $1 FOR UPDATE`, id).Scan(&itemID)
	if err != nil {
		return nil, err
	}
	if err := checkIngredients(ctx, tx, input.Ingredients); err != nil {
		return nil, err
	}

	// Update item
	_, err = tx.Exec(ctx, `
		UPDATE items SET name = $2, image_link = $3, updated_at = NOW() WHERE id = $1
	`, itemID, input.Name, nullableString(input.ImageLink))
	if err != nil {
		return nil, err
	}

	// Update recipe
	_, err = tx.Exec(ctx, `UPDATE recipes SET feeds = $2 WHERE id = $1`, id, input.Feeds)
	if err != nil {
		return nil, err
	}

	// Clear and re-add ingredients
	_, err = tx.Exec(ctx, `DELETE FROM recipe_ingredients WHERE recipe_id = $1`, id)
	if err != nil {
		return nil, err
	}

	for _, ingredientID := range input.Ingredients {
		_, err = tx.Exec(ctx, `
			INSERT INTO recipe_ingredients (recipe_id, ingredient_item_id)
			VALUES ($1, $2)
		`, id, ingredientID)
		if err != nil {
			return nil, mapRecipeWriteError(err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, mapRecipeWriteError(err)
	}

	return s.GetByID(ctx, id)
}
