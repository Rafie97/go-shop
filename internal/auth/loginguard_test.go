package auth

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func acquireRelease(t *testing.T, g *LoginGuard, username, ip string, success bool) time.Duration {
	t.Helper()
	start := time.Now()
	attempt, err := g.Acquire(context.Background(), username, ip)
	if err != nil {
		t.Fatalf("Acquire(%q, %q): %v", username, ip, err)
	}
	elapsed := time.Since(start)
	attempt.Release(success)
	return elapsed
}

func TestLoginGuardDelaysPerAccountAndResets(t *testing.T) {
	g := NewLoginGuard(4, 3, 5, 40*time.Millisecond, 160*time.Millisecond)

	if elapsed := acquireRelease(t, g, "alice", "ip1", false); elapsed > 30*time.Millisecond {
		t.Fatalf("first alice attempt delayed %v, want ~0", elapsed)
	}
	// First failure recorded: next attempt for alice waits 40ms.
	if elapsed := acquireRelease(t, g, "alice", "ip1", false); elapsed < 30*time.Millisecond {
		t.Fatalf("second alice attempt delayed %v, want >= 40ms", elapsed)
	}
	// Second failure: next waits 80ms.
	if elapsed := acquireRelease(t, g, "alice", "ip1", true); elapsed < 60*time.Millisecond {
		t.Fatalf("third alice attempt delayed %v, want >= 80ms", elapsed)
	}
	// Success reset alice's failures.
	if elapsed := acquireRelease(t, g, "alice", "ip1", false); elapsed > 30*time.Millisecond {
		t.Fatalf("post-success alice attempt delayed %v, want ~0", elapsed)
	}

	// Another account on the same IP is not slowed by alice's failures.
	if elapsed := acquireRelease(t, g, "bob", "ip1", false); elapsed > 30*time.Millisecond {
		t.Fatalf("bob delayed by alice's failures: %v", elapsed)
	}
}

func TestLoginGuardSerialisesSameAccount(t *testing.T) {
	g := NewLoginGuard(4, 3, 5, 30*time.Millisecond, 300*time.Millisecond)

	// Record one failure for alice so each attempt waits.
	attempt, err := g.Acquire(context.Background(), "alice", "ip1")
	if err != nil {
		t.Fatal(err)
	}
	attempt.Release(false)

	times := make(chan time.Time, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	begin := time.Now()
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			att, err := g.Acquire(context.Background(), "alice", "ip1")
			if err != nil {
				t.Errorf("Acquire: %v", err)
				return
			}
			times <- time.Now()
			att.Release(false)
		}()
	}
	close(start)
	wg.Wait()
	close(times)

	var got []time.Time
	for at := range times {
		got = append(got, at)
	}
	if len(got) != 2 {
		t.Fatalf("got %d acquisitions, want 2", len(got))
	}
	first, second := got[0], got[1]
	if second.Before(first) {
		first, second = second, first
	}
	if first.Sub(begin) < 25*time.Millisecond {
		t.Fatalf("first attempt acquired after %v, want >= 30ms delay", first.Sub(begin))
	}
	if second.Sub(first) < 25*time.Millisecond {
		t.Fatalf("parallel second attempt acquired %v after the first — serialisation missing", second.Sub(first))
	}
}

