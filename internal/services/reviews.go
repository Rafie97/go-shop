package services

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrReviewNotFound     = errors.New("review not found")
	ErrReviewChanged      = errors.New("review changed since it was loaded")
	ErrTooManyPending     = errors.New("too many pending reviews")
)

const (
	// MaxPendingReviews caps how many unapproved reviews can exist at once so
	// strangers on the LAN cannot fill the moderation queue without bound.
	MaxPendingReviews = 100
	// ModerationPageSize is the number of reviews shown per admin page.
	ModerationPageSize = 25
)

type ReviewsService struct {
	pool *pgxpool.Pool
}

func NewReviewsService(pool *pgxpool.Pool) *ReviewsService {
	return &ReviewsService{pool: pool}
}

type Review struct {
	ID           uuid.UUID
	ItemID       uuid.UUID
	ReviewerID   uuid.UUID
	ReviewerName string
	ReviewText   string
	Rating       int
	Approved     bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ModerationReview is a review joined with its item's name for the admin
// moderation page.
type ModerationReview struct {
	Review   Review
	ItemName string
}

type ReviewSummary struct {
	Reviews []Review
	Average float64 // 0 when there are no reviews
	Count   int
	Mine    *Review // the browser's own review, if any
}

// ForItem returns all reviews for itemID, newest first. mineID is the guest id
// stored in the browser's localStorage; when it matches a review's author,
// Mine is set so the form can offer an update.
func (s *ReviewsService) ForItem(ctx context.Context, itemID, mineID uuid.UUID) (*ReviewSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.item_id, r.reviewer_id, COALESCE(r.reviewer_name, ''),
		       COALESCE(r.review_text, ''), COALESCE(r.rating, 0), r.approved, r.created_at, r.updated_at
		FROM reviews r
		WHERE r.item_id = $1 AND (r.approved OR r.reviewer_id = $2)
		ORDER BY r.created_at DESC
	`, itemID, mineID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	summary := &ReviewSummary{}
	var ratingSum, ratingCount int

	for rows.Next() {
		var review Review
		var reviewerID uuid.NullUUID
		err := rows.Scan(
			&review.ID, &review.ItemID, &reviewerID, &review.ReviewerName,
			&review.ReviewText, &review.Rating, &review.Approved, &review.CreatedAt, &review.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}
		if reviewerID.Valid {
			review.ReviewerID = reviewerID.UUID
		}
		// Pending reviews are visible only to their author and never count
		// towards the public list or average.
		if review.Approved {
			summary.Reviews = append(summary.Reviews, review)
			if review.Rating > 0 {
				ratingSum += review.Rating
				ratingCount++
			}
		}
		if mineID != uuid.Nil && review.ReviewerID == mineID {
			mine := review
			summary.Mine = &mine
		}
	}

	summary.Count = len(summary.Reviews)
	if ratingCount > 0 {
		summary.Average = float64(ratingSum) / float64(ratingCount)
	}
	return summary, nil
}

// Upsert creates or replaces the review authorID left for itemID. authorID is
// the browser-local guest id, so reviews stay editable from that browser only.
// New and edited reviews start hidden (approved = FALSE) until staff approve
// them. The number of pending reviews is capped; editing one's own pending
// review does not count as a new one.
func (s *ReviewsService) Upsert(ctx context.Context, itemID, authorID uuid.UUID, reviewerName string, rating int, text string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('go-shop-reviews'))`); err != nil {
		return err
	}

	var wasPending bool
	err = tx.QueryRow(ctx, `SELECT NOT approved FROM reviews WHERE item_id = $1 AND reviewer_id = $2`, itemID, authorID).Scan(&wasPending)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	if !wasPending {
		var pending int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM reviews WHERE NOT approved`).Scan(&pending); err != nil {
			return err
		}
		if pending >= MaxPendingReviews {
			return ErrTooManyPending
		}
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO reviews (item_id, reviewer_id, reviewer_name, review_text, rating, approved)
		VALUES ($1, $2, $3, $4, $5, FALSE)
		ON CONFLICT (item_id, reviewer_id) DO UPDATE SET
			rating = EXCLUDED.rating,
			review_text = EXCLUDED.review_text,
			reviewer_name = EXCLUDED.reviewer_name,
			approved = FALSE,
			updated_at = NOW()
	`, itemID, authorID, reviewerName, text, rating); err != nil {
		return err
	}

	return tx.Commit(ctx)
}

