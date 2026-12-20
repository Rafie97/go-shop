package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/db"
	"github.com/rafa/go-shop/internal/guestid"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/router"
	"github.com/rafa/go-shop/internal/services"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("Invalid configuration: %v", err)
	}

	pool, err := db.Connect(cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer pool.Close()

	if err := db.Migrate(pool); err != nil {
		log.Fatalf("Failed to run migrations: %v", err)
	}

	svc := services.New(pool)
	promoted, err := svc.Setup.EnsureOwner(context.Background())
	if err != nil {
		log.Fatalf("Failed to check for an owner: %v", err)
	}
	if promoted != "" {
		log.Printf("No owner yet: the oldest enabled admin, %q, is now the owner.", promoted)
	}
	setupDone, err := svc.Setup.IsComplete(context.Background())
	if err != nil {
		log.Fatalf("Failed to check setup status: %v", err)
	}
	if !setupDone {
		log.Printf("First-run setup required: open /setup and enter this one-time setup code: %s", svc.Setup.Code())
	}
	h := handlers.New(svc, cfg, pool)

	guestKey, err := guestid.LoadOrCreate(context.Background(), pool)
	if err != nil {
		log.Fatalf("Failed to load guest cookie signing key: %v", err)
	}
	// Staff device cookies use a key derived from the same persisted secret
	// with a different purpose, so neither cookie verifies as the other.
	h.Auth.Devices = auth.NewDeviceCookies(guestKey, cfg.SecureCookies())
	r := router.New(h, guestid.New(guestKey, cfg.SecureCookies()))

	// Prune expired sessions at startup and once a day after that.
	cleanupCtx, stopCleanup := context.WithCancel(context.Background())
	defer stopCleanup()
	h.Auth.LoginGuard.StartJanitor(cleanupCtx, time.Minute)
	h.PublicPosts.StartJanitor(cleanupCtx, time.Minute)
	h.ReviewPosts.StartJanitor(cleanupCtx, time.Minute)
	h.OrderPosts.StartJanitor(cleanupCtx, time.Minute)
	go func() {
		prune := func() {
			if err := h.Auth.Sessions.Cleanup(cleanupCtx); err != nil && cleanupCtx.Err() == nil {
				log.Printf("session cleanup: %v", err)
			}
		}
		prune()
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-cleanupCtx.Done():
				return
			case <-ticker.C:
				prune()
			}
		}
	}()

	srv := &http.Server{
		Addr:         cfg.ListenAddr,
		Handler:      r,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	go func() {
		log.Printf("Server starting on %s", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server error: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	stopCleanup()

	log.Println("Shutting down server...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		log.Fatalf("Server forced to shutdown: %v", err)
	}

	log.Println("Server stopped")
}
