package models

import (
	"database/sql"
	"time"

	"github.com/google/uuid"
)

type Item struct {
	ID        uuid.UUID      `json:"id"`
	Barcode   sql.NullString `json:"barcode"`
	Name      string         `json:"name"`
	Category  sql.NullString `json:"category"`
	ImageLink sql.NullString `json:"image_link"`
	Price     float64        `json:"price"`
	Promo     bool           `json:"promo"`
	Stock     int            `json:"stock"`
	IsRecipe  bool           `json:"is_recipe"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

type User struct {
	ID           uuid.UUID `json:"id"`
	Username     string    `json:"username"`
	Email        string    `json:"email,omitempty"`
	Name         string    `json:"name"`
	RoleID       uuid.UUID `json:"role_id,omitempty"`
	RoleName     string    `json:"role_name"`
	IsOwner      bool      `json:"is_owner"`
	Disabled     bool      `json:"disabled"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type Role struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Permissions []string  `json:"permissions"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type ActivityEntry struct {
	ID            uuid.UUID `json:"id"`
	ActorID       uuid.UUID `json:"actor_id,omitempty"`
	ActorUsername string    `json:"actor_username"`
	Action        string    `json:"action"`
	Target        string    `json:"target"`
	OldValue      string    `json:"old_value"`
	NewValue      string    `json:"new_value"`
	CreatedAt     time.Time `json:"created_at"`
}

type Session struct {
	ID        uuid.UUID `json:"id"`
	UserID    uuid.UUID `json:"user_id"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	// Joined user data
	Username    string   `json:"username,omitempty"`
	Email       string   `json:"email,omitempty"`
	Name        string   `json:"name,omitempty"`
	RoleName    string   `json:"role_name,omitempty"`
	Permissions []string `json:"permissions,omitempty"`
	IsOwner     bool     `json:"is_owner,omitempty"`
}

type CartItem struct {
	ID        uuid.UUID `json:"id"`
	UserID    uuid.UUID `json:"user_id"`
	ItemID    uuid.UUID `json:"item_id"`
	Quantity  int       `json:"quantity"`
	CreatedAt time.Time `json:"created_at"`
	// Joined item data
	ItemName      string  `json:"item_name,omitempty"`
	ItemPrice     float64 `json:"item_price,omitempty"`
	ItemImageLink string  `json:"item_image_link,omitempty"`
	ItemPromo     bool    `json:"item_promo,omitempty"`
}

type StoreMap struct {
	ID        uuid.UUID `json:"id"`
	StoreID   string    `json:"store_id"`
	MapWidth  int       `json:"map_width"`
	MapHeight int       `json:"map_height"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Aisle struct {
	ID          uuid.UUID      `json:"id"`
	StoreMapID  uuid.UUID      `json:"store_map_id"`
	CoordinateX int            `json:"coordinate_x"`
	CoordinateY int            `json:"coordinate_y"`
	Label       sql.NullString `json:"label"`
	CreatedAt   time.Time      `json:"created_at"`
}

type Wall struct {
	ID          uuid.UUID `json:"id"`
	StoreMapID  uuid.UUID `json:"store_map_id"`
	CoordinateX int       `json:"coordinate_x"`
	CoordinateY int       `json:"coordinate_y"`
	CreatedAt   time.Time `json:"created_at"`
}

type Recipe struct {
	ID        uuid.UUID `json:"id"`
	ItemID    uuid.UUID `json:"item_id"`
	Feeds     int       `json:"feeds"`
	CreatedAt time.Time `json:"created_at"`
	// Embedded item
	Item *Item `json:"item,omitempty"`
}

type RecipeIngredient struct {
	ID               uuid.UUID `json:"id"`
	RecipeID         uuid.UUID `json:"recipe_id"`
	IngredientItemID uuid.UUID `json:"ingredient_item_id"`
	Quantity         float64   `json:"quantity"`
	CreatedAt        time.Time `json:"created_at"`
	// Embedded ingredient item
	Item *Item `json:"item,omitempty"`
}

// View models for templates
type CartSummary struct {
	Items    []CartItem `json:"items"`
	Subtotal float64    `json:"subtotal"`
	Tax      float64    `json:"tax"`
	Total    float64    `json:"total"`
	Count    int        `json:"count"`
}

type DashboardStats struct {
	TotalItems    int64 `json:"total_items"`
	PromoItems    int64 `json:"promo_items"`
	LowStockItems int64 `json:"low_stock_items"`
	TotalUsers    int64 `json:"total_users"`
}

type MapData struct {
	StoreMap *StoreMap `json:"store_map"`
	Aisles   []Aisle   `json:"aisles"`
	Walls    []Wall    `json:"walls"`
}

type Device struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	HasNotch   bool   `json:"has_notch"`
	HasHomeBar bool   `json:"has_home_bar"`
}

var PreviewDevices = []Device{
	{ID: "iphone-se", Name: "iPhone SE", Width: 375, Height: 667, HasNotch: false, HasHomeBar: false},
	{ID: "iphone-14", Name: "iPhone 14", Width: 390, Height: 844, HasNotch: true, HasHomeBar: true},
	{ID: "iphone-14-pro-max", Name: "iPhone 14 Pro Max", Width: 430, Height: 932, HasNotch: true, HasHomeBar: true},
	{ID: "pixel-7", Name: "Pixel 7", Width: 412, Height: 915, HasNotch: false, HasHomeBar: false},
	{ID: "galaxy-s23", Name: "Galaxy S23", Width: 360, Height: 780, HasNotch: false, HasHomeBar: false},
	{ID: "ipad-mini", Name: "iPad Mini", Width: 744, Height: 1133, HasNotch: false, HasHomeBar: true},
	{ID: "ipad-pro-11", Name: "iPad Pro 11\"", Width: 834, Height: 1194, HasNotch: false, HasHomeBar: true},
	{ID: "ipad-pro-12", Name: "iPad Pro 12.9\"", Width: 1024, Height: 1366, HasNotch: false, HasHomeBar: true},
}