// ListPage returns one page of reviews for moderation (pending first, newest
// first) plus the total number of reviews.
func (s *ReviewsService) ListPage(ctx context.Context, limit, offset int) ([]ModerationReview, int, error) {
	if limit <= 0 {
		limit = ModerationPageSize
	}
	if offset < 0 {
		offset = 0
	}

	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*) FROM reviews`).Scan(&total); err != nil {
		return nil, 0, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.item_id, r.reviewer_id, COALESCE(r.reviewer_name, ''),
		       COALESCE(r.review_text, ''), COALESCE(r.rating, 0), r.approved, r.created_at, r.updated_at,
		       i.name
		FROM reviews r
		JOIN items i ON i.id = r.item_id
		ORDER BY r.approved ASC, r.created_at DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var out []ModerationReview
	for rows.Next() {
		var m ModerationReview
		var reviewerID uuid.NullUUID
		if err := rows.Scan(
			&m.Review.ID, &m.Review.ItemID, &reviewerID, &m.Review.ReviewerName,
			&m.Review.ReviewText, &m.Review.Rating, &m.Review.Approved,
			&m.Review.CreatedAt, &m.Review.UpdatedAt, &m.ItemName,
		); err != nil {
			return nil, 0, err
		}
		if reviewerID.Valid {
			m.Review.ReviewerID = reviewerID.UUID
		}
		out = append(out, m)
	}
	return out, total, rows.Err()
}

// Approve publishes a review only if it is still the version staff saw. The
// caller passes the updated_at it rendered; a mismatch returns
// ErrReviewChanged so an edited review is never approved unseen.
func (s *ReviewsService) Approve(ctx context.Context, id uuid.UUID, updatedAt time.Time) error {
	tag, err := s.pool.Exec(ctx,
		`UPDATE reviews SET approved = TRUE, updated_at = NOW() WHERE id = $1 AND updated_at = $2`,
		id, updatedAt.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	var exists bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reviews WHERE id = $1)`, id).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return ErrReviewNotFound
	}
	return ErrReviewChanged
}

// Delete removes a review permanently.
func (s *ReviewsService) Delete(ctx context.Context, id uuid.UUID) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM reviews WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrReviewNotFound
	}
	return nil
}

// ReviewVersion identifies one review as staff saw it: its ID and the
// updated_at shown on the page.
type ReviewVersion struct {
	ID        uuid.UUID
	UpdatedAt time.Time
}

// MaxBulkReviewVersions bounds how many reviews one bulk request may name.
const MaxBulkReviewVersions = 1000

// PendingVersions returns the ID and version of every pending review (at most
// MaxBulkReviewVersions), for the "Delete all pending" form.
func (s *ReviewsService) PendingVersions(ctx context.Context) ([]ReviewVersion, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, updated_at FROM reviews WHERE NOT approved
		ORDER BY created_at DESC LIMIT $1
	`, MaxBulkReviewVersions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewVersion
	for rows.Next() {
		var v ReviewVersion
		if err := rows.Scan(&v.ID, &v.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// DeletePendingVersions deletes the named reviews only if each is still
// pending and unchanged (same updated_at) since staff loaded the page. It
// returns how many were deleted; the rest were approved, edited or already
// gone and are kept.
func (s *ReviewsService) DeletePendingVersions(ctx context.Context, versions []ReviewVersion) (int, error) {
	if len(versions) == 0 {
		return 0, nil
	}
	if len(versions) > MaxBulkReviewVersions {
		versions = versions[:MaxBulkReviewVersions]
	}
	ids := make([]uuid.UUID, len(versions))
	stamps := make([]time.Time, len(versions))
	for i, v := range versions {
		ids[i] = v.ID
		stamps[i] = v.UpdatedAt.UTC()
	}
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM reviews r
		USING unnest($1::uuid[], $2::timestamptz[]) AS v(id, updated_at)
		WHERE r.id = v.id AND r.updated_at = v.updated_at AND NOT r.approved
	`, ids, stamps)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
