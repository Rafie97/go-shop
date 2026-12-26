package services

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// app_settings keys for the owner's Lightning address.
const (
	settingBitcoinAddress    = "bitcoin_address"
	settingBitcoinAddressAt  = "bitcoin_address_at"
	settingBitcoinVerified   = "bitcoin_verified"
	settingBitcoinEnabled    = "bitcoin_enabled"
	settingBitcoinVerifiedAt = "bitcoin_verified_at"
	settingBitcoinChangedAt  = "bitcoin_changed_at"
)

// BitcoinBannerWindow is how long every admin sees "address changed" after a
// verified address is replaced.
const BitcoinBannerWindow = 7 * 24 * time.Hour

var (
	ErrBitcoinAddress     = errors.New("that is not a valid Lightning address")
	ErrBitcoinNotReady    = errors.New("bitcoin is not ready")
	ErrBitcoinNotTested   = errors.New("the address has not passed its test payment")
	ErrBitcoinTestPayment = errors.New("that payment is not a paid test invoice")
)

// BitcoinSettings is the owner's Lightning address state. Shoppers may pay
// only when Enabled and Verified are both true for the current address.
// AddressAt is when the current address was saved; only a test invoice created
// after that moment can confirm it.
type BitcoinSettings struct {
	Address    string
	AddressAt  *time.Time
	Verified   bool
	Enabled    bool
	VerifiedAt *time.Time
	ChangedAt  *time.Time
}

// Ready reports whether shoppers may pay with bitcoin using this settings
// snapshot.
func (s *BitcoinSettings) Ready() bool {
	return s.Address != "" && s.AddressAt != nil && s.Verified && s.Enabled
}

// ChangedRecently reports whether a verified address was replaced within the
// banner window, so every admin keeps seeing the warning for 7 days.
func (s *BitcoinSettings) ChangedRecently(now time.Time) bool {
	return s.ChangedAt != nil && now.Sub(*s.ChangedAt) < BitcoinBannerWindow
}

// BitcoinService stores the owner's address and the test state in
// app_settings.
type BitcoinService struct {
	pool *pgxpool.Pool
	Now  func() time.Time
}

func NewBitcoinService(pool *pgxpool.Pool) *BitcoinService {
	return &BitcoinService{pool: pool, Now: time.Now}
}

func (s *BitcoinService) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

type rowQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func readBitcoinRows(ctx context.Context, q rowQuerier) (*BitcoinSettings, error) {
	rows, err := q.Query(ctx, `SELECT key, COALESCE(value, '') FROM app_settings WHERE key LIKE 'bitcoin_%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := map[string]string{}
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		values[key] = value
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	settings := &BitcoinSettings{
		Address:  values[settingBitcoinAddress],
		Verified: values[settingBitcoinVerified] == "1",
		Enabled:  values[settingBitcoinEnabled] == "1",
	}
	if parsed, err := time.Parse(time.RFC3339Nano, values[settingBitcoinAddressAt]); err == nil {
		settings.AddressAt = &parsed
	}
	if parsed, err := time.Parse(time.RFC3339, values[settingBitcoinVerifiedAt]); err == nil {
		settings.VerifiedAt = &parsed
	}
	if parsed, err := time.Parse(time.RFC3339, values[settingBitcoinChangedAt]); err == nil {
		settings.ChangedAt = &parsed
	}
	return settings, nil
}

func (s *BitcoinService) Get(ctx context.Context) (*BitcoinSettings, error) {
	return readBitcoinRows(ctx, s.pool)
}

// Ready reports whether shoppers can pay by bitcoin right now.
func (s *BitcoinService) Ready(ctx context.Context) bool {
	settings, err := s.Get(ctx)
	return err == nil && settings.Ready()
}

type execQuerier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgx.Tx, error)
}

func setSetting(ctx context.Context, tx pgx.Tx, key, value string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()`, key, value)
	return err
}
