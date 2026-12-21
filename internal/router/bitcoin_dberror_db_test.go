package router

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rafa/go-shop/internal/auth"
	"github.com/rafa/go-shop/internal/services"
	"github.com/rafa/go-shop/internal/testdb"
)

// A failing database read must answer 500, not crash the request.
func TestBitcoinAddressSurvivesSettingsReadError(t *testing.T) {
	f := newBitcoinFixture(t)
	ownerID := seedOwner(t, f.h)
	token := mustSession(t, f.h, ownerID)
	if _, recovery := linkViaHTTP(t, f.r, token); len(recovery) == 0 {
		t.Fatal("linking failed")
	}

	broken := testdb.New(t)
	broken.Close()
	f.h.Services.Bitcoin = services.NewBitcoinService(broken)

	req := httptest.NewRequest(http.MethodPost, "/admin/bitcoin/address",
		strings.NewReader("address=shop%40example.org"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req = req.WithContext(context.WithValue(req.Context(), auth.SessionContextKey,
		&auth.SessionData{UserID: ownerID, Username: "owner", IsOwner: true}))
	rec := httptest.NewRecorder()
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("BitcoinAddress panicked on a database error: %v", r)
			}
		}()
		f.h.Admin.BitcoinAddress(rec, req)
	}()
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
}
