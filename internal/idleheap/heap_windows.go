//go:build windows

// Package idleheap manages the Go heap of a dedicated Windows process
// while its service or user interface is dormant. It has no polling loop.
package idleheap

import (
	"runtime/debug"
	"runtime/metrics"
	"sync"
	"time"
)

// The runtime normally scans even an idle heap after roughly two minutes.
// On Windows that faults the retained catalog, font and renderer pages back
// into the working set. While hidden, collect on memory pressure instead.
// There must be only one Heap per process. Its zero value is active.
type Heap struct {
	mu         sync.Mutex
	generation uint64
	pending    bool
	timer      *time.Timer
	trim       func() error
	parked     bool
	percent    int
	limit      int64
}

// Reclaim runs once after a quiet period, outside the activity lock. A
// hotkey, search or reconfiguration invalidates even an in-flight collection.
// A nil trim still releases unused spans, without evicting resident pages.
func (h *Heap) Reclaim(delay time.Duration, trim func() error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := h.requestLocked()
	if id == 0 {
		return
	}
	h.timer = time.AfterFunc(delay, func() {
		h.mu.Lock()
		current := h.pending && id == h.generation
		h.mu.Unlock()
		if current {
			debug.FreeOSMemory()
			h.park(id, trim)
		}
	})
}

// Pause switches to pressure-driven GC without clearing hot caches, forcing
// a collection, or requesting a working set trim.
func (h *Heap) Pause() {
	h.mu.Lock()
	id := h.requestLocked()
	h.mu.Unlock()
	if id != 0 {
		h.park(id, nil)
	}
}

func (h *Heap) requestLocked() uint64 {
	if h.parked || h.pending {
		return 0
	}
	h.generation++
	h.pending = true
	return h.generation
}

// Use the runtime's own definition of managed memory, excluding the pages
// given back to Windows. Leave room for small IPC requests and never raise
// an application- or user-supplied GOMEMLIMIT.
func hiddenLimit(used, previous int64) int64 {
	headroom := min(max(used/2, 8<<20), 16<<20)
	return min(previous, used+headroom)
}

func (h *Heap) park(generation uint64, trim func() error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if generation != h.generation || !h.pending {
		return
	}
	h.pending = false
	h.timer = nil
	samples := []metrics.Sample{
		{Name: "/memory/classes/total:bytes"},
		{Name: "/memory/classes/heap/released:bytes"},
	}
	metrics.Read(samples)
	used := int64(samples[0].Value.Uint64()) - int64(samples[1].Value.Uint64())
	h.limit = debug.SetMemoryLimit(-1)
	debug.SetMemoryLimit(hiddenLimit(used, h.limit))
	// A finite memory limit keeps allocation-driven collection enabled
	// even with GOGC off. Do not run a timer to trim a second time.
	h.percent = debug.SetGCPercent(-1)
	h.parked = true
	h.trim = trim
	if trim != nil {
		_ = trim()
	}
}

// NativeWorkDone handles late UI Automation scans after the original hide.
// Coalesce scans across all monitors. Never wake the Go collector to reclaim
// Windows caches, never run periodically, and honor Pause's no-trim policy.
func (h *Heap) NativeWorkDone(delay time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.parked || h.trim == nil {
		return
	}
	if h.timer != nil {
		h.timer.Stop()
	}
	h.generation++
	id := h.generation
	h.timer = time.AfterFunc(delay, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if id == h.generation && h.parked && h.trim != nil {
			h.timer = nil
			_ = h.trim()
		}
	})
}

// Resume restores the exact previous settings before fresh work starts.
// It never waits on the collection itself.
func (h *Heap) Resume() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	h.generation++
	h.pending = false
	h.trim = nil
	if h.parked {
		debug.SetGCPercent(h.percent)
		debug.SetMemoryLimit(h.limit)
		h.parked = false
	}
}
