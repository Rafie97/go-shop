package pages

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/services"
)

func TestReviewsSectionShowsOwnPendingReview(t *testing.T) {
	summary := &services.ReviewSummary{
		Mine: &services.Review{ReviewerName: "Sam", ReviewText: "Waiting text", Rating: 4, Approved: false},
	}
	var buf bytes.Buffer
	if err := ReviewsSection("item-1", summary, "").Render(context.Background(), &buf); err != nil {
		t.Fatalf("render: %v", err)
	}
	out := buf.String()
	if !strings.Contains(out, "WAITING FOR APPROVAL") {
		t.Fatal("pending review should be marked as waiting for approval")
	}
	if !strings.Contains(out, "Waiting text") {
		t.Fatal("pending review text should be shown to its author")
	}
}
