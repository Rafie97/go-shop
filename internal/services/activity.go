package services

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rafa/go-shop/internal/models"
)

// Action names recorded in activity_log. Add new ones here so the activity
// page can give each a label.
const (
	ActivityRoleCreate            = "role.create"
	ActivityRoleUpdate            = "role.update"
	ActivityRoleDelete            = "role.delete"
	ActivityOwnerTransfer         = "owner.transfer"
	ActivityOwnerPromote          = "owner.promote"
	ActivityStaffCreate           = "staff.create"
	ActivityStaffRole             = "staff.role"
	ActivityStaffPasswordReset    = "staff.password_reset"
	ActivityStaffPasswordChange   = "staff.password_change"
	ActivityStaffDisable          = "staff.disable"
	ActivityStaffEnable           = "staff.enable"
	ActivityItemCreate            = "item.create"
	ActivityItemPrice             = "item.price"
	ActivityBitcoinAddressSet     = "bitcoin.address.set"
	ActivityBitcoinAddressChanged = "bitcoin.address.changed"
	ActivityBitcoinTest           = "bitcoin.test"
	ActivityBitcoinOn             = "bitcoin.on"
	ActivityBitcoinOff            = "bitcoin.off"
)

// ActivityPageSize is how many entries the activity page shows at once.
const ActivityPageSize = 25

// ActivityService reads and appends the audit trail. It has no update or
// delete methods: entries cannot be changed from the app.
type ActivityService struct {
	pool *pgxpool.Pool
}

func NewActivityService(pool *pgxpool.Pool) *ActivityService {
	return &ActivityService{pool: pool}
}

// ActivityEntryInput is one row to append. Callers never put secrets,
// passwords or tokens in it.
type ActivityEntryInput struct {
	ActorID       uuid.UUID
	ActorUsername string
	Action        string
	Target        string
	OldValue      string
	NewValue      string
}

type activityExecer interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// recordActivity appends one entry through q (a pool or transaction), so a
// change and its log entry commit together.
func recordActivity(ctx context.Context, q activityExecer, e ActivityEntryInput) error {
	var actorID any
	if e.ActorID != uuid.Nil {
		actorID = e.ActorID
	}
	_, err := q.Exec(ctx, `
		INSERT INTO activity_log (actor_id, actor_username, action, target, old_value, new_value)
		VALUES ($1, $2, $3, $4, $5, $6)
	`, actorID, e.ActorUsername, e.Action, e.Target, e.OldValue, e.NewValue)
	return err
}

// Log appends one entry outside a transaction.
func (s *ActivityService) Log(ctx context.Context, e ActivityEntryInput) error {
	return recordActivity(ctx, s.pool, e)
}

// ListPage returns entries newest first and the total count.
func (s *ActivityService) ListPage(ctx context.Context, limit, offset int) ([]models.ActivityEntry, int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM activity_log`).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, COALESCE(actor_id, '00000000-0000-0000-0000-000000000000'::uuid),
		       actor_username, action, target, old_value, new_value, created_at
		FROM activity_log
		ORDER BY created_at DESC, id DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	entries := make([]models.ActivityEntry, 0, limit)
	for rows.Next() {
		var e models.ActivityEntry
		if err := rows.Scan(&e.ID, &e.ActorID, &e.ActorUsername, &e.Action, &e.Target, &e.OldValue, &e.NewValue, &e.CreatedAt); err != nil {
			return nil, 0, err
		}
		entries = append(entries, e)
	}
	return entries, total, rows.Err()
}
