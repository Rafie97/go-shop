package services_test

import (
	"context"
	"errors"
	"testing"

	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

func strp(s string) *string { return &s }

func TestItemUpdateBarcodeOmittedVersusCleared(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)

	a, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Apples", Barcode: " 111 ", Category: "Fruit"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Barcode.String != "111" {
		t.Fatalf("barcode not trimmed: %q", a.Barcode.String)
	}
	b, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Bananas", Barcode: "222"})
	if err != nil {
		t.Fatal(err)
	}

	// Omitted: nil leaves barcode and category unchanged.
	got, err := svc.Items.Update(ctx, a.ID, services.UpdateItemInput{Name: strp("Green apples")})
	if err != nil {
		t.Fatal(err)
	}
	if got.Barcode.String != "111" || !got.Barcode.Valid || got.Category.String != "Fruit" {
		t.Fatalf("omitted fields changed: barcode=%v category=%v", got.Barcode, got.Category)
	}

	// Cleared: empty or whitespace means NULL, for two items at once (no
	// UNIQUE clash on '').
	if got, err = svc.Items.Update(ctx, a.ID, services.UpdateItemInput{Barcode: strp(""), Category: strp("  ")}); err != nil {
		t.Fatal(err)
	}
	if got.Barcode.Valid || got.Category.Valid {
		t.Fatalf("cleared fields not NULL: barcode=%v category=%v", got.Barcode, got.Category)
	}
	if got, err = svc.Items.Update(ctx, b.ID, services.UpdateItemInput{Barcode: strp("   ")}); err != nil {
		t.Fatalf("second cleared barcode: %v", err)
	}
	if got.Barcode.Valid {
		t.Fatal("whitespace barcode stored instead of NULL")
	}
	if _, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Cherries", Barcode: ""}); err != nil {
		t.Fatalf("third item without barcode: %v", err)
	}

	// Duplicate barcode is a clear error on update and create.
	if _, err := svc.Items.Update(ctx, a.ID, services.UpdateItemInput{Barcode: strp("333")}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Items.Update(ctx, b.ID, services.UpdateItemInput{Barcode: strp("333")}); !errors.Is(err, services.ErrDuplicateBarcode) {
		t.Fatalf("duplicate update err = %v, want ErrDuplicateBarcode", err)
	}
	if _, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Dates", Barcode: "333"}); !errors.Is(err, services.ErrDuplicateBarcode) {
		t.Fatalf("duplicate create err = %v, want ErrDuplicateBarcode", err)
	}
}

func TestItemSearchMatchesWildcardsLiterally(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)
	for _, name := range []string{"50% off soap", "500g rice", "a_b tea", "abc tea"} {
		if _, err := svc.Items.Create(ctx, services.CreateItemInput{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := svc.Items.Search(ctx, "50%")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "50% off soap" {
		t.Fatalf("search 50%% = %v", got)
	}
	got, _ = svc.Items.Search(ctx, "a_b")
	if len(got) != 1 || got[0].Name != "a_b tea" {
		t.Fatalf("search a_b = %v", got)
	}
}
