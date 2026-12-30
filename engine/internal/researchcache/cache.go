// Package researchcache bounds short-lived public results and combines identical concurrent reads.
package researchcache

import (
	"context"
	"errors"
	"sync"
	"time"
)

type entry[V any] struct {
	done    chan struct{}
	result  V
	err     error
	expires time.Time
}

type Cache[K comparable, V any] struct {
	mu       sync.Mutex
	entries  map[K]*entry[V]
	ttl      time.Duration
	capacity int
}

func New[K comparable, V any](capacity int, ttl time.Duration) *Cache[K, V] {
	return &Cache[K, V]{entries: make(map[K]*entry[V]), ttl: ttl, capacity: capacity}
}

// Get shares read-only values. A cancelled waiter never cancels the original request.
func (c *Cache[K, V]) Get(ctx context.Context, key K, fetch func(context.Context, K) (V, error)) (V, bool, error) {
	var zero V
	if err := ctx.Err(); err != nil {
		return zero, false, err
	}
	e, owner := c.reserve(key)
	if e == nil {
		return zero, false, errors.New("公开数据查询繁忙，请稍后重试")
	}
	if owner {
		c.load(ctx, key, e, fetch)
	} else {
		select {
		case <-e.done:
		case <-ctx.Done():
			return zero, false, ctx.Err()
		}
	}
	return e.result, !owner, e.err
}

func (c *Cache[K, V]) load(ctx context.Context, key K, e *entry[V], fetch func(context.Context, K) (V, error)) {
	// Always wake existing waiters if a provider panics. The executor handles the panic.
	e.err = errors.New("公开数据读取中断")
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		e.expires = time.Now().Add(c.ttl)
		if e.err != nil {
			e.expires = time.Now().Add(15 * time.Second)
		}
		if errors.Is(e.err, context.Canceled) || errors.Is(e.err, context.DeadlineExceeded) {
			delete(c.entries, key)
		}
		close(e.done)
	}()
	e.result, e.err = fetch(ctx, key)
}

func (c *Cache[K, V]) reserve(key K) (*entry[V], bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if e := c.entries[key]; e != nil && (e.expires.IsZero() || now.Before(e.expires)) {
		return e, false
	}
	if len(c.entries) >= c.capacity && !c.evict() {
		return nil, false
	}
	e := &entry[V]{done: make(chan struct{})}
	c.entries[key] = e
	return e, true
}

// Called with the mutex held. Never evict a request still in progress.
func (c *Cache[K, V]) evict() bool {
	var oldest K
	var until time.Time
	for k, e := range c.entries {
		if !e.expires.IsZero() && (until.IsZero() || e.expires.Before(until)) {
			oldest, until = k, e.expires
		}
	}
	if until.IsZero() {
		return false
	}
	delete(c.entries, oldest)
	return true
}
