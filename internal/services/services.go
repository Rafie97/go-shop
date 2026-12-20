package services

import (
	"github.com/jackc/pgx/v5/pgxpool"
)

type Services struct {
	Items    *ItemsService
	Cart     *CartService
	StoreMap *StoreMapService
	Users    *UsersService
	Roles    *RolesService
	Activity *ActivityService
	Recipes  *RecipesService
	Reviews  *ReviewsService
	Receipts *ReceiptsService
	Orders   *OrdersService
	Setup    *SetupService
}

func New(pool *pgxpool.Pool) *Services {
	return &Services{
		Items:    NewItemsService(pool),
		Cart:     NewCartService(),
		StoreMap: NewStoreMapService(pool),
		Users:    NewUsersService(pool),
		Roles:    NewRolesService(pool),
		Activity: NewActivityService(pool),
		Recipes:  NewRecipesService(pool),
		Reviews:  NewReviewsService(pool),
		Receipts: NewReceiptsService(),
		Orders:   NewOrdersService(pool),
		Setup:    NewSetupService(pool),
	}
}
