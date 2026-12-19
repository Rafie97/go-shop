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

	list, _, err := svc.Reviews.ListPage(ctx, 0, 0)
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

func TestUpsertCapsPendingReviews(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)

	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Barcode: "9990004"})
	if err != nil {
		t.Fatal(err)
	}

	_, err = pool.Exec(ctx, `
		INSERT INTO reviews (item_id, reviewer_id, reviewer_name, review_text, rating, approved)
		SELECT $1, gen_random_uuid(), 'Shopper', 'pending', 4, FALSE FROM generate_series(1, $2)
	`, item.ID, services.MaxPendingReviews)
	if err != nil {
		t.Fatal(err)
	}

	// A new author is refused while the pending queue is full.
	if err := svc.Reviews.Upsert(ctx, item.ID, uuid.New(), "New", 5, "Full"); !errors.Is(err, services.ErrTooManyPending) {
		t.Fatalf("full queue err = %v, want ErrTooManyPending", err)
	}

	// Editing an existing pending review is still allowed.
	var reviewer uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT reviewer_id FROM reviews WHERE item_id = $1 LIMIT 1`, item.ID).Scan(&reviewer); err != nil {
		t.Fatal(err)
	}
	if err := svc.Reviews.Upsert(ctx, item.ID, reviewer, "Shopper", 3, "Still pending"); err != nil {
		t.Fatalf("editing a pending review should be allowed: %v", err)
	}
}

func TestModerationListIsPaginated(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)

	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Barcode: "9990005"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := svc.Reviews.Upsert(ctx, item.ID, uuid.New(), "Shopper", 4, "review"); err != nil {
			t.Fatal(err)
		}
	}

	page1, total, err := svc.Reviews.ListPage(ctx, 2, 0)
	if err != nil || total != 5 || len(page1) != 2 {
		t.Fatalf("page1 len=%d total=%d err=%v", len(page1), total, err)
	}
	page2, total, err := svc.Reviews.ListPage(ctx, 2, 2)
	if err != nil || total != 5 || len(page2) != 2 {
		t.Fatalf("page2 len=%d total=%d err=%v", len(page2), total, err)
	}
	page3, total, err := svc.Reviews.ListPage(ctx, 2, 4)
	if err != nil || total != 5 || len(page3) != 1 {
		t.Fatalf("page3 len=%d total=%d err=%v", len(page3), total, err)
	}

	// Pages do not overlap.
	seen := map[uuid.UUID]bool{}
	for _, m := range append(append(page1, page2...), page3...) {
		if seen[m.Review.ID] {
			t.Fatalf("review %v appeared on more than one page", m.Review.ID)
		}
		seen[m.Review.ID] = true
	}
	if len(seen) != 5 {
		t.Fatalf("saw %d distinct reviews across pages, want 5", len(seen))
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

	list, _, err := svc.Reviews.ListPage(ctx, 0, 0)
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
	list, _, _ = svc.Reviews.ListPage(ctx, 0, 0)
	if list[0].Review.Approved {
		t.Fatal("stale approve should not publish the review")
	}

	// Approving the current version succeeds.
	current := list[0].Review
	if err := svc.Reviews.Approve(ctx, current.ID, current.UpdatedAt); err != nil {
		t.Fatalf("current approve: %v", err)
	}
	list, _, _ = svc.Reviews.ListPage(ctx, 0, 0)
	if !list[0].Review.Approved {
		t.Fatal("review should be approved")
	}

	if err := svc.Reviews.Approve(ctx, uuid.New(), current.UpdatedAt); !errors.Is(err, services.ErrReviewNotFound) {
		t.Fatalf("unknown review err = %v, want ErrReviewNotFound", err)
	}
}

func TestDeletePendingVersionsOnlyDeletesUnchangedPending(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)

	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Rice", Barcode: "9990010"})
	if err != nil {
		t.Fatal(err)
	}
	authors := []uuid.UUID{uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	for i, a := range authors {
		if err := svc.Reviews.Upsert(ctx, item.ID, a, "Spam", 1, "spam "+string(rune('a'+i))); err != nil {
			t.Fatal(err)
		}
	}
	seen, err := svc.Reviews.PendingVersions(ctx)
	if err != nil || len(seen) != 4 {
		t.Fatalf("PendingVersions = %v, err = %v", seen, err)
	}
	byAuthor := map[uuid.UUID]services.ReviewVersion{}
	list, _, _ := svc.Reviews.ListPage(ctx, 0, 0)
	for _, m := range list {
		for _, v := range seen {
			if v.ID == m.Review.ID {
				byAuthor[m.Review.ReviewerID] = v
			}
		}
	}

	// After the page loaded: one is approved, one is edited by its author,
	// and a new pending review arrives.
	approved := byAuthor[authors[0]]
	if err := svc.Reviews.Approve(ctx, approved.ID, approved.UpdatedAt); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := svc.Reviews.Upsert(ctx, item.ID, authors[1], "Spam", 2, "edited"); err != nil {
		t.Fatal(err)
	}
	late := uuid.New()
	if err := svc.Reviews.Upsert(ctx, item.ID, late, "Late", 1, "new after load"); err != nil {
		t.Fatal(err)
	}

	deleted, err := svc.Reviews.DeletePendingVersions(ctx, seen)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 2 {
		t.Fatalf("deleted = %d, want 2 (only the two untouched pending reviews)", deleted)
	}

	list, total, err := svc.Reviews.ListPage(ctx, 0, 0)
	if err != nil || total != 3 {
		t.Fatalf("remaining total = %d, err = %v", total, err)
	}
	remaining := map[uuid.UUID]bool{}
	for _, m := range list {
		remaining[m.Review.ReviewerID] = true
	}
	for _, keep := range []uuid.UUID{authors[0], authors[1], late} {
		if !remaining[keep] {
			t.Fatalf("review by %v was deleted but should be kept", keep)
		}
	}

	if n, err := svc.Reviews.DeletePendingVersions(ctx, nil); err != nil || n != 0 {
		t.Fatalf("empty delete = %d, %v", n, err)
	}
}
