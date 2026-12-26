package services

import (
	"context"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/lightning"
)

// RequireOwner checks whether actorID is currently an enabled owner. It is
// used before reading a test payment or rendering a page for an owner action;
// the write itself checks ownership again inside its transaction.
func (s *BitcoinService) RequireOwner(ctx context.Context, actorID uuid.UUID) error {
	var isOwner bool
	err := s.pool.QueryRow(ctx,
		`SELECT is_owner FROM users WHERE id = $1 AND NOT disabled`, actorID).Scan(&isOwner)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrForbidden
	}
	if err != nil {
		return err
	}
	if !isOwner {
		return ErrOwnerOnly
	}
	return nil
}

// SetAddress stores a new Lightning address. The address must pass a new test
// payment before shoppers see "Pay with bitcoin" again; replacing a verified
// address starts the 7-day admin banner. Re-submitting the same address with
// an address version changes nothing; legacy settings without a version
// recover by recording a fresh version and clearing verified/enabled.
func (s *BitcoinService) SetAddress(ctx context.Context, actorID uuid.UUID, address string) (*BitcoinSettings, error) {
	address = strings.TrimSpace(address)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return nil, err
	}
	actor, err := requireOwnerTx(ctx, tx, actorID)
	if err != nil {
		return nil, err
	}
	if _, err := lightning.AddressURL(address, "https"); err != nil {
		return nil, ErrBitcoinAddress
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-bitcoin'))`); err != nil {
		return nil, err
	}
	current, err := readBitcoinRows(ctx, tx)
	if err != nil {
		return nil, err
	}
	if current.Address == address && current.AddressAt != nil {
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
	action := ActivityBitcoinAddressSet
	if current.Address != "" {
		action = ActivityBitcoinAddressChanged
	}
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: action, Target: "bitcoin", OldValue: current.Address, NewValue: address,
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.Get(ctx)
}

// ConfirmTest records that the owner says the test payment arrived. The
// payment must be a paid test invoice (no order) for the current address.
// Bitcoin is then on: the verified address passed its test.
func (s *BitcoinService) ConfirmTest(ctx context.Context, actorID uuid.UUID, payment *Payment) error {
	if payment == nil || payment.OrderID != nil || payment.Status != PaymentPaid {
		return ErrBitcoinTestPayment
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return err
	}
	actor, err := requireOwnerTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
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
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: ActivityBitcoinTest, Target: "bitcoin", NewValue: payment.Address,
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

var errBitcoinOffAudit = errors.New("recording the emergency stop failed")

// EmergencyOff turns bitcoin off at once, keeping the address and its test.
// When the audit entry cannot be written, the stop still turns bitcoin off
// after re-checking the actor's permission, so an audit problem never keeps
// shoppers paying by bitcoin.
func (s *BitcoinService) EmergencyOff(ctx context.Context, actorID uuid.UUID) error {
	err := s.emergencyOffTx(ctx, actorID, true)
	if errors.Is(err, errBitcoinOffAudit) {
		return s.emergencyOffTx(ctx, actorID, false)
	}
	return err
}

func (s *BitcoinService) emergencyOffTx(ctx context.Context, actorID uuid.UUID, audit bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return err
	}
	actor, err := loadActorTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	if !auth.HasPermission(actor.IsOwner, actor.Perms, auth.PermBitcoinOff) {
		return ErrForbidden
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-bitcoin'))`); err != nil {
		return err
	}
	if _, err := readBitcoinRows(ctx, tx); err != nil {
		return err
	}
	if err := setSetting(ctx, tx, settingBitcoinEnabled, "0"); err != nil {
		return err
	}
	if audit {
		if err := recordActivity(ctx, tx, ActivityEntryInput{
			ActorID: actor.ID, ActorUsername: actor.Username,
			Action: ActivityBitcoinOff, Target: "bitcoin",
		}); err != nil {
			_ = tx.Rollback(ctx)
			log.Printf("services: logging bitcoin emergency stop: %v", err)
			return errBitcoinOffAudit
		}
	}
	return tx.Commit(ctx)
}

// TurnOn turns bitcoin back on after an emergency stop. The address must have
// passed its test.
func (s *BitcoinService) TurnOn(ctx context.Context, actorID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-staff'))`); err != nil {
		return err
	}
	actor, err := requireOwnerTx(ctx, tx, actorID)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-bitcoin'))`); err != nil {
		return err
	}
	current, err := readBitcoinRows(ctx, tx)
	if err != nil {
		return err
	}
	if current.Address == "" || current.AddressAt == nil || !current.Verified {
		return ErrBitcoinNotTested
	}
	if err := setSetting(ctx, tx, settingBitcoinEnabled, "1"); err != nil {
		return err
	}
	if err := recordActivity(ctx, tx, ActivityEntryInput{
		ActorID: actor.ID, ActorUsername: actor.Username,
		Action: ActivityBitcoinOn, Target: "bitcoin",
	}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
