package core_test

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

type concurrencyTrackingBackend struct {
	mu          sync.Mutex
	enumRecords []ntfshelper.MetadataRecord
	batchDelay  time.Duration
	curActive   atomic.Int32
	maxActive   atomic.Int32
	enumCalls   atomic.Int32
}

func (b *concurrencyTrackingBackend) IsElevated() bool { return true }

func (b *concurrencyTrackingBackend) EnumRoot(
	ctx context.Context,
	volume, rootPath string,
	excludePaths []string,
	batchSize int,
	caller ntfshelper.CallerSession,
	cache *ntfshelper.BoundedFRNCache,
	emit func(ntfshelper.EnumRootBatch) error,
) error {
	cur := b.curActive.Add(1)
	defer b.curActive.Add(-1)
	b.enumCalls.Add(1)
	for {
		prev := b.maxActive.Load()
		if cur <= prev || b.maxActive.CompareAndSwap(prev, cur) {
			break
		}
	}

	b.mu.Lock()
	recs := append([]ntfshelper.MetadataRecord(nil), b.enumRecords...)
	delay := b.batchDelay
	b.mu.Unlock()

	if batchSize <= 0 || batchSize > 500 {
		batchSize = 500
	}
	for off := 0; off < len(recs); off += batchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		if delay > 0 {
			time.Sleep(delay)
		}
		end := off + batchSize
		isLast := false
		if end >= len(recs) {
			end = len(recs)
			isLast = true
		}
		var cp *ntfshelper.JournalCheckpoint
		if isLast {
			cp = &ntfshelper.JournalCheckpoint{
				Volume:    volume,
				JournalID: 909,
				NextUSN:   4096,
			}
		}
		if err := emit(ntfshelper.EnumRootBatch{
			Records:    recs[off:end],
			Checkpoint: cp,
			Done:       isLast,
		}); err != nil {
			return err
		}
	}
	if len(recs) == 0 {
		return emit(ntfshelper.EnumRootBatch{
			Checkpoint: &ntfshelper.JournalCheckpoint{Volume: volume, JournalID: 909, NextUSN: 4096},
			Done:       true,
		})
	}
	return nil
}

func (b *concurrencyTrackingBackend) ReadJournal(
	ctx context.Context,
	volume, rootPath string,
	journalID uint64,
	startUSN int64,
	maxRecords int,
	caller ntfshelper.CallerSession,
	cache *ntfshelper.BoundedFRNCache,
) (ntfshelper.ReadJournalResult, error) {
	return ntfshelper.ReadJournalResult{}, nil
}

