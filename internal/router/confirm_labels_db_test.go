package router

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Every owner-only mutation must have a friendly confirmation label keyed by
// the same method and route pattern the router uses.
func TestEveryOwnerMutationHasAConfirmLabel(t *testing.T) {
	f := newBitcoinFixture(t)
	ownerID := seedOwner(t, f.h)
	token := mustSession(t, f.h, ownerID)

	for _, rt := range adminRoutes() {
		if !rt.owner || rt.method == http.MethodGet {
			continue
		}
		key := rt.method + " " + rt.pattern
		label, ok := sensitiveRouteLabels[key]
		if !ok || label == "" || label == key {
			t.Errorf("owner mutation %s has no friendly confirmation label", key)
		}
	}

	rec := postForm(f.r, "/admin/roles", url.Values{"name": {"Stocker"}, "permissions": {"orders"}}, token)
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "data-confirm-form") {
		t.Fatalf("role create confirm page = %d", rec.Code)
	}
	if !strings.Contains(body, "create a role and its permissions") || strings.Contains(body, "POST /roles") {
		t.Fatal("confirm page shows the route pattern instead of the friendly action")
	}
}
