package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"pvecenter/internal/connections"
	"pvecenter/internal/pbs"
	"pvecenter/internal/pve"
)

const (
	// fleetTTL is how long one answer from a Proxmox host serves everybody.
	// Pages refresh every few seconds; without this, ten open browsers mean
	// ten times the polling of every host for the same numbers.
	fleetTTL = 5 * time.Second
	// fleetWait is how long a page waits for a slow host before showing the
	// others. The call itself carries on, so the next refresh has it.
	fleetWait = 2500 * time.Millisecond
	// fleetStaleFor is how old a previous answer may be and still stand in
	// while a slow host is being waited for.
	fleetStaleFor = 2 * time.Minute
	// fleetFetchTimeout bounds that continued call.
	fleetFetchTimeout = 20 * time.Second
)

// fleetCache holds each connection's most recent live data, shared between
// all viewers, and makes concurrent requests for the same thing share one
// upstream call. Failures are cached just as briefly: a dead host shouldn't
// be dialed once per viewer either.
type fleetCache struct {
	mu      sync.Mutex
	entries map[fleetKey]*fleetEntry
}

type fleetKey struct{ connID, kind string }

type fleetEntry struct {
	value   any
	err     error
	at      time.Time     // when value/err arrived; zero before the first answer
	took    time.Duration // how long upstream needed for it
	pending chan struct{} // closed when the running fetch ends; nil when idle
}

func newFleetCache() *fleetCache {
	return &fleetCache{entries: map[fleetKey]*fleetEntry{}}
}

// fleetResult is a cached value plus what a page may want to say about it.
type fleetResult[T any] struct {
	value T
	took  time.Duration
	at    time.Time
	stale bool // from before the call that is still running
}

// fleetGet returns connID's current value of one kind, fetching it if the
// cached one is too old. It gives up waiting after wait (0 = as long as ctx
// allows) and then returns the previous value if there is a recent one, or
// connections.ErrSlow.
func fleetGet[T any](ctx context.Context, c *fleetCache, connID, kind string, wait time.Duration, fetch func(context.Context) (T, error)) (fleetResult[T], error) {
	key := fleetKey{connID, kind}
	c.mu.Lock()
	e := c.entries[key]
	if e == nil {
		e = &fleetEntry{}
		c.entries[key] = e
	}
	if !e.at.IsZero() && time.Since(e.at) < fleetTTL {
		defer c.mu.Unlock()
		return fleetValue[T](e, false)
	}
	pending := e.pending
	if pending == nil {
		pending = make(chan struct{})
		e.pending = pending
		// Detached from the request: other viewers may be waiting for the
		// same answer when this one goes away.
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), fleetFetchTimeout)
		go func() {
			defer cancel()
			start := time.Now()
			v, err := fetch(fetchCtx)
			c.mu.Lock()
			e.value, e.err, e.at, e.took, e.pending = v, err, time.Now(), time.Since(start), nil
			c.mu.Unlock()
			close(pending)
		}()
	}
	c.mu.Unlock()

	var timeout <-chan time.Time
	if wait > 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		timeout = t.C
	}
	select {
	case <-pending:
		c.mu.Lock()
		defer c.mu.Unlock()
		return fleetValue[T](e, false)
	case <-timeout:
		c.mu.Lock()
		defer c.mu.Unlock()
		if !e.at.IsZero() && e.err == nil && time.Since(e.at) < fleetStaleFor {
			return fleetValue[T](e, e.pending != nil)
		}
		return fleetResult[T]{}, connections.ErrSlow
	case <-ctx.Done():
		return fleetResult[T]{}, ctx.Err()
	}
}

// fleetValue reads an entry; the caller holds the lock.
func fleetValue[T any](e *fleetEntry, stale bool) (fleetResult[T], error) {
	v, _ := e.value.(T)
	return fleetResult[T]{value: v, took: e.took, at: e.at, stale: stale}, e.err
}

// invalidate forgets everything about a connection. A fetch still running
// finishes into the entry dropped here, so what it read before the change is
// never served afterwards.
func (c *fleetCache) invalidate(connID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.entries {
		if key.connID == connID {
			delete(c.entries, key)
		}
	}
}

// refreshFleetAfterChange drops a connection's cached data once a request
// that may have changed something has run, so whoever clicked sees the
// effect on the next refresh.
func (s *Server) refreshFleetAfterChange(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r)
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			s.fleet.invalidate(chi.URLParam(r, "id"))
		}
	})
}

// fleetResources is a PVE connection's /cluster/resources through the cache.
func (s *Server) fleetResources(ctx context.Context, connID string, wait time.Duration) (fleetResult[[]pve.ClusterResource], error) {
	return fleetGet(ctx, s.fleet, connID, "resources", wait, func(ctx context.Context) ([]pve.ClusterResource, error) {
		client, err := s.clientFor(ctx, connID)
		if err != nil {
			return nil, err
		}
		return client.ClusterResources(ctx)
	})
}

func (s *Server) fleetClusterStatus(ctx context.Context, connID string, wait time.Duration) (fleetResult[[]pve.ClusterStatus], error) {
	return fleetGet(ctx, s.fleet, connID, "status", wait, func(ctx context.Context) ([]pve.ClusterStatus, error) {
		client, err := s.clientFor(ctx, connID)
		if err != nil {
			return nil, err
		}
		return client.ClusterStatus(ctx)
	})
}

func (s *Server) fleetTasks(ctx context.Context, connID string, wait time.Duration) (fleetResult[[]pve.Task], error) {
	return fleetGet(ctx, s.fleet, connID, "tasks", wait, func(ctx context.Context) ([]pve.Task, error) {
		client, err := s.clientFor(ctx, connID)
		if err != nil {
			return nil, err
		}
		return client.ClusterTasks(ctx, 200)
	})
}

// fleetDatastores doubles as the reachability check for a Backup Server: it
// is the cheapest call that also proves the credentials work.
func (s *Server) fleetDatastores(ctx context.Context, connID string, wait time.Duration) (fleetResult[[]pbs.Datastore], error) {
	return fleetGet(ctx, s.fleet, connID, "datastores", wait, func(ctx context.Context) ([]pbs.Datastore, error) {
		client, err := s.connections.PBSClientFor(ctx, connID)
		if err != nil {
			return nil, err
		}
		return client.ListDatastores(ctx)
	})
}
