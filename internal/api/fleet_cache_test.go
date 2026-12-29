package api

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"pvecenter/internal/connections"
)

func TestFleetCacheSharesOneFetch(t *testing.T) {
	c := newFleetCache()
	var calls atomic.Int32
	fetch := func(context.Context) (int, error) {
		time.Sleep(20 * time.Millisecond)
		return int(calls.Add(1)), nil
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if r, err := fleetGet(t.Context(), c, "a", "k", 0, fetch); err != nil || r.value != 1 {
				t.Errorf("got %d, %v", r.value, err)
			}
		})
	}
	wg.Wait()
	c.invalidate("a")
	if r, _ := fleetGet(t.Context(), c, "a", "k", 0, fetch); r.value != 2 {
		t.Errorf("after invalidation: %d, want a fresh 2", r.value)
	}
}

func TestFleetCacheSlowHost(t *testing.T) {
	c := newFleetCache()
	release := make(chan struct{})
	slow := func(context.Context) (string, error) { <-release; return "new", nil }
	if _, err := fleetGet(t.Context(), c, "a", "k", 10*time.Millisecond, slow); !errors.Is(err, connections.ErrSlow) {
		t.Fatalf("first answer outstanding: err = %v, want ErrSlow", err)
	}
	close(release)
	if r, err := fleetGet(t.Context(), c, "a", "k", time.Second, slow); err != nil || r.value != "new" || r.stale {
		t.Fatalf("after it arrived: %+v, %v", r, err)
	}

	// Past its lifetime and slow again: the previous answer stands in.
	c.mu.Lock()
	c.entries[fleetKey{"a", "k"}].at = time.Now().Add(-time.Minute)
	c.mu.Unlock()
	hang := make(chan struct{})
	defer close(hang)
	r, err := fleetGet(t.Context(), c, "a", "k", 10*time.Millisecond, func(context.Context) (string, error) { <-hang; return "", nil })
	if err != nil || r.value != "new" || !r.stale {
		t.Fatalf("while refreshing: %+v, %v, want the old value marked stale", r, err)
	}
}

// A fetch that began before a change must not put the old state back.
func TestFleetCacheIgnoresFetchesFromBeforeAChange(t *testing.T) {
	c := newFleetCache()
	release := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = fleetGet(context.Background(), c, "a", "k", 0, func(context.Context) (string, error) { <-release; return "before", nil })
	}()
	for {
		c.mu.Lock()
		n := len(c.entries)
		c.mu.Unlock()
		if n == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	c.invalidate("a")
	close(release)
	<-done
	r, _ := fleetGet(t.Context(), c, "a", "k", 0, func(context.Context) (string, error) { return "after", nil })
	if r.value != "after" {
		t.Errorf("value = %q, want after", r.value)
	}
}
