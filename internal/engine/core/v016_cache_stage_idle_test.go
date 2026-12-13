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
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

type restartTrackingNTFSBackend struct {
	mu               sync.Mutex
	enumRecords      []ntfshelper.MetadataRecord
	journalRes       ntfshelper.ReadJournalResult
	enumCalls        atomic.Int32
	readJournalCalls atomic.Int32
	lastStartUSN     atomic.Int64
	lastJournalID    atomic.Uint64
}

func (b *restartTrackingNTFSBackend) IsElevated() bool { return true }

func (b *restartTrackingNTFSBackend) EnumRoot(
	ctx context.Context,
	volume, rootPath string,
	excludePaths []string,
	batchSize int,
	caller ntfshelper.CallerSession,
	cache *ntfshelper.BoundedFRNCache,
	emit func(ntfshelper.EnumRootBatch) error,
) error {
	b.enumCalls.Add(1)
	b.mu.Lock()
	recs := append([]ntfshelper.MetadataRecord(nil), b.enumRecords...)
	b.mu.Unlock()
	return emit(ntfshelper.EnumRootBatch{
		Records: recs,
		Checkpoint: &ntfshelper.JournalCheckpoint{
			Volume:    volume,
			JournalID: 4242,
			NextUSN:   8000,
		},
		Done: true,
	})
}

func (b *restartTrackingNTFSBackend) ReadJournal(
	ctx context.Context,
	volume, rootPath string,
	journalID uint64,
	startUSN int64,
	maxRecords int,
	caller ntfshelper.CallerSession,
	cache *ntfshelper.BoundedFRNCache,
) (ntfshelper.ReadJournalResult, error) {
	b.readJournalCalls.Add(1)
	b.lastJournalID.Store(journalID)
	b.lastStartUSN.Store(startUSN)
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.journalRes, nil
}

