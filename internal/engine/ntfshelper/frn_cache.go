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

// BoundedFRNCache is a strictly bounded LRU cache of NTFS directory FRN -> ancestor entries
// plus bounded per-caller FRN directory authorization memoization (v0.1.4).
type BoundedFRNCache struct {
	mu       sync.Mutex
	capacity int
	ll       *list.List
	items    map[uint64]*list.Element

	// authByCaller memoizes caller.CanEnumerateDir results keyed by (callerID, dirFRN)
	// so MFT enumeration never re-opens hundreds of thousands of disk handles (v0.1.4).
	authByCaller map[string]map[uint64]bool
	authCount    int
}

// NewBoundedFRNCache creates an LRU FRN/ancestor cache with hard entry limit capacity.
func NewBoundedFRNCache(capacity int) *BoundedFRNCache {
	if capacity <= 0 {
		capacity = DefaultFRNCacheCapacity
	}
	return &BoundedFRNCache{
		capacity:     capacity,
		ll:           list.New(),
		items:        make(map[uint64]*list.Element, min(capacity, 4096)),
		authByCaller: make(map[string]map[uint64]bool),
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
		prev := el.Value.(DirNode)
		el.Value = node
		c.ll.MoveToFront(el)
		if prev.ParentFRN != node.ParentFRN || prev.Name != node.Name || prev.IsReparse != node.IsReparse || prev.Sequence != node.Sequence {
			c.invalidateDirAuthLocked(node.FRN)
		}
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
		c.invalidateDirAuthLocked(old.FRN)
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
	c.invalidateDirAuthLocked(frn)
}

// Clear drops all cached directory nodes and memoized caller authorizations.
func (c *BoundedFRNCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ll.Init()
	c.items = make(map[uint64]*list.Element)
	c.authByCaller = make(map[string]map[uint64]bool)
	c.authCount = 0
}

// GetDirAuth returns a memoized caller directory authorization decision for frn.
func (c *BoundedFRNCache) GetDirAuth(callerID string, frn uint64) (allowed bool, ok bool) {
	if c == nil || callerID == "" || frn == 0 {
		return false, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	m, exists := c.authByCaller[callerID]
	if !exists {
		return false, false
	}
	allowed, ok = m[frn]
	return allowed, ok
}

// SetDirAuth memoizes a caller directory authorization decision for frn within the cache's hard bound.
func (c *BoundedFRNCache) SetDirAuth(callerID string, frn uint64, allowed bool) {
	if c == nil || callerID == "" || frn == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.authCount >= c.capacity {
		// Bounded reset keeps memory strictly capped without unbounded growth.
		c.authByCaller = make(map[string]map[uint64]bool)
		c.authCount = 0
	}
	m, exists := c.authByCaller[callerID]
	if !exists {
		m = make(map[uint64]bool, 64)
		c.authByCaller[callerID] = m
	}
	if _, already := m[frn]; !already {
		c.authCount++
	}
	m[frn] = allowed
}

// InvalidateDirAuth evicts any cached caller authorization for frn (e.g. on USN_REASON_SECURITY_CHANGE).
func (c *BoundedFRNCache) InvalidateDirAuth(frn uint64) {
	if c == nil || frn == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalidateDirAuthLocked(frn)
}

func (c *BoundedFRNCache) invalidateDirAuthLocked(frn uint64) {
	for callerID, m := range c.authByCaller {
		if _, exists := m[frn]; exists {
			delete(m, frn)
			c.authCount--
			if len(m) == 0 {
				delete(c.authByCaller, callerID)
			}
		}
	}
}

// AuthorizeDirChain checks caller.CanEnumerateDir along an ancestor chain while memoizing every
// unique directory FRN in both localAuth and cache so each directory is checked at most once.
func AuthorizeDirChain(
	caller CallerSession,
	cache *BoundedFRNCache,
	ancestorDirs []string,
	ancestorFRNs []uint64,
	localAuth map[uint64]bool,
) bool {
	return AuthorizeDirChainWithDepth(caller, cache, ancestorDirs, ancestorFRNs, localAuth, 0)
}

// AuthorizeDirChainWithDepth checks caller.CanEnumerateDir along ancestorDirs up to maxExplicitDepth
// (0 means verify every ancestor; >0 verifies root + directories up to depth maxExplicitDepth and
// inherits the verified parent's allow for deeper non-reparse subdirectories, avoiding hundreds of
// thousands of redundant CreateFileW syscalls during full-drive MFT enumeration; v0.1.5).
func AuthorizeDirChainWithDepth(
	caller CallerSession,
	cache *BoundedFRNCache,
	ancestorDirs []string,
	ancestorFRNs []uint64,
	localAuth map[uint64]bool,
	maxExplicitDepth int,
) bool {
	if caller == nil {
		return false
	}
	callerID := caller.CallerID()
	limit := len(ancestorDirs)
	if maxExplicitDepth > 0 && maxExplicitDepth+1 < limit {
		limit = maxExplicitDepth + 1
	}
	for i := 0; i < limit; i++ {
		dir := ancestorDirs[i]
		var frn uint64
		if i < len(ancestorFRNs) {
			frn = ancestorFRNs[i]
		}
		if frn != 0 && localAuth != nil {
			if allowed, ok := localAuth[frn]; ok {
				if !allowed {
					return false
				}
				continue
			}
		}
		if frn != 0 && cache != nil {
			if allowed, ok := cache.GetDirAuth(callerID, frn); ok {
				if localAuth != nil {
					localAuth[frn] = allowed
				}
				if !allowed {
					return false
				}
				continue
			}
		}
		allowed := caller.CanEnumerateDir(dir)
		if frn != 0 {
			if localAuth != nil {
				localAuth[frn] = allowed
			}
			if cache != nil {
				cache.SetDirAuth(callerID, frn, allowed)
			}
		}
		if !allowed {
			return false
		}
	}
	return true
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
	nativePath, ancestorDirs, _, underRoot, hitReparse, complete = c.ResolvePathWithFRNs(parentFRN, leafName, rootFRN, rootPath)
	return nativePath, ancestorDirs, underRoot, hitReparse, complete
}

// ResolvePathWithFRNs is like ResolvePathUnderRoot and additionally returns ancestorFRNs
// aligned 1:1 with ancestorDirs for O(1) FRN-keyed authorization memoization.
func (c *BoundedFRNCache) ResolvePathWithFRNs(
	parentFRN uint64,
	leafName string,
	rootFRN uint64,
	rootPath string,
) (nativePath string, ancestorDirs []string, ancestorFRNs []uint64, underRoot bool, hitReparse bool, complete bool) {
	if parentFRN == 0 || rootFRN == 0 {
		return "", nil, nil, false, false, false
	}
	rootTrim := strings.TrimRight(rootPath, `\`)
	if len(rootTrim) == 2 && rootTrim[1] == ':' {
		rootTrim += `\`
	}

	if parentFRN == rootFRN {
		return joinWinPath(rootTrim, leafName), []string{rootPath}, []uint64{rootFRN}, true, false, true
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	var segments []string
	var segFRNs []uint64
	visited := make(map[uint64]struct{}, 16)
	cur := parentFRN

	for depth := 0; depth < maxAncestorDepth; depth++ {
		if cur == rootFRN {
			// Build ancestor directory chain from root downward.
			ancestors := make([]string, 0, len(segments)+1)
			frns := make([]uint64, 0, len(segments)+1)
			acc := rootTrim
			ancestors = append(ancestors, rootPath)
			frns = append(frns, rootFRN)
			for i := len(segments) - 1; i >= 0; i-- {
				acc = joinWinPath(acc, segments[i])
				ancestors = append(ancestors, acc)
				frns = append(frns, segFRNs[i])
			}
			full := acc
			if leafName != "" {
				full = joinWinPath(acc, leafName)
			}
			return full, ancestors, frns, true, false, true
		}
		if _, seen := visited[cur]; seen {
			return "", nil, nil, false, false, false
		}
		visited[cur] = struct{}{}

		el, ok := c.items[cur]
		if !ok {
			return "", nil, nil, false, false, false
		}
		node := el.Value.(DirNode)
		if node.IsReparse {
			// NEVER follow descendants behind a reparse point / junction (Spec IDX-001, IDX-005).
			return "", nil, nil, false, true, true
		}
		if node.ParentFRN == 0 || node.ParentFRN == cur {
			// Reached volume root without hitting rootFRN => outside requested scope!
			return "", nil, nil, false, false, true
		}
		segments = append(segments, node.Name)
		segFRNs = append(segFRNs, cur)
		cur = node.ParentFRN
	}
	return "", nil, nil, false, false, false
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
