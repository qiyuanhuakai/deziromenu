package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func isolatedWatch(t *testing.T) (*Engine, model.Source) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "files")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "before.txt"), []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	e, err := Open(Options{StateDir: filepath.Join(base, "state"), IndexDir: filepath.Join(base, "index"), DisableWatchers: true, IdleTrimDelay: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	})
	a, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, NamePolicy: model.NamePolicy{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := e.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	return e, a.Source
}

func deliverWatch(e *Engine, s model.Source, ev platform.WatchEvent) {
	e.handleWatchEvent(s.SourceID, s.Incarnation, ev)
	e.flushDirtySubtrees(s.SourceID, s.Incarnation)
}

func TestDuplicateRemoveLeavesOverlayAndIdleDeadlineAlone(t *testing.T) {
	e, s := isolatedWatch(t)
	p := filepath.Join(s.NativeRoot, "before.txt")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	ev := platform.WatchEvent{Kind: platform.WatchEventRemove, Path: p}
	deliverWatch(e, s, ev)
	prior, when, writes := e.DeltaStats(), e.pendingIdleUnix.Load(), e.ShardPublishCount()
	if prior.MaskedBaseDocs == 0 {
		t.Fatal("not masked")
	}
	for range 4 {
		deliverWatch(e, s, ev)
	}
	if e.DeltaStats() != prior || e.pendingIdleUnix.Load() != when || writes != e.ShardPublishCount() {
		t.Fatalf("duplicate removal changed overlay/activity: %+v -> %+v", prior, e.DeltaStats())
	}
}

func TestReplacingNewDirectoryDropsOnlySupersededChildren(t *testing.T) {
	e, s := isolatedWatch(t)
	dir := filepath.Join(s.NativeRoot, "刚添加 folder")
	mk := func(name string) {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name+".txt"), []byte("child"), 0600); err != nil {
			t.Fatal(err)
		}
		deliverWatch(e, s, platform.WatchEvent{Kind: platform.WatchEventCreate, Path: dir, IsDir: true})
	}
	check := func(word string, want int) {
		ast, _ := query.Parse(word)
		b := e.Search(t.Context(), model.SearchRequest{RequestID: word, Scope: model.ScopeFiles, Query: ast, Limit: 5})
		if len(b.Items) != want {
			t.Errorf("%s got %d, want %d", word, len(b.Items), want)
		}
	}
	mk("displaced")
	check("displaced", 1)
	if err := os.Rename(dir, filepath.Join(filepath.Dir(s.NativeRoot), "aside")); err != nil {
		t.Fatal(err)
	}
	mk("replacement")
	check("displaced", 0)
	check("replacement", 1)
	check("before", 1)
}