// TestV016_DiskCacheStartupZeroFullRescan proves that restarting Engine with a valid cached
// DZN2 shard immediately serves SourceStateReady (Stage="ready") with ZERO full rescan or shard rewrite.
func TestV016_DiskCacheStartupZeroFullRescan(t *testing.T) {
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	indexDir := filepath.Join(base, "index")
	root := filepath.Join(base, "corpus")
	_ = os.MkdirAll(root, 0o700)
	// Create 300 files (> startupSmallReconcileMaxEntries=256) to verify zero startup walk.
	for i := 0; i < 300; i++ {
		_ = os.WriteFile(filepath.Join(root, fmt.Sprintf("cached_doc_%04d.txt", i)), []byte("ok"), 0o600)
	}

	eng1, err := core.Open(core.Options{
		StateDir:        stateDir,
		IndexDir:        indexDir,
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("Open(1): %v", err)
	}
	addRes, err := eng1.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng1.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(1): %v", err)
	}
	if err := eng1.Close(); err != nil {
		t.Fatalf("Close(1): %v", err)
	}

	// Restart Engine on the exact same StateDir/IndexDir: MUST be immediately Ready with ZERO full rescan!
	eng2, err := core.Open(core.Options{
		StateDir:        stateDir,
		IndexDir:        indexDir,
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("Open(2): %v", err)
	}
	defer eng2.Close()

	stRes := eng2.IndexStatus(addRes.Source.SourceID)
	if len(stRes.Statuses) != 1 {
		t.Fatalf("expected 1 status on restart, got %d", len(stRes.Statuses))
	}
	st := stRes.Statuses[0]
	if st.State != model.SourceStateReady || st.Stage != model.IndexStageReady {
		t.Fatalf("expected immediate SourceStateReady + Stage=ready on cached restart, got state=%s stage=%s", st.State, st.Stage)
	}
	if st.Counts.Indexed < 300 {
		t.Fatalf("expected >=300 cached indexed entries on restart, got %d", st.Counts.Indexed)
	}

	// Search works instantaneously at 0ms over mmap'd DZN2 shard.
	ast, _ := query.Parse("cached_doc_0299")
	b := eng2.Search(ctx, model.SearchRequest{RequestID: "r1", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(b.Items) != 1 {
		t.Fatalf("expected cached_doc_0299.txt immediately searchable on restart, got %d", len(b.Items))
	}
	if err := eng2.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(2): %v", err)
	}
	if pubs := eng2.ShardPublishCount(); pubs != 0 {
		t.Fatalf("expected ZERO full shard publishes on cached restart, got %d", pubs)
	}
}

// TestV016_NTFSRestartReplaysPersistedCheckpointViaReadJournal proves that NTFS sources persist
// their USN JournalCheckpoint across restarts and replay incremental ReadJournal instead of EnumRoot.
func TestV016_NTFSRestartReplaysPersistedCheckpointViaReadJournal(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS FSType/volume acceleration test")
	}

	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	indexDir := filepath.Join(base, "index")
	root := filepath.Join(base, "ntfs_root")
	_ = os.MkdirAll(root, 0o700)
	_ = os.WriteFile(filepath.Join(root, "initial_mft.txt"), []byte("hi"), 0o600)

	ln := newTestMemListener()
	defer ln.Close()

	backend := &restartTrackingNTFSBackend{
		enumRecords: []ntfshelper.MetadataRecord{
			{
				FRN:             1001,
				NativePath:      filepath.Join(root, "initial_mft.txt"),
				Name:            "initial_mft.txt",
				SizeBytes:       2,
				SizeKnown:       true,
				ModTimeUnixNano: time.Now().UnixNano(),
			},
		},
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

	eng1, err := core.Open(core.Options{
		StateDir:         stateDir,
		IndexDir:         indexDir,
		NTFSHelperClient: ntfshelper.NewHelperClientWithDialer(ln.Dial),
		DisableWatchers:  true,
	})
	if err != nil {
		t.Fatalf("Open(1): %v", err)
	}
	_, err = eng1.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeNTFSAccelerated,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng1.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(1): %v", err)
	}
	if backend.enumCalls.Load() != 1 {
		t.Fatalf("expected 1 initial EnumRoot call, got %d", backend.enumCalls.Load())
	}
	if err := eng1.Close(); err != nil {
		t.Fatalf("Close(1): %v", err)
	}

	// Stage one offline USN delta record to be replayed via ReadJournal on restart (ZERO EnumRoot!).
	backend.mu.Lock()
	backend.journalRes = ntfshelper.ReadJournalResult{
		Records: []ntfshelper.MetadataRecord{
			{
				FRN:             1002,
				NativePath:      filepath.Join(root, "offline_usn_created.txt"),
				Name:            "offline_usn_created.txt",
				SizeBytes:       12,
				SizeKnown:       true,
				ModTimeUnixNano: time.Now().UnixNano(),
				ChangeKind:      ntfshelper.ChangeCreated,
			},
		},
		Checkpoint: ntfshelper.JournalCheckpoint{
			Volume:    "C:",
			JournalID: 4242,
			NextUSN:   8050,
		},
	}
	backend.mu.Unlock()

	eng2, err := core.Open(core.Options{
		StateDir:         stateDir,
		IndexDir:         indexDir,
		NTFSHelperClient: ntfshelper.NewHelperClientWithDialer(ln.Dial),
		DisableWatchers:  true,
	})
	if err != nil {
		t.Fatalf("Open(2): %v", err)
	}
	defer eng2.Close()
	if err := eng2.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(2): %v", err)
	}

	if backend.enumCalls.Load() != 1 {
		t.Fatalf("expected ZERO EnumRoot calls on NTFS cached restart, got total %d", backend.enumCalls.Load())
	}
	if backend.readJournalCalls.Load() != 1 || backend.lastJournalID.Load() != 4242 || backend.lastStartUSN.Load() != 8000 {
		t.Fatalf("expected 1 incremental ReadJournal(4242, 8000) call on restart, got calls=%d jid=%d usn=%d",
			backend.readJournalCalls.Load(), backend.lastJournalID.Load(), backend.lastStartUSN.Load())
	}

	astOld, _ := query.Parse("initial_mft")
	if b := eng2.Search(ctx, model.SearchRequest{RequestID: "n1", Scope: model.ScopeFiles, Query: astOld, Limit: 5}); len(b.Items) != 1 {
		t.Fatalf("expected cached initial_mft.txt found, got %d", len(b.Items))
	}
	astNew, _ := query.Parse("offline_usn_created")
	if b := eng2.Search(ctx, model.SearchRequest{RequestID: "n2", Scope: model.ScopeFiles, Query: astNew, Limit: 5}); len(b.Items) != 1 {
		t.Fatalf("expected USN-replayed offline_usn_created.txt found, got %d", len(b.Items))
	}
}

