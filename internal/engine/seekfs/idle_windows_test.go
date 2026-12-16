package seekfs

import (
	"context"
	"math"
	"os"
	"runtime/debug"
	"runtime/metrics"
	"testing"
	"testing/synctest"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/idleheap"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func heapMetric(key string) uint64 {
	s := []metrics.Sample{{Name: key}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

const percentMetric = "/gc/gogc:percent"
const forcedMetric = "/gc/cycles/forced:gc-cycles"

func TestDaemonIdlePolicyTracksWorkerAcknowledgements(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(81))
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(256 << 20))
	late := standbyPipe(t, func(n int32) response { return response{MenuStandby: n > 1} })
	e, timer := newStandbyEngine(t, endpoint{}, late.endpoint)
	e.idleHeap = &idleheap.Heap{}
	defer e.idleHeap.Resume()
	e.trimIdle = false
	start := heapMetric(forcedMetric)
	e.pauseWorkers(timer, nil)
	if !e.idleRequested || heapMetric(percentMetric) != 81 {
		t.Fatal("paused with an outstanding worker")
	}
	e.pauseWorkers(timer, nil)
	if e.idleRequested || heapMetric(percentMetric) != math.MaxUint64 || heapMetric(forcedMetric) != start || late.trims.Load() != 0 || debug.SetMemoryLimit(-1) >= 256<<20 {
		t.Fatal("cache-preserving standby must not force a collection or evict the index")
	}
	e.mu.Lock()
	e.beginSearchLocked(false, false)
	e.mu.Unlock()
	if heapMetric(percentMetric) != 81 || debug.SetMemoryLimit(-1) != 256<<20 {
		t.Fatal("query inherited dormant heap policy")
	}
}

func TestNewActivityCancelsDeferredDaemonTrim(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e, timer := newStandbyEngine(t, endpoint{}, endpoint{})
		e.idleHeap = &idleheap.Heap{}
		defer e.idleHeap.Resume()
		start := heapMetric(forcedMetric)
		request := protocol.MemoryTrimParams{PanelHidden: true, TrimWorkingSet: true}
		got, err := e.TrimMemoryWithParams(t.Context(), request)
		if err != nil || got.WorkingSetTrimmed || got.Before != got.After || heapMetric(forcedMetric) != start {
			t.Fatal("synchronous trim during IPC reply")
		}
		e.pauseWorkers(timer, nil)
		e.mu.Lock()
		e.interruptStandbyLocked()
		e.mu.Unlock()
		time.Sleep(time.Second)
		synctest.Wait()
		if heapMetric(forcedMetric) != start {
			t.Fatal("reconfiguration raced a stale trim")
		}
	})
}

// Exercise the real controller loop with a private listener, no elevation,
// no worker, and no drives. Status requests may not restart the trim timer.
func TestControllerSleepsBetweenRequests(t *testing.T) {
	defer debug.SetGCPercent(debug.SetGCPercent(83))
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(256 << 20))
	id := SessionProfile(tempPaths(t, t.TempDir()).PortableID)
	if id == "" {
		t.Fatal("missing isolated namespace")
	}
	name, err := id.controlPipe()
	if err != nil {
		t.Fatal(err)
	}
	ln, err := platform.ListenIPC(name)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	var serveErr error
	go func() {
		defer close(done)
		serveErr = serveSession(ln, &volumeSession{ctx: t.Context()})
	}()
	defer func() { _ = ln.Close(); <-done }()
	request := func(action string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		r, err := id.controlRequest(ctx, os.Getpid(), sessionRequest{Action: action})
		if err != nil || !r.Parked || r.PID != 0 || r.ControllerPID != os.Getpid() {
			t.Fatalf("%s: %+v %v", action, r, err)
		}
	}
	request("status")
	eventually(t, "controller sleeps", func() bool { return heapMetric(percentMetric) == math.MaxUint64 })
	if debug.SetMemoryLimit(-1) >= 256<<20 {
		t.Fatal("unbounded controller heap")
	}
	before := heapMetric(forcedMetric)
	for range 4 {
		request("status")
	}
	request("park")
	time.Sleep(1200 * time.Millisecond)
	if heapMetric(forcedMetric) != before {
		t.Fatal("controller trimmed again on status")
	}
	request("stop")
	<-done
	if serveErr != nil || heapMetric(percentMetric) != 83 || debug.SetMemoryLimit(-1) != 256<<20 {
		t.Fatalf("controller shutdown: %v", serveErr)
	}
}
