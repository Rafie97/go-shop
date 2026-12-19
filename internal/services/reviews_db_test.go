package services_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

func TestForItemShowsOwnPendingReviewOnlyToAuthor(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)

	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Barcode: "9990003"})
	if err != nil {
		t.Fatal(err)
	}

	authorA := uuid.New()
	authorB := uuid.New()
	approvedAuthor := uuid.New()

	// One approved review (rating 5) and two pending ones (ratings 1 and 2).
	if err := svc.Reviews.Upsert(ctx, item.ID, approvedAuthor, "Approved", 5, "Lovely"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reviews.Upsert(ctx, item.ID, authorA, "Alice", 1, "Pending A"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reviews.Upsert(ctx, item.ID, authorB, "Bob", 2, "Pending B"); err != nil {
		t.Fatal(err)
	}

	list, err := svc.Reviews.ListAll(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("ListAll = %v, err = %v", list, err)
	}
	var approvedID uuid.UUID
	var approvedUpdatedAt time.Time
	for _, m := range list {
		if m.Review.ReviewerID == approvedAuthor {
			approvedID = m.Review.ID
			approvedUpdatedAt = m.Review.UpdatedAt
		}
	}
	if err := svc.Reviews.Approve(ctx, approvedID, approvedUpdatedAt); err != nil {
		t.Fatal(err)
	}

	// Author A sees only the approved review plus their own pending one.
	summary, err := svc.Reviews.ForItem(ctx, item.ID, authorA)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Mine == nil || summary.Mine.Approved || summary.Mine.ReviewText != "Pending A" {
		t.Fatalf("Mine = %+v, want own pending review", summary.Mine)
	}
	if len(summary.Reviews) != 1 || summary.Reviews[0].ReviewText != "Lovely" {
		t.Fatalf("Reviews = %+v, want only the approved review", summary.Reviews)
	}
	if summary.Count != 1 || summary.Average != 5 {
		t.Fatalf("Count=%d Average=%v, want 1 and 5", summary.Count, summary.Average)
	}

	// A visitor (no guest id) does not see any pending review.
	anon, err := svc.Reviews.ForItem(ctx, item.ID, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	if anon.Mine != nil || len(anon.Reviews) != 1 {
		t.Fatalf("anonymous view leaked pending review: %+v", anon)
	}

	// Author B sees their own pending review, not A's.
	bob, err := svc.Reviews.ForItem(ctx, item.ID, authorB)
	if err != nil {
		t.Fatal(err)
	}
	if bob.Mine == nil || bob.Mine.ReviewText != "Pending B" || len(bob.Reviews) != 1 {
		t.Fatalf("author B view = %+v", bob)
	}
}

func TestApproveRequiresCurrentVersion(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)

	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Barcode: "9990001"})
	if err != nil {
		t.Fatal(err)
	}
	author := uuid.New()
	if err := svc.Reviews.Upsert(ctx, item.ID, author, "Shopper", 5, "Great beans"); err != nil {
		t.Fatal(err)
	}

	list, err := svc.Reviews.ListAll(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListAll = %v, err = %v", list, err)
	}
	seen := list[0].Review
	if seen.Approved {
		t.Fatal("new review should be pending")
	}

	// The author edits the review, which changes updated_at.
	time.Sleep(10 * time.Millisecond)
	if err := svc.Reviews.Upsert(ctx, item.ID, author, "Shopper", 4, "Edited"); err != nil {
		t.Fatal(err)
	}

	// Approving the version staff saw must be refused.
	if err := svc.Reviews.Approve(ctx, seen.ID, seen.UpdatedAt); !errors.Is(err, services.ErrReviewChanged) {
		t.Fatalf("stale approve err = %v, want ErrReviewChanged", err)
	}
	list, _ = svc.Reviews.ListAll(ctx)
	if list[0].Review.Approved {
		t.Fatal("stale approve should not publish the review")
	}

	// Approving the current version succeeds.
	current := list[0].Review
	if err := svc.Reviews.Approve(ctx, current.ID, current.UpdatedAt); err != nil {
		t.Fatalf("current approve: %v", err)
	}
	list, _ = svc.Reviews.ListAll(ctx)
	if !list[0].Review.Approved {
		t.Fatal("review should be approved")
	}

	if err := svc.Reviews.Approve(ctx, uuid.New(), current.UpdatedAt); !errors.Is(err, services.ErrReviewNotFound) {
		t.Fatalf("unknown review err = %v, want ErrReviewNotFound", err)
	}
}
