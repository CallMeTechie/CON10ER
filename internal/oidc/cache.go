package oidc

import (
	"context"
	"net/http"
	"reflect"
	"sync"
	"time"
)

// DefaultCacheTTL is how long a discovered provider is reused.
const DefaultCacheTTL = time.Hour

// Cache keeps discovered providers per key (e.g. the identity provider ID)
// so that discovery is not repeated on every login. An entry is
// rediscovered when its configuration changed or its TTL expired. Failed
// discoveries are not cached.
type Cache struct {
	TTL time.Duration
	Now func() time.Time

	mu      sync.Mutex
	entries map[string]cacheEntry
}

type cacheEntry struct {
	cfg     Config
	client  *http.Client
	p       *Provider
	expires time.Time
}

func (c *Cache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Get returns the cached provider for key or discovers it with New.
func (c *Cache) Get(ctx context.Context, key string, cfg Config, client *http.Client) (*Provider, error) {
	c.mu.Lock()
	e, ok := c.entries[key]
	c.mu.Unlock()
	if ok && e.client == client && reflect.DeepEqual(e.cfg, cfg) && c.now().Before(e.expires) {
		return e.p, nil
	}
	p, err := New(ctx, cfg, client)
	if err != nil {
		return nil, err
	}
	ttl := c.TTL
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]cacheEntry{}
	}
	c.entries[key] = cacheEntry{cfg: cfg, client: client, p: p, expires: c.now().Add(ttl)}
	c.mu.Unlock()
	return p, nil
}

// Invalidate drops the entry for key (after the provider was edited or
// deleted).
func (c *Cache) Invalidate(key string) {
	c.mu.Lock()
	delete(c.entries, key)
	c.mu.Unlock()
}
