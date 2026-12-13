package desktop

import (
	"container/list"
	"fmt"
	"math"
	"strings"
	"sync"
)

// DefaultIconCacheMaxBytes is the compact 6 MiB bounded icon cache budget (v0.1.6 memory discipline).
const DefaultIconCacheMaxBytes int64 = 6 << 20

type iconCacheEntry struct {
	key  string
	data IconData
	size int64
}

// IconCache is a thread-safe bounded LRU cache keyed by target + size + DPI + theme (Spec §9.3, §15.2).
type IconCache struct {
	mu        sync.Mutex
	maxBytes  int64
	usedBytes int64
	ll        *list.List
	items     map[string]*list.Element
	hits      uint64
	misses    uint64
	evictions uint64
}

// NewIconCache constructs an IconCache bounded to maxBytes (defaults to 16 MiB if <= 0).
func NewIconCache(maxBytes int64) *IconCache {
	if maxBytes <= 0 {
		maxBytes = DefaultIconCacheMaxBytes
	}
	return &IconCache{
		maxBytes: maxBytes,
		ll:       list.New(),
		items:    make(map[string]*list.Element),
	}
}

// CacheKey builds a normalized composite key incorporating target, logical size, DPI scale, and theme.
func CacheKey(req IconRequest) string {
	target := req.Key
	if target != "" && req.Path != "" {
		target += "\x00" + req.Path
	}
	if target == "" {
		target = req.Path
	}
	if target == "" {
		target = "ext:" + strings.ToLower(strings.TrimPrefix(strings.TrimSpace(req.Ext), "."))
	}
	size := req.Size
	if size <= 0 {
		size = 32
	}
	dpi := req.DPI
	if dpi <= 0 {
		dpi = 1.0
	}
	dpiBucket := int(math.Round(dpi * 100))
	theme := strings.ToLower(strings.TrimSpace(req.Theme))
	if theme == "" {
		theme = "default"
	}
	return fmt.Sprintf("%s|s=%d|dpi=%d|t=%s", target, size, dpiBucket, theme)
}

// Get retrieves an icon from the LRU cache and promotes it to most-recently-used.
func (c *IconCache) Get(key string) (IconData, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		c.hits++
		ent := elem.Value.(*iconCacheEntry)
		cp := ent.data
		if len(ent.data.Bytes) > 0 {
			cp.Bytes = append([]byte(nil), ent.data.Bytes...)
		}
		return cp, true
	}
	c.misses++
	return IconData{}, false
}

// Put inserts or updates an icon entry, evicting least-recently-used entries to stay within maxBytes.
func (c *IconCache) Put(key string, data IconData) {
	if key == "" || len(data.Bytes) == 0 {
		return
	}
	entrySize := int64(len(data.Bytes)) + int64(len(key)) + 64

	c.mu.Lock()
	defer c.mu.Unlock()

	if entrySize > c.maxBytes {
		// Single icon exceeds entire cache budget; refuse to cache rather than exceed bound.
		return
	}

	cp := data
	cp.Bytes = append([]byte(nil), data.Bytes...)

	if elem, ok := c.items[key]; ok {
		ent := elem.Value.(*iconCacheEntry)
		c.usedBytes -= ent.size
		ent.data = cp
		ent.size = entrySize
		c.usedBytes += entrySize
		c.ll.MoveToFront(elem)
	} else {
		ent := &iconCacheEntry{key: key, data: cp, size: entrySize}
		elem := c.ll.PushFront(ent)
		c.items[key] = elem
		c.usedBytes += entrySize
	}

	for c.usedBytes > c.maxBytes && c.ll.Len() > 0 {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeElementLocked(back)
		c.evictions++
	}
}

// Clear drops all cached entries.
func (c *IconCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = make(map[string]*list.Element)
	c.usedBytes = 0
}

// ShrinkTo trims the LRU cache down to at most targetBytes (used when launcher panel hides).
func (c *IconCache) ShrinkTo(targetBytes int64) {
	if targetBytes < 0 {
		targetBytes = 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.usedBytes > targetBytes && c.ll.Len() > 0 {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.removeElementLocked(back)
		c.evictions++
	}
}

// Stats returns a snapshot of cache usage and hit/miss/eviction metrics.
func (c *IconCache) Stats() IconCacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return IconCacheStats{
		UsedBytes: c.usedBytes,
		MaxBytes:  c.maxBytes,
		Entries:   c.ll.Len(),
		Hits:      c.hits,
		Misses:    c.misses,
		Evictions: c.evictions,
	}
}

func (c *IconCache) removeElementLocked(elem *list.Element) {
	ent := elem.Value.(*iconCacheEntry)
	delete(c.items, ent.key)
	c.ll.Remove(elem)
	c.usedBytes -= ent.size
	if c.usedBytes < 0 {
		c.usedBytes = 0
	}
}
