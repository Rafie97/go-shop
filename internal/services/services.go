package services

import (
	"github.com/jackc/pgx/v5/pgxpool"
)

type Services struct {
	Items    *ItemsService
	Cart     *CartService
	StoreMap *StoreMapService
	Users    *UsersService
	Recipes   *RecipesService
	Reviews   *ReviewsService
	Wishlists *WishlistsService
	Setup     *SetupService
}

func New(pool *pgxpool.Pool) *Services {
	return &Services{
		Items:     NewItemsService(pool),
		Cart:      NewCartService(pool),
		StoreMap:  NewStoreMapService(pool),
		Users:     NewUsersService(pool),
		Recipes:   NewRecipesService(pool),
		Reviews:   NewReviewsService(pool),
		Wishlists: NewWishlistsService(pool),
		Setup:     NewSetupService(pool),
	}
}
