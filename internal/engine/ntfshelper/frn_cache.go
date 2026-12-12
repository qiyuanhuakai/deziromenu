package ntfshelper

import (
	"container/list"
	"strings"
	"sync"
)

const maxAncestorDepth = 256

// DirNode holds minimal directory topology metadata for ancestor path resolution ONLY.
// The helper NEVER stores a second full file search index (Spec IDX-005, §11.1).
type DirNode struct {
	FRN       uint64
	ParentFRN uint64
	Sequence  uint16
	Name      string
	IsReparse bool
}

// BoundedFRNCache is a strictly bounded LRU cache of NTFS directory FRN -> ancestor entries.
type BoundedFRNCache struct {
	mu       sync.Mutex
	capacity int
	ll       *list.List
	items    map[uint64]*list.Element
}

// NewBoundedFRNCache creates an LRU FRN/ancestor cache with hard entry limit capacity.
func NewBoundedFRNCache(capacity int) *BoundedFRNCache {
	if capacity <= 0 {
		capacity = DefaultFRNCacheCapacity
	}
	return &BoundedFRNCache{
		capacity: capacity,
		ll:       list.New(),
		items:    make(map[uint64]*list.Element, min(capacity, 4096)),
	}
}

// Put inserts or updates a directory node, evicting LRU entries if capacity is exceeded.
func (c *BoundedFRNCache) Put(node DirNode) {
	if node.FRN == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[node.FRN]; ok {
		el.Value = node
		c.ll.MoveToFront(el)
		return
	}
	el := c.ll.PushFront(node)
	c.items[node.FRN] = el
	for c.ll.Len() > c.capacity {
		back := c.ll.Back()
		if back == nil {
			break
		}
		c.ll.Remove(back)
		old := back.Value.(DirNode)
		delete(c.items, old.FRN)
	}
}

// Get retrieves a directory node by FRN.
func (c *BoundedFRNCache) Get(frn uint64) (DirNode, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[frn]; ok {
		c.ll.MoveToFront(el)
		return el.Value.(DirNode), true
	}
	return DirNode{}, false
}

// Delete removes an FRN from the cache (e.g. on directory deletion or FRN sequence change).
func (c *BoundedFRNCache) Delete(frn uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[frn]; ok {
		c.ll.Remove(el)
		delete(c.items, frn)
	}
}

// Clear drops all cached directory nodes.
func (c *BoundedFRNCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = make(map[uint64]*list.Element)
}

// Len returns the current number of cached directory nodes.
func (c *BoundedFRNCache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ll.Len()
}

// Capacity returns the hard upper bound on cached directory nodes.
func (c *BoundedFRNCache) Capacity() int {
	return c.capacity
}

// ResolvePathUnderRoot walks parent FRN links from parentFRN up to rootFRN.
// Returns (nativePath, ancestorDirs, underRoot, hitReparse, complete):
//   - underRoot is true ONLY if parentFRN is rootFRN or reaches rootFRN strictly without crossing any reparse point.
//   - ancestorDirs lists every directory path from rootPath down to parentFRN (so caller token enumerability can be verified!).
//   - complete is false if an ancestor was evicted or missing (signals caller to refresh/resync).
func (c *BoundedFRNCache) ResolvePathUnderRoot(
	parentFRN uint64,
	leafName string,
	rootFRN uint64,
	rootPath string,
) (nativePath string, ancestorDirs []string, underRoot bool, hitReparse bool, complete bool) {
	if parentFRN == 0 || rootFRN == 0 {
		return "", nil, false, false, false
	}
	rootTrim := strings.TrimRight(rootPath, `\`)
	if len(rootTrim) == 2 && rootTrim[1] == ':' {
		rootTrim += `\`
	}

	if parentFRN == rootFRN {
		return joinWinPath(rootTrim, leafName), []string{rootPath}, true, false, true
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	var segments []string
	visited := make(map[uint64]struct{}, 16)
	cur := parentFRN

	for depth := 0; depth < maxAncestorDepth; depth++ {
		if cur == rootFRN {
			// Build ancestor directory chain from root downward.
			ancestors := make([]string, 0, len(segments)+1)
			acc := rootTrim
			ancestors = append(ancestors, rootPath)
			for i := len(segments) - 1; i >= 0; i-- {
				acc = joinWinPath(acc, segments[i])
				ancestors = append(ancestors, acc)
			}
			full := acc
			if leafName != "" {
				full = joinWinPath(acc, leafName)
			}
			return full, ancestors, true, false, true
		}
		if _, seen := visited[cur]; seen {
			return "", nil, false, false, false
		}
		visited[cur] = struct{}{}

		el, ok := c.items[cur]
		if !ok {
			return "", nil, false, false, false
		}
		node := el.Value.(DirNode)
		if node.IsReparse {
			// NEVER follow descendants behind a reparse point / junction (Spec IDX-001, IDX-005).
			return "", nil, false, true, true
		}
		if node.ParentFRN == 0 || node.ParentFRN == cur {
			// Reached volume root without hitting rootFRN => outside requested scope!
			return "", nil, false, false, true
		}
		segments = append(segments, node.Name)
		cur = node.ParentFRN
	}
	return "", nil, false, false, false
}

func joinWinPath(base, name string) string {
	if name == "" {
		return base
	}
	if strings.HasSuffix(base, `\`) {
		return base + name
	}
	return base + `\` + name
}
