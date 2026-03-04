package config

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"
)

type Config struct {
	ListenAddr     string
	DatabaseURL    string
	SessionSecret  []byte
	SessionExpiry  time.Duration
	StaticDir      string
	DataDir        string
	IsDevelopment  bool
	TaxRate        float64
}

func Load() *Config {
	dataDir := getEnv("DATA_DIR", "/var/lib/go-shop")
	isDev := getEnv("ENV", "development") == "development"

	// Get session secret from environment (set by NixOS module) or auto-generate
	var secret []byte
	if envSecret := os.Getenv("SESSION_SECRET"); envSecret != "" {
		secret = []byte(envSecret)
	} else if isDev {
		secret = []byte("dev-secret-do-not-use-in-production")
	} else {
		// Fallback: auto-generate and persist (for non-NixOS deployments)
		secret = loadOrCreateSecret(dataDir)
	}

	return &Config{
		ListenAddr:    getEnv("LISTEN_ADDR", ":8080"),
		DatabaseURL:   getEnv("DATABASE_URL", "host=/run/postgresql dbname=goshop sslmode=disable"),
		SessionSecret: secret,
		SessionExpiry: 7 * 24 * time.Hour,
		StaticDir:     getEnv("STATIC_DIR", "static"),
		DataDir:       dataDir,
		IsDevelopment: isDev,
		TaxRate:       0.0825, // 8.25% tax
	}
}

func getEnv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

// loadOrCreateSecret loads the session secret from disk, or creates one if it doesn't exist
func loadOrCreateSecret(dataDir string) []byte {
	secretPath := filepath.Join(dataDir, "session.key")

	// Try to read existing secret
	if data, err := os.ReadFile(secretPath); err == nil && len(data) >= 32 {
		return data
	}

	// Generate new 32-byte random secret
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		// Fallback to hex-encoded random if crypto/rand fails
		secret = []byte(generateFallbackSecret())
	}

	// Persist to disk (ignore errors - will regenerate next time)
	_ = os.MkdirAll(dataDir, 0700)
	_ = os.WriteFile(secretPath, secret, 0600)

	return secret
}

func generateFallbackSecret() string {
	b := make([]byte, 32)
	rand.Read(b)
	return hex.EncodeToString(b)
}
