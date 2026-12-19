package pages

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/services"
)

func TestBaseLayoutLoadsScannerScript(t *testing.T) {
	var buf bytes.Buffer
	if err := Promo(nil, nil).Render(context.Background(), &buf); err != nil {
		t.Fatalf("render promo: %v", err)
	}
	if !strings.Contains(buf.String(), `/static/js/scanner.js`) {
		t.Fatal("customer base layout should load scanner.js on every page")
	}

	buf.Reset()
	if err := Scan().Render(context.Background(), &buf); err != nil {
		t.Fatalf("render scan: %v", err)
	}
	if !strings.Contains(buf.String(), `/static/js/scanner.js`) {
		t.Fatal("full scan page should load scanner.js via the base layout")
	}
}

func TestScanContentHasNoScriptTag(t *testing.T) {
	var buf bytes.Buffer
	if err := ScanContent().Render(context.Background(), &buf); err != nil {
		t.Fatalf("render scan content: %v", err)
	}
	if strings.Contains(buf.String(), "<script") {
		t.Fatal("HTMX scan fragment must not carry its own script tag")
	}
}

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