func TestLoginGuardCapsQueuePerAccountAndPerIP(t *testing.T) {
	// Account queue cap: 1 active + 1 waiting.
	g := NewLoginGuard(4, 1, 5, 0, 0)
	first, err := g.Acquire(context.Background(), "alice", "ip1")
	if err != nil {
		t.Fatal(err)
	}

	waiterDone := make(chan struct{})
	go func() {
		att, err := g.Acquire(context.Background(), "alice", "ip1")
		if err == nil {
			att.Release(false)
		}
		close(waiterDone)
	}()
	deadline := time.Now().Add(time.Second)
	for {
		g.mu.Lock()
		queued := len(g.accounts["alice"].waiters)
		g.mu.Unlock()
		if queued == 1 || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := g.Acquire(context.Background(), "alice", "ip1"); !errors.Is(err, ErrLoginBusy) {
		t.Fatalf("third alice attempt err = %v, want ErrLoginBusy", err)
	}
	first.Release(false)
	<-waiterDone

	// IP queue cap: 2 total attempts (active + waiting) per IP.
	g2 := NewLoginGuard(4, 3, 2, 0, 0)
	hold, err := g2.Acquire(context.Background(), "a", "ip1")
	if err != nil {
		t.Fatal(err)
	}
	second, err := g2.Acquire(context.Background(), "b", "ip1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g2.Acquire(context.Background(), "c", "ip1"); !errors.Is(err, ErrLoginBusy) {
		t.Fatalf("third attempt from ip1 err = %v, want ErrLoginBusy", err)
	}
	third, err := g2.Acquire(context.Background(), "c", "ip2")
	if err != nil {
		t.Fatalf("different IP should not be capped: %v", err)
	}
	hold.Release(false)
	second.Release(false)
	third.Release(false)
}

func TestLoginGuardCapsConcurrentPasswordChecks(t *testing.T) {
	g := NewLoginGuard(1, 5, 10, 0, 0)
	first, err := g.Acquire(context.Background(), "alice", "ip1")
	if err != nil {
		t.Fatal(err)
	}

	acquired := make(chan struct{})
	go func() {
		att, err := g.Acquire(context.Background(), "bob", "ip2")
		if err == nil {
			close(acquired)
			att.Release(false)
		}
	}()

	select {
	case <-acquired:
		t.Fatal("second password check ran while the first slot was held")
	case <-time.After(40 * time.Millisecond):
	}

	first.Release(false)
	select {
	case <-acquired:
	case <-time.After(time.Second):
		t.Fatal("second password check did not proceed after the first released")
	}
}

func TestLoginGuardEvictsAtCapAndPrunesOnTimer(t *testing.T) {
	g := NewLoginGuard(4, 3, 5, 0, 0)
	g.maxAccounts = 2
	acquireRelease(t, g, "a", "ip1", false)
	time.Sleep(5 * time.Millisecond)
	acquireRelease(t, g, "b", "ip2", false)
	time.Sleep(5 * time.Millisecond)
	acquireRelease(t, g, "c", "ip3", false)

	g.mu.Lock()
	if len(g.accounts) > 2 {
		t.Fatalf("accounts map has %d entries, want <= 2", len(g.accounts))
	}
	if _, ok := g.accounts["a"]; ok {
		t.Fatal("oldest account should have been evicted")
	}
	g.mu.Unlock()

	// Expired entries are removed by the janitor timer.
	g2 := NewLoginGuard(4, 3, 5, 0, 0)
	g2.entryTTL = 20 * time.Millisecond
	acquireRelease(t, g2, "expired", "ip1", false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g2.StartJanitor(ctx, 10*time.Millisecond)

	deadline := time.Now().Add(time.Second)
	for {
		g2.mu.Lock()
		n := len(g2.accounts)
		g2.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("janitor did not prune expired entries (still %d)", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A flood on an account (queue full, IP queue full) never delays or blocks a
// known device's attempt for the same account.
func TestLoginGuardDeviceLaneIgnoresAccountFlood(t *testing.T) {
	g := NewLoginGuard(4, 2, 3, 200*time.Millisecond, 200*time.Millisecond)

	// Give alice a failure so every flood attempt waits.
	a, err := g.Acquire(context.Background(), "alice", "attacker")
	if err != nil {
		t.Fatal(err)
	}
	a.Release(false)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				if att, err := g.Acquire(ctx, "alice", "attacker"); err == nil {
					att.Release(false)
				} else {
					time.Sleep(time.Millisecond)
				}
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)

	// The flood holds the per-account and per-IP queues.
	if _, err := g.Acquire(context.Background(), "alice", "attacker"); !errors.Is(err, ErrLoginBusy) {
		t.Fatalf("flooded Acquire err = %v, want ErrLoginBusy", err)
	}

	for i := 0; i < 5; i++ {
		start := time.Now()
		att, err := g.AcquireDevice(context.Background(), "device-1", "alice")
		if err != nil {
			t.Fatalf("device attempt %d: %v", i, err)
		}
		att.Release(true)
		if d := time.Since(start); d > 50*time.Millisecond {
			t.Fatalf("device attempt %d waited %v during flood", i, d)
		}
	}
	cancel()
	wg.Wait()
}

func TestLoginGuardDeviceFailuresAreSeparate(t *testing.T) {
	g := NewLoginGuard(4, 3, 5, 60*time.Millisecond, 60*time.Millisecond)
	att, err := g.AcquireDevice(context.Background(), "dev", "alice")
	if err != nil {
		t.Fatal(err)
	}
	att.Release(false)

	// The device's own lane pays its own failure delay.
	start := time.Now()
	att, err = g.AcquireDevice(context.Background(), "dev", "alice")
	if err != nil {
		t.Fatal(err)
	}
	att.Release(true)
	if d := time.Since(start); d < 50*time.Millisecond {
		t.Fatalf("device failure delay = %v, want >= 60ms", d)
	}
	// A wrong password from a known device also slows guessers without a
	// device cookie on that account (no extra guessing lane)...
	if d := acquireRelease(t, g, "alice", "ip1", true); d < 50*time.Millisecond {
		t.Fatalf("account lane not slowed by a device-lane failure: %v", d)
	}
	// ...but account-lane failures never slow the device lane.
	for i := 0; i < 3; i++ {
		acquireRelease(t, g, "alice", "ip1", false)
	}
	start = time.Now()
	att, err = g.AcquireDevice(context.Background(), "dev", "alice")
	if err != nil {
		t.Fatal(err)
	}
	att.Release(true)
	if d := time.Since(start); d > 30*time.Millisecond {
		t.Fatalf("device lane delayed by account failures: %v", d)
	}
}

// The known-device slots are reserved out of maxChecks, not added to it.
func TestLoginGuardReservesDeviceChecksWithinTotal(t *testing.T) {
	g := NewLoginGuard(4, 3, 5, 0, 0)
	if cap(g.checks)+cap(g.deviceChecks) != 4 || cap(g.deviceChecks) != 1 {
		t.Fatalf("checks=%d deviceChecks=%d, want 3+1", cap(g.checks), cap(g.deviceChecks))
	}
}

// When the failure delay would push total waiting past the budget the guard
// answers ErrLoginTimeout at once instead of sleeping.
func TestLoginGuardWaitBudget(t *testing.T) {
	g := NewLoginGuard(4, 3, 5, time.Second, time.Second)
	g.SetMaxWait(200 * time.Millisecond)

	att, err := g.Acquire(context.Background(), "alice", "ip1")
	if err != nil {
		t.Fatal(err)
	}
	att.Release(false)

	start := time.Now()
	_, err = g.Acquire(context.Background(), "alice", "ip1")
	if !errors.Is(err, ErrLoginTimeout) {
		t.Fatalf("err = %v, want ErrLoginTimeout", err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Fatalf("timeout took %v, want immediate", d)
	}
	// The turn was handed back: a new account attempt is still served.
	if d := acquireRelease(t, g, "bob", "ip1", true); d > 30*time.Millisecond {
		t.Fatalf("bob delayed %v", d)
	}

	// Queue wait counts too: a waiter behind a slow holder times out.
	g2 := NewLoginGuard(4, 3, 5, 0, 0)
	g2.SetMaxWait(100 * time.Millisecond)
	holder, err := g2.Acquire(context.Background(), "carol", "ip1")
	if err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if _, err := g2.Acquire(context.Background(), "carol", "ip2"); !errors.Is(err, ErrLoginTimeout) {
		t.Fatalf("queued err = %v, want ErrLoginTimeout", err)
	}
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Fatalf("queued timeout took %v", d)
	}
	holder.Release(true)
}
