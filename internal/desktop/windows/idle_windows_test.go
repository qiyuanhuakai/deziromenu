//go:build windows

package windows

import (
	"errors"
	"math"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"testing"
)

func TestHiddenLimit(t *testing.T) {
	const mb = 1 << 20
	for _, tt := range []struct{ used, prev, want int64 }{
		{6, 96, 14}, {20, 96, 30}, {52, 96, 68}, {32, 36, 36}, {32, 24, 24},
	} {
		if got := hiddenLimit(tt.used*mb, tt.prev*mb); got != tt.want*mb {
			t.Errorf("used %d, previous %d: got %d bytes, want %d MiB", tt.used, tt.prev, got, tt.want)
		}
	}
}

func runtimeMetric(name string) uint64 {
	s := []metrics.Sample{{Name: name}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// These checks change the Go heap policy of this test process. They must
// remain serial and restore both knobs even when an assertion fails.
func TestIdleHeapResumeAndReopenDuringCollection(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(73))
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(512 << 20))
	p := &Port{}
	defer p.ResumePanel()
	h := &p.panelHeap
	trimmed := 0
	trim := func() error { trimmed++; return nil }
	checkActive := func() {
		t.Helper()
		if n := runtimeMetric("/gc/gogc:percent"); n != 73 || debug.SetMemoryLimit(-1) != 512<<20 {
			t.Fatalf("foreground policy changed: GOGC=%d, limit=%d", n, debug.SetMemoryLimit(-1))
		}
	}
	for cycle := range 3 {
		stale := h.request()
		p.ResumePanel()
		next := h.request()
		if stale == 0 || next == 0 || h.request() != 0 {
			t.Fatal("duplicate hide scheduled another collection")
		}
		h.park(stale, trim)
		checkActive()
		h.park(next, trim)
		if h.request() != 0 || trimmed != cycle+1 {
			t.Fatalf("unexpected idle trims: %d", trimmed)
		}
		if runtimeMetric("/gc/gogc:percent") != math.MaxUint64 || debug.SetMemoryLimit(-1) >= 512<<20 {
			t.Fatal("hidden heap did not switch to a finite, pressure-driven budget")
		}
		if cycle == 2 {
			_ = p.Close()
		} else {
			p.ResumePanel()
		}
		checkActive()
		p.ResumePanel()
		checkActive()
	}
}

func TestIdleHeapPreservesExplicitRuntimeSettings(t *testing.T) {
	// A launcher started with GOGC=off may rely exclusively on GOMEMLIMIT.
	// The user's original policy must also survive a failed native trim.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	const limit = 96 << 20
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(limit))
	p := &Port{}
	defer p.ResumePanel()
	h := &p.panelHeap
	h.park(h.request(), func() error { return errors.New("trim unavailable") })
	if got := debug.SetMemoryLimit(-1); got <= 0 || got > limit {
		t.Fatalf("invalid hidden memory limit %d", got)
	}
	p.ResumePanel()
	if runtimeMetric("/gc/gogc:percent") != math.MaxUint64 || debug.SetMemoryLimit(-1) != limit {
		t.Fatal("explicit runtime settings changed after restoring the launcher")
	}
}

func TestIdleHeapStillCollectsOnAllocationPressure(t *testing.T) {
	p := &Port{}
	defer p.ResumePanel()
	debug.FreeOSMemory()
	h := &p.panelHeap
	h.park(h.request(), func() error { return nil })
	const cycles = "/gc/cycles/automatic:gc-cycles"
	before := runtimeMetric(cycles)
	// Imitate temporary allocations from a hidden IPC operation. No timer
	// or explicit collection may be needed to trigger a pressure cycle.
	for range 96 {
		b := make([]byte, 1<<20)
		b[0] = 1
		runtime.KeepAlive(b)
		if runtimeMetric(cycles) > before {
			return
		}
	}
	t.Fatal("allocation pressure did not trigger automatic collection")
}
