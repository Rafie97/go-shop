package services

import (
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/lightning"
	"github.com/rafa/go-shop/internal/price"
	"github.com/rafa/go-shop/internal/safehttp"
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
	Payments *PaymentsService
	Bitcoin  *BitcoinService
	Setup    *SetupService
}

func New(pool *pgxpool.Pool) *Services {
	httpClient := safehttp.New()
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
		Payments: NewPaymentsService(pool, lightning.New(httpClient), price.New(httpClient)),
		Bitcoin:  NewBitcoinService(pool),
		Setup:    NewSetupService(pool),
	}
}
