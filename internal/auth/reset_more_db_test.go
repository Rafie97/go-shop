package auth

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestResetOwnerExpiresAndOneConcurrentRequestWins(t *testing.T) {
	a, ctx, _, _, clock := newAuthWithOwner(t)
	now := clock.now
	token, _, expires, err := a.CreateOwnerReset(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ResetOwner(ctx, token, "newpassword1", expires.Add(time.Second)); !errors.Is(err, ErrResetInvalid) {
		t.Fatalf("expired reset err = %v, want ErrResetInvalid", err)
	}

	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := a.ResetOwner(ctx, token, fmt.Sprintf("newpassword%d", i), now)
			results <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)

	ok, invalid := 0, 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrResetInvalid):
			invalid++
		default:
			t.Fatalf("unexpected reset error: %v", err)
		}
	}
	if ok != 1 || invalid != 1 {
		t.Fatalf("concurrent reset: %d passed, %d rejected; want 1 and 1", ok, invalid)
	}
}
