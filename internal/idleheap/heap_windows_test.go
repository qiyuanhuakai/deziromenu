//go:build windows

package idleheap

import (
	"errors"
	"math"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"time"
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
	h := &Heap{}
	defer h.Resume()
	trimmed := 0
	trim := func() error { trimmed++; return nil }
	checkActive := func() {
		t.Helper()
		if n := runtimeMetric("/gc/gogc:percent"); n != 73 || debug.SetMemoryLimit(-1) != 512<<20 {
			t.Fatalf("foreground policy changed: GOGC=%d, limit=%d", n, debug.SetMemoryLimit(-1))
		}
	}
	for cycle := range 3 {
		stale := h.requestLocked()
		h.Resume()
		next := h.requestLocked()
		if stale == 0 || next == 0 || h.requestLocked() != 0 {
			t.Fatal("duplicate hide scheduled another collection")
		}
		h.park(stale, trim)
		checkActive()
		h.park(next, trim)
		if h.requestLocked() != 0 || trimmed != cycle+1 {
			t.Fatalf("unexpected idle trims: %d", trimmed)
		}
		if runtimeMetric("/gc/gogc:percent") != math.MaxUint64 || debug.SetMemoryLimit(-1) >= 512<<20 {
			t.Fatal("hidden heap did not switch to a finite, pressure-driven budget")
		}
		h.Resume()
		checkActive()
		h.Resume()
		checkActive()
	}
}

func TestIdleHeapPreservesExplicitRuntimeSettings(t *testing.T) {
	// A launcher started with GOGC=off may rely exclusively on GOMEMLIMIT.
	// The user's original policy must also survive a failed native trim.
	defer debug.SetGCPercent(debug.SetGCPercent(-1))
	const limit = 96 << 20
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(limit))
	h := &Heap{}
	defer h.Resume()
	h.park(h.requestLocked(), func() error { return errors.New("trim unavailable") })
	if got := debug.SetMemoryLimit(-1); got <= 0 || got > limit {
		t.Fatalf("invalid hidden memory limit %d", got)
	}
	h.Resume()
	if runtimeMetric("/gc/gogc:percent") != math.MaxUint64 || debug.SetMemoryLimit(-1) != limit {
		t.Fatal("explicit runtime settings changed after restoring the launcher")
	}
}

func TestIdleHeapStillCollectsOnAllocationPressure(t *testing.T) {
	h := &Heap{}
	defer h.Resume()
	debug.FreeOSMemory()
	h.park(h.requestLocked(), func() error { return nil })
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

func TestReclaimQuietPeriodAndPause(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(66))
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(144 << 20))
	h := &Heap{}
	defer h.Resume()
	trimmed := make(chan bool, 3)
	trim := func() error { trimmed <- true; return nil }
	h.Reclaim(time.Hour, trim)
	h.Resume()
	h.Pause()
	if runtimeMetric("/gc/gogc:percent") != math.MaxUint64 || debug.SetMemoryLimit(-1) >= 144<<20 {
		t.Fatal("cache-preserving pause did not set a bounded policy")
	}
	h.Resume()
	h.Reclaim(0, trim)
	h.Reclaim(0, trim)
	select {
	case <-trimmed:
	case <-time.After(5 * time.Second):
		t.Fatal("missing final trim")
	}
	h.Resume()
	if runtimeMetric("/gc/gogc:percent") != 66 || debug.SetMemoryLimit(-1) != 144<<20 || len(trimmed) != 0 {
		t.Fatal("unexpected repeat trim or changed foreground policy")
	}
}

func TestNativeActivityRequiresHiddenPanelAndTrimPermission(t *testing.T) {
	var h Heap
	defer h.Resume()
	h.NativeWorkDone(time.Hour)
	if h.timer != nil {
		t.Fatal("foreground scan scheduled a trim")
	}
	h.Pause()
	h.NativeWorkDone(time.Hour)
	if h.timer != nil {
		t.Fatal("no-trim mode scheduled a trim")
	}
	h.Resume()

	calls := make(chan struct{}, 3)
	h.park(h.requestLocked(), func() error { calls <- struct{}{}; return nil })
	<-calls
	h.NativeWorkDone(time.Hour)
	h.NativeWorkDone(time.Millisecond)
	select {
	case <-calls:
	case <-time.After(3 * time.Second):
		t.Fatal("late scan did not release native pages")
	}
	h.mu.Lock()
	ready := h.parked && h.timer == nil
	h.mu.Unlock()
	if !ready || len(calls) != 0 {
		t.Fatal("late cleanup ran repeatedly or resumed the Go heap")
	}
	h.NativeWorkDone(time.Hour)
	h.Resume()
	if h.timer != nil || h.trim != nil || len(calls) != 0 {
		t.Fatal("resume left a delayed trim armed")
	}
}
