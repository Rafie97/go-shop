package main

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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
	if len(os.Args) > 1 && os.Args[1] == "reset-owner" {
		if err := runResetOwner(cfg, pool); err != nil {
			log.Fatalf("reset-owner: %v", err)
		}
		return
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
	h.Auth.SetAppKey(guestKey)
	r := router.New(h, guestid.New(guestKey, cfg.SecureCookies()))

	// Prune expired sessions at startup and once a day after that.
	cleanupCtx, stopCleanup := context.WithCancel(context.Background())
	defer stopCleanup()
	h.Auth.LoginGuard.StartJanitor(cleanupCtx, time.Minute)
	h.PublicPosts.StartJanitor(cleanupCtx, time.Minute)
	h.ReviewPosts.StartJanitor(cleanupCtx, time.Minute)
	h.OrderPosts.StartJanitor(cleanupCtx, time.Minute)
	// Check pending Lightning invoices in the background until shutdown.
	go svc.Payments.StartPoller(cleanupCtx)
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

// runResetOwner prints a one-time link that lets the owner set a new password
// and link a new authenticator app (for a lost phone or forgotten password).
func runResetOwner(cfg *config.Config, pool *pgxpool.Pool) error {
	key, err := guestid.LoadOrCreate(context.Background(), pool)
	if err != nil {
		return err
	}
	a := auth.New(pool, cfg.SessionExpiry)
	a.SetAppKey(key)
	token, username, expiresAt, err := a.CreateOwnerReset(context.Background(), time.Now())
	if err != nil {
		return err
	}
	fmt.Printf("One-time reset link for the owner %q (expires %s):\n%s/reset-owner#%s\n",
		username, expiresAt.UTC().Format(time.RFC3339), resetOwnerLinkBase(cfg), token)
	return nil
}

func resetOwnerLinkBase(cfg *config.Config) string {
	if base := cfg.PublicURLString(); base != "" {
		return strings.TrimRight(base, "/")
	}
	port := "8080"
	if _, p, err := net.SplitHostPort(cfg.ListenAddr); err == nil && p != "" {
		port = p
	}
	return "http://localhost:" + port
}
