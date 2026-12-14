package services

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ReviewsService struct {
	pool *pgxpool.Pool
}

func NewReviewsService(pool *pgxpool.Pool) *ReviewsService {
	return &ReviewsService{pool: pool}
}

type Review struct {
	ID               uuid.UUID
	ItemID           uuid.UUID
	ReviewerID       uuid.UUID
	ReviewerName     string
	ReviewText       string
	Rating           int
	CreatedAt        time.Time
	UpdatedAt        time.Time
	VerifiedPurchase bool
}

type ReviewSummary struct {
	Reviews []Review
	Average float64 // 0 when there are no reviews
	Count   int
	Mine    *Review // the signed-in user's review, if any
}

// ForItem returns all reviews for itemID, newest first. If userID is not
// uuid.Nil, Mine is set to that user's review.
func (s *ReviewsService) ForItem(ctx context.Context, itemID, userID uuid.UUID) (*ReviewSummary, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id, r.item_id, r.reviewer_id, COALESCE(r.reviewer_name, ''),
		       COALESCE(r.review_text, ''), COALESCE(r.rating, 0), r.created_at, r.updated_at,
		       EXISTS (
			       SELECT 1 FROM receipt_items ri
			       JOIN receipts rc ON rc.id = ri.receipt_id
			       WHERE rc.user_id = r.reviewer_id AND ri.item_id = r.item_id
		       ) AS verified_purchase
		FROM reviews r
		WHERE r.item_id = $1
		ORDER BY r.created_at DESC
	`, itemID)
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
			&review.ReviewText, &review.Rating, &review.CreatedAt, &review.UpdatedAt,
			&review.VerifiedPurchase,
		)
		if err != nil {
			return nil, err
		}
		if reviewerID.Valid {
			review.ReviewerID = reviewerID.UUID
		}
		summary.Reviews = append(summary.Reviews, review)
		if review.Rating > 0 {
			ratingSum += review.Rating
			ratingCount++
		}
		if userID != uuid.Nil && review.ReviewerID == userID {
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

// Upsert creates or replaces the user's review for itemID.
func (s *ReviewsService) Upsert(ctx context.Context, itemID, userID uuid.UUID, reviewerName string, rating int, text string) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO reviews (item_id, reviewer_id, reviewer_name, review_text, rating)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (item_id, reviewer_id) DO UPDATE SET
			rating = EXCLUDED.rating,
			review_text = EXCLUDED.review_text,
			reviewer_name = EXCLUDED.reviewer_name,
			updated_at = NOW()
	`, itemID, userID, reviewerName, text, rating)
	return err
}
