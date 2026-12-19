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
