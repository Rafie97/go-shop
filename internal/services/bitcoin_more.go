package services

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/lightning"
)

// SetAddress stores a new Lightning address. The address must pass a new test
// payment before shoppers see "Pay with bitcoin" again; replacing a verified
// address starts the 7-day admin banner. Re-submitting the same verified
// address changes nothing.
func (s *BitcoinService) SetAddress(ctx context.Context, address string) (*BitcoinSettings, error) {
	address = strings.TrimSpace(address)
	if _, err := lightning.AddressURL(address, "https"); err != nil {
		return nil, ErrBitcoinAddress
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-bitcoin'))`); err != nil {
		return nil, err
	}
	current, err := readBitcoinRows(ctx, tx)
	if err != nil {
		return nil, err
	}
	if current.Address == address {
		return current, nil
	}
	now := s.now()
	if err := setSetting(ctx, tx, settingBitcoinAddress, address); err != nil {
		return nil, err
	}
	// Microsecond precision, like Postgres timestamptz, so a test invoice made
	// right after the save is not counted as older than the address.
	if err := setSetting(ctx, tx, settingBitcoinAddressAt, now.UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)); err != nil {
		return nil, err
	}
	if err := setSetting(ctx, tx, settingBitcoinVerified, "0"); err != nil {
		return nil, err
	}
	if err := setSetting(ctx, tx, settingBitcoinEnabled, "0"); err != nil {
		return nil, err
	}
	if current.Verified {
		if err := setSetting(ctx, tx, settingBitcoinChangedAt, now.UTC().Format(time.RFC3339)); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.Get(ctx)
}

// ConfirmTest records that the owner says the test payment arrived. The
// payment must be a paid test invoice (no order) for the current address.
// Bitcoin is then on: the verified address passed its test.
func (s *BitcoinService) ConfirmTest(ctx context.Context, payment *Payment) error {
	if payment == nil || payment.OrderID != nil || payment.Status != PaymentPaid {
		return ErrBitcoinTestPayment
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-bitcoin'))`); err != nil {
		return err
	}
	current, err := readBitcoinRows(ctx, tx)
	if err != nil {
		return err
	}
	if current.Address == "" || current.Address != payment.Address {
		return ErrBitcoinAddress
	}
	// Only a test invoice made after the current address was saved counts, so
	// an old paid test cannot re-verify an address changed away and back.
	if current.AddressAt == nil || payment.CreatedAt.Before(*current.AddressAt) {
		return ErrBitcoinTestPayment
	}
	now := s.now()
	if err := setSetting(ctx, tx, settingBitcoinVerified, "1"); err != nil {
		return err
	}
	if err := setSetting(ctx, tx, settingBitcoinEnabled, "1"); err != nil {
		return err
	}
	if err := setSetting(ctx, tx, settingBitcoinVerifiedAt, now.UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// EmergencyOff turns bitcoin off at once, keeping the address and its test.
func (s *BitcoinService) EmergencyOff(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO app_settings (key, value, updated_at) VALUES ($1, '0', NOW())
		ON CONFLICT (key) DO UPDATE SET value = '0', updated_at = NOW()`, settingBitcoinEnabled)
	return err
}

// TurnOn turns bitcoin back on after an emergency stop. The address must have
// passed its test.
func (s *BitcoinService) TurnOn(ctx context.Context) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-bitcoin'))`); err != nil {
		return err
	}
	current, err := readBitcoinRows(ctx, tx)
	if err != nil {
		return err
	}
	if current.Address == "" || !current.Verified {
		return ErrBitcoinNotTested
	}
	if err := setSetting(ctx, tx, settingBitcoinEnabled, "1"); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

var _ = time.Now
var _ = pgx.ErrNoRows
