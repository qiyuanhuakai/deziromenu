package core

import (
	"container/list"
	"sync"
)

// BoundedByteCache is a thread-safe byte-bounded LRU cache used for both the 32 MiB filename query cache
// and the 32 MiB content posting/snippet cache (Spec §15.2).
type BoundedByteCache[V any] struct {
	mu       sync.Mutex
	maxBytes int64
	curBytes int64
	ll       *list.List
	items    map[string]*list.Element
}

type cacheEntry[V any] struct {
	key   string
	val   V
	bytes int64
}

// NewBoundedByteCache creates a byte-bounded LRU cache.
func NewBoundedByteCache[V any](maxBytes int64) *BoundedByteCache[V] {
	if maxBytes <= 0 {
		maxBytes = 32 << 20
	}
	return &BoundedByteCache[V]{
		maxBytes: maxBytes,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

// Get retrieves a value and promotes it to MRU.
func (c *BoundedByteCache[V]) Get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.ll.MoveToFront(el)
		return el.Value.(*cacheEntry[V]).val, true
	}
	var zero V
	return zero, false
}

// Put stores a value with its estimated byte weight, evicting LRU entries until within maxBytes.
func (c *BoundedByteCache[V]) Put(key string, val V, sizeBytes int64) {
	if sizeBytes <= 0 {
		sizeBytes = 64
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if sizeBytes > c.maxBytes {
		return
	}
	if el, ok := c.items[key]; ok {
		entry := el.Value.(*cacheEntry[V])
		c.curBytes -= entry.bytes
		entry.val = val
		entry.bytes = sizeBytes
		c.curBytes += sizeBytes
		c.ll.MoveToFront(el)
	} else {
		entry := &cacheEntry[V]{key: key, val: val, bytes: sizeBytes}
		el := c.ll.PushFront(entry)
		c.items[key] = el
		c.curBytes += sizeBytes
	}

	for c.curBytes > c.maxBytes && c.ll.Len() > 0 {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.ll.Remove(back)
		entry := back.Value.(*cacheEntry[V])
		delete(c.items, entry.key)
		c.curBytes -= entry.bytes
	}
}

// Clear drops all cached entries and resets tracked byte usage to 0 (Spec §15.2, AC-MEM-03).
func (c *BoundedByteCache[V]) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = make(map[string]*list.Element)
	c.curBytes = 0
}

// BytesUsed returns current tracked byte consumption.
func (c *BoundedByteCache[V]) BytesUsed() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.curBytes
}

// Len returns the number of cached entries.
func (c *BoundedByteCache[V]) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}
