package api

import "sync"

// cacheEntry stores the HTTP validators (Last-Modified and ETag) and the
// already-decoded response for one endpoint, so a 304 Not Modified can be
// answered for either validator without reading or re-parsing any body.
type cacheEntry struct {
	lastModified string
	etag         string
	value        any
}

// responseCache is a small per-endpoint conditional-request cache.
type responseCache struct {
	mu      sync.Mutex
	entries map[string]cacheEntry
}

func newResponseCache() *responseCache {
	return &responseCache{entries: make(map[string]cacheEntry)}
}

func (c *responseCache) lookup(key string) (cacheEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	return e, ok
}

func (c *responseCache) store(key string, e cacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = e
}
