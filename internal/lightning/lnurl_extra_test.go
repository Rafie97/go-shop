package lightning

import (
	"testing"

	"github.com/rafa/go-shop/internal/safehttp"
)

func TestProductionClientSettings(t *testing.T) {
	c := New(safehttp.New())
	if c.scheme != "https" || c.http == nil || c.now == nil {
		t.Fatalf("production client = %+v", c)
	}
}
