package services_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/rafa/go-shop/internal/models"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

func priceOrder(t *testing.T, svc *services.Services, item *models.Item, quantity int) *services.Receipt {
	t.Helper()
	receipt, err := svc.Receipts.Checkout([]models.Item{*item}, []services.CartLine{{ItemID: item.ID, Quantity: quantity}})
	if err != nil {
		t.Fatal(err)
	}
	return receipt
}

func TestOrderKeepsNamesAndPricesWhenItemIsDeleted(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)

	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Price: 1.99})
	if err != nil {
		t.Fatal(err)
	}
	placed, err := svc.Orders.Place(ctx, "guest-a", uuid.New(), priceOrder(t, svc, item, 3))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := pool.Exec(ctx, `UPDATE items SET name = 'Renamed', price = 50 WHERE id = $1`, item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM items WHERE id = $1`, item.ID); err != nil {
		t.Fatal(err)
	}

	order, err := svc.Orders.Get(ctx, placed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(order.Lines) != 1 || order.Lines[0].Name != "Beans" || order.Lines[0].PriceAtPurchase != 1.99 || order.Lines[0].Quantity != 3 {
		t.Fatalf("lines = %+v", order.Lines)
	}
	// 5.97 + 8.25% = 6.46
	if order.Subtotal != 5.97 || order.Tax != 0.49 || order.Amount != 6.46 || order.ItemCount != 3 {
		t.Fatalf("totals = %+v", order.Receipt)
	}
	if order.OrderNumber < 1001 || order.OrderNumber != placed.OrderNumber || order.GuestID != "guest-a" || order.Status != services.OrderOpen {
		t.Fatalf("order = %+v", order)
	}
}

func TestPlaceSameKeyConcurrentlyCreatesOneOrder(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)
	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Price: 2})
	if err != nil {
		t.Fatal(err)
	}

	key := uuid.New()
	const n = 8
	results := make([]*services.Receipt, n)
	errs := make([]error, n)
	receipts := make([]*services.Receipt, n)
	for i := range receipts {
		receipts[i] = priceOrder(t, svc, item, 1)
	}
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = svc.Orders.Place(ctx, "guest-a", key, receipts[i])
		}()
	}
	wg.Wait()

	for i := range results {
		if errs[i] != nil {
			t.Fatal(errs[i])
		}
		if results[i].ID != results[0].ID || results[i].OrderNumber != results[0].OrderNumber || len(results[i].Lines) != 1 {
			t.Fatalf("result %d = %+v, want the same order as %+v", i, results[i], results[0])
		}
	}
	if _, total, err := svc.Orders.ListPage(ctx, 10, 0); err != nil || total != 1 {
		t.Fatalf("total = %d, err = %v, want 1 order", total, err)
	}
}

func TestOpenOrderCaps(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)
	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Price: 2})
	if err != nil {
		t.Fatal(err)
	}
	place := func(guest string) (*services.Receipt, error) {
		return svc.Orders.Place(ctx, guest, uuid.New(), priceOrder(t, svc, item, 1))
	}

	var last *services.Receipt
	for i := 0; i < services.MaxOpenOrdersPerGuest; i++ {
		if last, err = place("guest-a"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := place("guest-a"); !errors.Is(err, services.ErrTooManyGuestOrders) {
		t.Fatalf("over the guest cap: err = %v", err)
	}
	if _, err := place("guest-b"); err != nil {
		t.Fatalf("another guest was blocked: %v", err)
	}
	// Closing one frees a slot.
	if err := svc.Orders.Close(ctx, last.ID, services.OrderDone); err != nil {
		t.Fatal(err)
	}
	if _, err := place("guest-a"); err != nil {
		t.Fatalf("closing an order did not free a slot: %v", err)
	}

	// Fill the shop-wide cap with orders from other guests.
	if _, err := pool.Exec(ctx, `
		INSERT INTO orders (id, checkout_key, guest_id, subtotal, tax, total, item_count)
		SELECT gen_random_uuid(), gen_random_uuid(), 'bulk-' || n, 1, 0, 1, 1
		FROM generate_series(1, $1 - (SELECT COUNT(*) FROM orders WHERE status = 'open')) AS n
	`, services.MaxOpenOrders); err != nil {
		t.Fatal(err)
	}
	if _, err := place("guest-c"); !errors.Is(err, services.ErrTooManyOrders) {
		t.Fatalf("over the shop cap: err = %v", err)
	}
	// Orders staff forgot about stop counting after a day.
	if _, err := pool.Exec(ctx, `UPDATE orders SET created_at = NOW() - INTERVAL '25 hours' WHERE guest_id LIKE 'bulk-%'`); err != nil {
		t.Fatal(err)
	}
	if _, err := place("guest-c"); err != nil {
		t.Fatalf("day-old open orders still block checkout: %v", err)
	}
}

func TestOrderCloseAndList(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := services.New(pool)
	item, err := svc.Items.Create(ctx, services.CreateItemInput{Name: "Beans", Price: 2})
	if err != nil {
		t.Fatal(err)
	}
	var placed []*services.Receipt
	for i := 0; i < 3; i++ {
		receipt, err := svc.Orders.Place(ctx, fmt.Sprint("guest-", i), uuid.New(), priceOrder(t, svc, item, 1))
		if err != nil {
			t.Fatal(err)
		}
		placed = append(placed, receipt)
	}

	first, total, err := svc.Orders.ListPage(ctx, 2, 0)
	if err != nil || total != 3 || len(first) != 2 || first[0].ID != placed[2].ID || first[1].ID != placed[1].ID {
		t.Fatalf("page 1 = %+v total %d err %v, want newest first", first, total, err)
	}
	second, _, err := svc.Orders.ListPage(ctx, 2, 2)
	if err != nil || len(second) != 1 || second[0].ID != placed[0].ID {
		t.Fatalf("page 2 = %+v err %v", second, err)
	}

	if err := svc.Orders.Close(ctx, placed[0].ID, services.OrderCancelled); err != nil {
		t.Fatal(err)
	}
	if err := svc.Orders.Close(ctx, placed[0].ID, services.OrderDone); !errors.Is(err, services.ErrOrderClosed) {
		t.Fatalf("closing twice: err = %v", err)
	}
	order, err := svc.Orders.Get(ctx, placed[0].ID)
	if err != nil || order.Status != services.OrderCancelled || order.ClosedAt == nil {
		t.Fatalf("order = %+v err %v, want still cancelled", order, err)
	}
	if err := svc.Orders.Close(ctx, uuid.New(), services.OrderDone); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("closing an unknown order: err = %v", err)
	}
	if err := svc.Orders.Close(ctx, placed[1].ID, "open"); err == nil {
		t.Fatal("an invalid status was accepted")
	}
}