// TestV016_ScanStageTransitionsAndLiveContentExtractionProgress proves:
//  1. Scan lifecycle broadcasts Stage transitions: scanning -> committing -> ready/extracting.
//  2. Content extraction broadcasts live Stage="extracting" progress ticks while PendingExtract drains
//     and Extracted increments, ending cleanly at PendingExtract==0 and Stage="ready".
func TestV016_ScanStageTransitionsAndLiveContentExtractionProgress(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "docs")
	_ = os.MkdirAll(root, 0o700)
	for i := 0; i < 12; i++ {
		_ = os.WriteFile(filepath.Join(root, fmt.Sprintf("article_%02d.txt", i)), []byte(fmt.Sprintf("v016_content_token_%02d", i)), 0o600)
	}

	poolCfg := extractor.DefaultPoolConfig()
	poolCfg.AllowInProcessFallback = true
	eng, err := core.Open(core.Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		Extractor:       core.NewExtractorPoolAdapterWithConfig(poolCfg),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer eng.Close()

	_, evCh, _, _ := eng.Subscribe(0)
	var mu sync.Mutex
	var events []model.IndexStatus
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			case ev := <-evCh:
				if ev.Topic == protocol.EventIndexStatus {
					if st, ok := ev.Payload.(model.IndexStatus); ok {
						mu.Lock()
						events = append(events, st)
						mu.Unlock()
					}
				}
			}
		}
	}()

	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    root,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cp,
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	close(stop)
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	sawScanning, sawCommitting, sawExtracting, sawFinalReady := false, false, false, false
	for _, st := range events {
		if st.SourceID != addRes.Source.SourceID {
			continue
		}
		if st.Stage == model.IndexStageScanning {
			sawScanning = true
		}
		if st.Stage == model.IndexStageCommitting {
			sawCommitting = true
		}
		if st.Stage == model.IndexStageExtracting {
			sawExtracting = true
		}
		if st.State == model.SourceStateReady && st.Stage == model.IndexStageReady && st.Counts.PendingExtract == 0 && st.Counts.Extracted == 12 {
			sawFinalReady = true
		}
	}
	if !sawScanning || !sawCommitting {
		t.Fatalf("expected scanning & committing stages in EventIndexStatus, got scanning=%v committing=%v events=%+v", sawScanning, sawCommitting, events)
	}
	if !sawExtracting || !sawFinalReady {
		t.Fatalf("expected extracting stage & final ready with Extracted=12 Pending=0, got extracting=%v finalReady=%v events=%+v", sawExtracting, sawFinalReady, events)
	}
}

// TestV016_AutomaticIdleMemoryTrimFiresWhenIdle proves that Engine automatically trims caches
// and runs GC/WorkingSet trim after IdleTrimDelay of inactivity even without explicit TrimMemory calls.
func TestV016_AutomaticIdleMemoryTrimFiresWhenIdle(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "files")
	_ = os.MkdirAll(root, 0o700)
	_ = os.WriteFile(filepath.Join(root, "idle_trim_target.txt"), []byte("hi"), 0o600)

	eng, err := core.Open(core.Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		IdleTrimDelay:   80 * time.Millisecond,
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer eng.Close()

	_, err = eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

	ast, _ := query.Parse("idle_trim_target")
	b := eng.Search(ctx, model.SearchRequest{RequestID: "q1", Scope: model.ScopeFiles, Query: ast, Limit: 5})
	if len(b.Items) != 1 {
		t.Fatalf("expected 1 search result, got %d", len(b.Items))
	}

	// Wait past IdleTrimDelay and verify automatic idle trim fires!
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if eng.IdleTrimCount() >= 1 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if eng.IdleTrimCount() < 1 {
		t.Fatalf("expected automatic idle trim to fire after IdleTrimDelay, got IdleTrimCount=%d", eng.IdleTrimCount())
	}

	// Search must remain 100% accurate after automatic idle trim.
	b2 := eng.Search(ctx, model.SearchRequest{RequestID: "q2", Scope: model.ScopeFiles, Query: ast, Limit: 5})
	if len(b2.Items) != 1 {
		t.Fatalf("expected 1 search result after automatic idle trim, got %d", len(b2.Items))
	}
}
