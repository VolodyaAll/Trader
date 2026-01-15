// Package marketdata provides market data caching and service functionality.
package marketdata

import "sync"

type Cache struct {
	mu sync.RWMutex
	m  map[string]BookTicker
}

func NewCache() *Cache {
	return &Cache{m: make(map[string]BookTicker)}
}

func (c *Cache) Upsert(t BookTicker) {
	c.mu.Lock()
	c.m[t.Symbol] = t
	c.mu.Unlock()
}

func (c *Cache) Get(symbol string) (BookTicker, bool) {
	c.mu.RLock()
	v, ok := c.m[symbol]
	c.mu.RUnlock()

	return v, ok
}

func (c *Cache) Snapshot() map[string]BookTicker {
	c.mu.RLock()
	out := make(map[string]BookTicker, len(c.m))
	for k, v := range c.m {
		out[k] = v
	}
	c.mu.RUnlock()

	return out
}
