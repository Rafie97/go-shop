package admin

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/rafa/go-shop/templates/layouts"
)

func TestReviewsContentPaginates(t *testing.T) {
	var buf bytes.Buffer
	if err := ReviewsContent(ReviewsPage{Page: 2, TotalPages: 3, Total: 60}).Render(context.Background(), &buf); err != nil {
		t.Fatalf("render: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"Page 2 of 3", "/admin/reviews?page=1", "/admin/reviews?page=3", "60 reviews"} {
		if !strings.Contains(out, want) {
			t.Fatalf("pagination output missing %q", want)
		}
	}

	buf.Reset()
	if err := ReviewsContent(ReviewsPage{Page: 1, TotalPages: 1}).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Previous") || strings.Contains(buf.String(), "Next") {
		t.Fatal("single empty page should not show pagination controls")
	}
}

func TestReviewsContentBulkControls(t *testing.T) {
	pending := ReviewRow{ID: uuid.New(), ItemName: "Beans", Approved: false, UpdatedAt: time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)}
	approved := ReviewRow{ID: uuid.New(), ItemName: "Rice", Approved: true}
	token := ReviewToken(pending.ID, pending.UpdatedAt)

	var buf bytes.Buffer
	data := ReviewsPage{Rows: []ReviewRow{pending, approved}, Page: 1, TotalPages: 1, Total: 2, PendingTokens: []string{token}}
	if err := ReviewsContent(data).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{
		`form="review-bulk-delete"`,
		`value="` + token + `"`,
		`action="/admin/reviews/delete-selected"`,
		`action="/admin/reviews/delete-pending"`,
		"Delete all pending (1)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q", want)
		}
	}
	if strings.Count(out, `type="checkbox"`) != 1 {
		t.Fatal("only pending reviews should get a checkbox")
	}

	buf.Reset()
	if err := ConfirmDeletePending([]string{token}, &layouts.AdminUser{Name: "Boss", Role: "admin"}).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `name="confirm" value="yes"`) || !strings.Contains(buf.String(), "cannot be undone") {
		t.Fatal("confirmation page missing the confirm field or warning")
	}
}
