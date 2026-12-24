package handlers

import (
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/handlers/admin"
	"github.com/rafa/go-shop/internal/handlers/api"
	"github.com/rafa/go-shop/internal/handlers/pages"
	"github.com/rafa/go-shop/internal/handlers/partials"
	"github.com/rafa/go-shop/internal/ratelimit"
	"github.com/rafa/go-shop/internal/services"
)

type Handlers struct {
	Services    *services.Services
	Auth        *auth.Auth
	Config      *config.Config
	Pages       *pages.Handler
	Admin       *admin.Handler
	Partials    *partials.Handler
	API         *api.Handler
	PublicPosts  *ratelimit.Combo
	ReviewPosts  *ratelimit.Combo
	OrderPosts   *ratelimit.Combo
	PaymentPosts *ratelimit.Combo
}

func New(svc *services.Services, cfg *config.Config, pool *pgxpool.Pool) *Handlers {
	authHandler := auth.New(pool, cfg.SessionExpiry)

	return &Handlers{
		Services:    svc,
		Auth:        authHandler,
		Config:      cfg,
		Pages:       pages.New(svc, authHandler, cfg),
		Admin:       admin.New(svc, authHandler, cfg),
		Partials:    partials.New(svc, authHandler, cfg),
		API:         api.New(svc, authHandler, cfg),
		PublicPosts: ratelimit.NewCombo(cfg.RateLimits.PublicPostPerGuest, cfg.RateLimits.PublicPostPerIP, time.Minute),
		ReviewPosts: ratelimit.NewCombo(cfg.RateLimits.ReviewPerGuest, cfg.RateLimits.ReviewPerIP, time.Minute),
		OrderPosts:   ratelimit.NewCombo(cfg.RateLimits.OrderPerGuest, cfg.RateLimits.OrderPerIP, time.Minute),
		PaymentPosts: ratelimit.NewCombo(cfg.RateLimits.OrderPerGuest, cfg.RateLimits.OrderPerIP, time.Minute),
	}
}