func TestMaintenanceSkipsTransientFileAndUnchangedState(t *testing.T) {
	e, s := isolatedWatch(t)
	p := filepath.Join(s.NativeRoot, "temporary.txt")
	before := e.ShardPublishCount()
	if err := os.WriteFile(p, []byte("temp"), 0600); err != nil {
		t.Fatal(err)
	}
	deliverWatch(e, s, platform.WatchEvent{Kind: platform.WatchEventCreate, Path: p})
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	deliverWatch(e, s, platform.WatchEvent{Kind: platform.WatchEventRemove, Path: p})
	e.maintain(time.Now().Add(e.deltaCompactQuiet + time.Second))
	if e.ShardPublishCount() != before || e.hasPendingDelta() {
		t.Fatalf("rewrote identical shard or retained changes: writes %d -> %d, %+v", before, e.ShardPublishCount(), e.DeltaStats())
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.saveStateLocked(); err != nil {
		t.Fatal(err)
	}
	old, err := os.Stat(e.stateFilePath())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.saveStateLocked(); err != nil {
		t.Fatal(err)
	}
	current, err := os.Stat(e.stateFilePath())
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(old, current) {
		t.Fatal("replaced unchanged state file")
	}
}

func TestMaintenanceSleepsAfterTrimAndCoalescesWakeups(t *testing.T) {
	e := &Engine{maintenanceWake: make(chan struct{}, 1), idleTrimDelay: time.Minute}
	if next := e.maintain(time.Now()); !next.IsZero() {
		t.Fatalf("idle wake %v", next)
	}
	for range 10 {
		e.touchActivity()
	}
	if len(e.maintenanceWake) != 1 {
		t.Fatal("missing first wake after idle")
	}
	<-e.maintenanceWake
	e.touchActivity()
	if len(e.maintenanceWake) != 0 {
		t.Fatal("repeated wake for every query")
	}
	deadline := time.Unix(0, e.pendingIdleUnix.Load()).Add(e.idleTrimDelay)
	if next := e.maintain(time.Now()); !deadline.Equal(next) {
		t.Fatalf("idle timer not extended: %v", next)
	}
}

func TestOverflowCoalescesUntilCooldown(t *testing.T) {
	e, s := isolatedWatch(t)
	ev := platform.WatchEvent{Kind: platform.WatchEventOverflow, Path: s.NativeRoot}
	for range 5 {
		deliverWatch(e, s, ev)
	}
	e.mu.RLock()
	sr := e.sources[s.SourceID]
	due := sr.lastFullScan.Add(minOverflowRescanCooldown)
	if !sr.overflowPending || sr.status.State != model.SourceStateCatchingUp {
		t.Error("overflow not pending")
	}
	e.mu.RUnlock()
	before := e.ShardPublishCount()
	if next := e.maintain(due.Add(-time.Second)); !next.Equal(due) {
		t.Fatalf("next=%v want %v", next, due)
	}
	if e.ShardPublishCount() != before {
		t.Fatal("scanned before cooldown")
	}
	e.maintain(due)
	e.maintain(due.Add(time.Second))
	if e.ShardPublishCount() != before+1 {
		t.Fatalf("full publications %d -> %d", before, e.ShardPublishCount())
	}
}

func TestPanelAndAutomaticTrimOnlyOncePerIdlePeriod(t *testing.T) {
	e, _ := isolatedWatch(t)
	hidden := protocol.MemoryTrimParams{PanelHidden: true, ClearCaches: true, TrimWorkingSet: true}
	reclaim := func() bool {
		t.Helper()
		result, err := e.TrimMemoryWithParams(t.Context(), hidden)
		if err != nil {
			t.Fatal(err)
		}
		return result.WorkingSetTrimmed
	}
	deadline := func() time.Time {
		return time.Unix(0, e.pendingIdleUnix.Load()).Add(e.idleTrimDelay)
	}
	original := deadline()
	if !reclaim() {
		t.Fatal("initial panel trim failed")
	}
	if next := e.maintain(original); !next.IsZero() || e.IdleTrimCount() != 0 {
		t.Fatalf("automatic trim ran again after the panel had already reclaimed the same idle period: count=%d, next=%v", e.IdleTrimCount(), next)
	}
	if reclaim() {
		t.Fatal("duplicate panel trim")
	}
	e.touchActivity()
	if next := e.maintain(deadline()); !next.IsZero() || e.IdleTrimCount() != 1 {
		t.Fatalf("the next search did not rearm automatic idle trim: count=%d, next=%v", e.IdleTrimCount(), next)
	}
	if reclaim() {
		t.Fatal("panel trim repeated the automatic trim")
	}
	// A user-initiated trim is always allowed.
	if r, err := e.TrimMemory(t.Context()); err != nil || !r.WorkingSetTrimmed {
		t.Fatal(r, err)
	}
	e.touchActivity()
	if !reclaim() {
		t.Fatal("fresh activity did not rearm panel trim")
	}
}

func TestIdleReleaseDefersForReaderAndCompetesWithDeadline(t *testing.T) {
	e, _ := isolatedWatch(t)
	hidden := protocol.MemoryTrimParams{PanelHidden: true, ClearCaches: true, TrimWorkingSet: true}
	stamp := e.pendingIdleUnix.Load()
	due := time.Unix(0, stamp).Add(e.idleTrimDelay)
	func() {
		s, id := e.acquireCurrentSnapshot(nil)
		defer s.Release(id)
		if r, err := e.TrimMemoryWithParams(t.Context(), hidden); err != nil || r.WorkingSetTrimmed {
			t.Fatal(r, err)
		}
		if next := e.maintain(due); !next.After(due) || e.pendingIdleUnix.Load() != stamp {
			t.Fatalf("busy reader should retain one retry: %v", next)
		}
	}()
	start := make(chan struct{})
	done := make(chan bool, 2)
	go func() {
		<-start
		e.maintain(due)
		done <- e.IdleTrimCount() == 1
	}()
	go func() {
		<-start
		r, err := e.TrimMemoryWithParams(t.Context(), hidden)
		if err != nil {
			t.Error(err)
		}
		done <- err == nil && r.WorkingSetTrimmed
	}()
	close(start)
	if a, b := <-done, <-done; a == b || e.pendingIdleUnix.Load() != 0 {
		t.Fatalf("wanted exactly one reclaim, got %t, %t", a, b)
	}
}
