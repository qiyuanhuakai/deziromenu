//go:build windows

package windows

import (
	"runtime/debug"
	"runtime/metrics"
	"sync"
)

// The runtime normally scans even an idle heap after roughly two minutes.
// On Windows that faults the retained catalog, font and renderer pages back
// into the working set. While hidden, collect on memory pressure instead.
// Only the main GUI process owns a hiddenHeap.
type hiddenHeap struct {
	mu         sync.Mutex
	generation uint64
	pending    bool
	parked     bool
	percent    int
	limit      int64
}

// Start synchronously with the visibility check. A hotkey or native restore
// can invalidate the request while FreeOSMemory is still running.
func (p *Port) ReclaimHiddenPanel() {
	h := &p.panelHeap
	generation := h.request()
	if generation == 0 {
		return
	}
	go func() {
		debug.FreeOSMemory()
		h.park(generation, trimWorkingSet)
	}()
}

func (h *hiddenHeap) request() uint64 {
	h.mu.Lock()
	defer h.mu.Unlock()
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

func (h *hiddenHeap) park(generation uint64, trim func() error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if generation != h.generation || !h.pending {
		return
	}
	h.pending = false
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
	_ = trim()
}

// ResumePanel restores the exact previous settings before allocating a new
// window or processing a query. It never waits for the initial collection.
func (p *Port) ResumePanel() {
	h := &p.panelHeap
	h.mu.Lock()
	defer h.mu.Unlock()
	h.generation++
	h.pending = false
	if h.parked {
		debug.SetGCPercent(h.percent)
		debug.SetMemoryLimit(h.limit)
		h.parked = false
	}
}
