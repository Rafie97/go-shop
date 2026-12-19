package admin

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestReviewsContentPaginates(t *testing.T) {
	var buf bytes.Buffer
	if err := ReviewsContent(nil, "", 2, 3, 60).Render(context.Background(), &buf); err != nil {
		t.Fatalf("render: %v", err)
	}
	out := buf.String()
	for _, want := range []string{"Page 2 of 3", "/admin/reviews?page=1", "/admin/reviews?page=3", "60 reviews"} {
		if !strings.Contains(out, want) {
			t.Fatalf("pagination output missing %q", want)
		}
	}

	buf.Reset()
	if err := ReviewsContent(nil, "", 1, 1, 0).Render(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "Previous") || strings.Contains(buf.String(), "Next") {
		t.Fatal("single empty page should not show pagination controls")
	}
}
