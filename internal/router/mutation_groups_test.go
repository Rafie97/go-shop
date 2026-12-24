package router

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rafa/go-shop/internal/config"
	"github.com/rafa/go-shop/internal/guestid"
	"github.com/rafa/go-shop/internal/handlers"
	"github.com/rafa/go-shop/internal/services"
)

func TestAdminMutationGroupsCoverEveryAdminMutationRoute(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{SessionExpiry: time.Hour, RateLimits: config.DefaultRateLimits()}
	h := handlers.New(services.New(nil), cfg, nil)
	raw := New(h, guestid.New(make([]byte, 32), false))
	for _, rt := range collectRoutes(t, raw) {
		if !strings.HasPrefix(rt.pattern, "/admin") || rt.method == http.MethodGet {
			continue
		}
		if !matchAnyPrefix(rt.pattern, adminMutationGroups) {
			t.Fatalf("admin mutation route %s %s does not match any adminMutationGroups prefix", rt.method, rt.pattern)
		}
	}
}

func matchAnyPrefix(pattern string, groups [][]string) bool {
	for _, group := range groups {
		for _, prefix := range group {
			if strings.HasPrefix(pattern, prefix) {
				return true
			}
		}
	}
	return false
}
