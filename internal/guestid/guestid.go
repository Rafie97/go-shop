// Package guestid issues and verifies the server-signed guest cookie that
// gives each browser an anonymous, rate-limit-only identifier.
//
// The ID is not an identity or a security control: carts and receipts stay in
// localStorage, review authorship still uses the X-Guest-Id header, and a
// client that discards the cookie simply falls back to the per-IP limit.
package guestid

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/keys"
	"github.com/rafa/go-shop/internal/reqinfo"
)

const (
	// CookieName is the guest cookie name.
	CookieName = "goshop_guest"

	// settingsKey is the row in app_settings holding the hex-encoded HMAC key.
	settingsKey = "guest_cookie_key"

	keyBytes    = 32
	cookieMaxAge = 400 * 24 * 60 * 60 // 400 days (browser cap)
)

// LoadOrCreate returns the cookie signing key, generating and persisting it
// in app_settings the first time. Concurrent callers are serialised with an
// advisory lock so every process ends up with the same key.
func LoadOrCreate(ctx context.Context, pool *pgxpool.Pool) ([]byte, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-guest-key'))`); err != nil {
		return nil, err
	}

	var value string
	err = tx.QueryRow(ctx, `SELECT value FROM app_settings WHERE key = $1`, settingsKey).Scan(&value)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		key, genErr := newKey()
		if genErr != nil {
			return nil, genErr
		}
		if _, err := tx.Exec(ctx, `INSERT INTO app_settings (key, value) VALUES ($1, $2)`, settingsKey, hex.EncodeToString(key)); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, err
		}
		return key, nil
	case err != nil:
		return nil, err
	}

	key, decErr := hex.DecodeString(strings.TrimSpace(value))
	if decErr != nil || len(key) != keyBytes {
		// Self-heal a corrupt value rather than failing every request.
		key, err = newKey()
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE app_settings SET value = $2, updated_at = NOW() WHERE key = $1`, settingsKey, hex.EncodeToString(key)); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return key, nil
}

func newKey() ([]byte, error) {
	key := make([]byte, keyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

// Signer signs and verifies guest IDs.
type Signer struct {
	key    []byte
	secure bool
}

// New returns a signer whose key is derived from the persisted app key with
// the guest-cookie purpose (the staff device cookie uses another purpose).
func New(key []byte, secure bool) *Signer {
	return &Signer{key: keys.DeriveKey(key, keys.PurposeGuestCookie), secure: secure}
}

// NewID returns a fresh random guest ID.
func (s *Signer) NewID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return ""
	}
	return hex.EncodeToString(b)
}

// Sign returns "<id>.<hex hmac>".
func (s *Signer) Sign(id string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(id))
	return id + "." + hex.EncodeToString(mac.Sum(nil))
}

// Verify checks the signature and returns the guest ID.
func (s *Signer) Verify(value string) (string, bool) {
	idx := strings.LastIndexByte(value, '.')
	if idx <= 0 || idx == len(value)-1 {
		return "", false
	}
	id := value[:idx]
	sig, err := hex.DecodeString(value[idx+1:])
	if err != nil {
		return "", false
	}
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(id))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return "", false
	}
	return id, true
}

func skipIssue(path string) bool {
	return strings.HasPrefix(path, "/static/") || strings.HasPrefix(path, "/api/")
}

// Middleware attaches a valid guest ID to the request context. When the
// request has no valid cookie it sets a new signed cookie on the response but
// deliberately leaves the context without a guest ID, so the first request
// only counts against the per-IP limit.
func (s *Signer) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		valid := false
		if cookie, err := r.Cookie(CookieName); err == nil {
			if id, ok := s.Verify(cookie.Value); ok {
				ctx = reqinfo.WithGuestID(ctx, id)
				valid = true
			}
		}
		if !valid && !skipIssue(r.URL.Path) {
			if id := s.NewID(); id != "" {
				http.SetCookie(w, &http.Cookie{
					Name:     CookieName,
					Value:    s.Sign(id),
					Path:     "/",
					HttpOnly: true,
					SameSite: http.SameSiteLaxMode,
					Secure:   s.secure,
					MaxAge:   cookieMaxAge,
				})
			}
		}

		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