// TestV014_LiveThrottledScanProgressDuringOrdinaryWalk proves that ordinary directory walks
// stream live EventIndexStatus progress ticks (State=scanning, Counts.Scanned > 0, Mode=directory_walk)
// before completing with State=ready and full Counts.Indexed.
func TestV014_LiveThrottledScanProgressDuringOrdinaryWalk(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "tree")
	for d := 0; d < 25; d++ {
		dir := filepath.Join(root, fmt.Sprintf("dir_%02d", d))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for f := 0; f < 100; f++ {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("file_%03d.txt", f)), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	eng, err := core.Open(core.Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	_, evCh, _, _ := eng.Subscribe(0)
	var mu sync.Mutex
	var statusEvents []model.IndexStatus
	stopCollect := make(chan struct{})
	var collectWG sync.WaitGroup
	collectWG.Add(1)
	go func() {
		defer collectWG.Done()
		for {
			select {
			case <-stopCollect:
				return
			case ev := <-evCh:
				if ev.Topic == protocol.EventIndexStatus {
					if st, ok := ev.Payload.(model.IndexStatus); ok {
						mu.Lock()
						statusEvents = append(statusEvents, st)
						mu.Unlock()
					}
				}
			}
		}
	}()

	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeDirectoryWalk,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	close(stopCollect)
	collectWG.Wait()

	mu.Lock()
	defer mu.Unlock()
	sawScanningWithProgress := false
	sawReadyWithIndexed := false
	for _, st := range statusEvents {
		if st.SourceID != addRes.Source.SourceID {
			continue
		}
		if st.State == model.SourceStateScanning && st.Counts.Scanned > 0 && st.Mode == model.SourceModeDirectoryWalk {
			sawScanningWithProgress = true
		}
		if st.State == model.SourceStateReady && st.Counts.Indexed >= 2500 {
			sawReadyWithIndexed = true
		}
	}
	if !sawScanningWithProgress {
		t.Fatalf("expected live throttled EventIndexStatus with State=scanning and Counts.Scanned>0 during 2,500+ file walk; got %d events: %+v", len(statusEvents), statusEvents)
	}
	if !sawReadyWithIndexed {
		t.Fatalf("expected final EventIndexStatus with State=ready and Counts.Indexed>=2500; got %+v", statusEvents)
	}
}

// TestV014_NoConcurrentDuplicateScansAndLiveNTFSProgress proves:
//  1. Firing 6 concurrent RebuildIndex calls on the same source NEVER runs overlapping full scans (maxActive == 1).
//  2. NTFS MFT enumeration streams live throttled EventIndexStatus ticks (State=scanning, Mode=ntfs_accelerated, Counts.Scanned > 0)
//     and finishes cleanly via pointer-free CompactWalkBuilder with State=ready.
//  3. Background NTFS helper watcher automatically detects helper coming online WITHOUT any manual poll
//     and upgrades existing auto sources + broadcasts EventIndexStatus.
func TestV014_NoConcurrentDuplicateScansAndLiveNTFSProgress(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS FSType/volume acceleration test")
	}

	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "seed.txt"), []byte("seed"), 0o600)

	// Build 3,000 synthetic MFT records so live progress ticks fire across batches.
	recs := make([]ntfshelper.MetadataRecord, 0, 3000)
	nowNS := time.Now().UnixNano()
	for i := 0; i < 3000; i++ {
		name := fmt.Sprintf("mft_live_%05d.txt", i)
		recs = append(recs, ntfshelper.MetadataRecord{
			FRN:             uint64(10000 + i),
			NativePath:      filepath.Join(root, name),
			Name:            name,
			SizeBytes:       64,
			SizeKnown:       true,
			ModTimeUnixNano: nowNS,
		})
	}

	ln := newTestMemListener()
	defer ln.Close()
	backend := &concurrencyTrackingBackend{
		enumRecords: recs,
		batchDelay:  30 * time.Millisecond,
	}
	srv, err := ntfshelper.NewHelperServer(ntfshelper.ServerOptions{
		Listener: ln,
		Backend:  backend,
		FallbackAuthorizer: func(net.Conn) (ntfshelper.CallerSession, error) {
			return allowAllCaller{}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewHelperServer: %v", err)
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	go func() { _ = srv.Serve(srvCtx) }()

	// Helper starts OFFLINE so initial AddSource falls back to directory_walk!
	var helperOnline atomic.Bool
	dialer := func(ctx context.Context) (net.Conn, error) {
		if !helperOnline.Load() {
			return nil, ntfshelper.ErrHelperUnavailable
		}
		return ln.Dial(ctx)
	}

	base := t.TempDir()
	eng, err := core.Open(core.Options{
		StateDir:         filepath.Join(base, "state"),
		IndexDir:         filepath.Join(base, "index"),
		NTFSHelperClient: ntfshelper.NewHelperClientWithDialer(dialer),
		NTFSProbeTTL:     40 * time.Millisecond,
		DisableWatchers:  true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeAuto,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(initial): %v", err)
	}
	if st := eng.IndexStatus(addRes.Source.SourceID).Statuses[0]; st.Mode != model.SourceModeDirectoryWalk {
		t.Fatalf("expected initial directory_walk fallback, got %+v", st)
	}

	// Subscribe to events BEFORE bringing NTFS helper online (testing AUTOMATIC background detection!).
	_, evCh, _, _ := eng.Subscribe(0)
	var mu sync.Mutex
	var statusEvents []model.IndexStatus
	stopCollect := make(chan struct{})
	var collectWG sync.WaitGroup
	collectWG.Add(1)
	go func() {
		defer collectWG.Done()
		for {
			select {
			case <-stopCollect:
				return
			case ev := <-evCh:
				if ev.Topic == protocol.EventIndexStatus {
					if st, ok := ev.Payload.(model.IndexStatus); ok {
						mu.Lock()
						statusEvents = append(statusEvents, st)
						mu.Unlock()
					}
				}
			}
		}
	}()

	// Flip NTFS helper ONLINE WITHOUT calling IndexStatus/DiagnosticsSummary manually!
	helperOnline.Store(true)

	// Wait until background helper watcher automatically upgrades and finishes NTFS scan.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		upgradedReady := false
		for _, st := range statusEvents {
			if st.SourceID == addRes.Source.SourceID && st.Mode == model.SourceModeNTFSAccelerated && st.State == model.SourceStateReady && st.Counts.Indexed >= 3000 {
				upgradedReady = true
				break
			}
		}
		mu.Unlock()
		if upgradedReady {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}

	// Now fire 6 concurrent RebuildIndex calls on the same source and assert maxActive == 1!
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = eng.RebuildIndex(addRes.Source.SourceID, "names")
		}()
	}
	wg.Wait()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(after concurrent rebuilds): %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	close(stopCollect)
	collectWG.Wait()

	if maxA := backend.maxActive.Load(); maxA != 1 {
		t.Fatalf("expected maxActive concurrent full scans per source == 1, got %d", maxA)
	}

	mu.Lock()
	defer mu.Unlock()
	sawNTFSScanningProgress := false
	sawNTFSReady := false
	for _, st := range statusEvents {
		if st.SourceID != addRes.Source.SourceID {
			continue
		}
		if st.Mode == model.SourceModeNTFSAccelerated && st.State == model.SourceStateScanning && st.Counts.Scanned > 0 {
			sawNTFSScanningProgress = true
		}
		if st.Mode == model.SourceModeNTFSAccelerated && st.State == model.SourceStateReady && st.Counts.Indexed >= 3000 {
			sawNTFSReady = true
		}
	}
	if !sawNTFSScanningProgress {
		t.Fatalf("expected live NTFS EventIndexStatus with State=scanning and Counts.Scanned>0; got %d events", len(statusEvents))
	}
	if !sawNTFSReady {
		t.Fatalf("expected background NTFS helper watcher to auto-upgrade source to Ready with >=3000 MFT records")
	}
}
