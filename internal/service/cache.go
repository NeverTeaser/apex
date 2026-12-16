package service

import (
	"maps"
	"sync"
	"time"
)

type (
	cacheEntry[V any] struct {
		val V
		exp time.Time
	}
	ttlCache[K comparable, V any] struct {
		mu  sync.RWMutex
		m   map[K]cacheEntry[V]
		max int
	}
)

func newTTLCache[K comparable, V any](max int) *ttlCache[K, V] {
	return &ttlCache[K, V]{m: make(map[K]cacheEntry[V]), max: max}
}
func (c *ttlCache[K, V]) Get(k K) (v V, ok bool) {
	if c != nil {
		c.mu.RLock()
		e, hit := c.m[k]
		c.mu.RUnlock()
		if hit && !time.Now().After(e.exp) {
			return e.val, true
		}
	}
	return v, false
}
func (c *ttlCache[K, V]) evictLocked(k K, now time.Time) {
	if _, exists := c.m[k]; !exists && c.max > 0 && len(c.m) >= c.max {
		maps.DeleteFunc(c.m, func(_ K, ev cacheEntry[V]) bool { return now.After(ev.exp) })
		if len(c.m) >= c.max {
			clear(c.m)
		}
	}
}
func (c *ttlCache[K, V]) Set(k K, v V, ttl time.Duration) {
	if c == nil {
		return
	}
	now := time.Now()
	c.mu.Lock()
	c.evictLocked(k, now)
	c.m[k] = cacheEntry[V]{val: v, exp: now.Add(ttl)}
	c.mu.Unlock()
}
func (c *ttlCache[K, V]) SetIfExpired(k K, v V, ttl time.Duration) bool {
	if c == nil {
		return true
	}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, hit := c.m[k]; hit && !now.After(e.exp) {
		return false
	}
	c.evictLocked(k, now)
	c.m[k] = cacheEntry[V]{val: v, exp: now.Add(ttl)}
	return true
}
func (c *ttlCache[K, V]) Delete(k K) {
	if c != nil {
		c.mu.Lock()
		delete(c.m, k)
		c.mu.Unlock()
	}
}
