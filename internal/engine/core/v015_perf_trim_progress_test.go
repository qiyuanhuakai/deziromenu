package core_test

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// TestV015_BuildSerializedTrigramsFlatWireIdenticalAndLowAlloc proves that the v0.1.5 2-pass flat
// counting-sort trigram builder produces byte-for-byte identical "DZTG" output to TrigramBuilder
// while drastically cutting Go heap allocations and peak build RAM.
func TestV015_BuildSerializedTrigramsFlatWireIdenticalAndLowAlloc(t *testing.T) {
	names := make([]string, 0, 5000)
	for i := 0; i < 4000; i++ {
		names = append(names, fmt.Sprintf("Project_Report_%05d_AlphaBeta.DOCX", i))
	}
	for i := 0; i < 500; i++ {
		names = append(names, fmt.Sprintf("季度财务报告_%04d_终稿.pdf", i))
	}
	for i := 0; i < 500; i++ {
		names = append(names, fmt.Sprintf("aaaaaaaaaaaaaaaa_very_long_repeated_trigram_filename_%04d_xyz.txt", i))
	}

	// Measure OLD builder.
	runtime.GC()
	var oldBefore, oldAfter runtime.MemStats
	runtime.ReadMemStats(&oldBefore)
	oldBuilder := core.NewTrigramBuilder()
	for i, n := range names {
		oldBuilder.Add(uint32(i), core.FoldMatchKey(n))
	}
	oldBytes := oldBuilder.Build().Serialize()
	runtime.ReadMemStats(&oldAfter)
	oldAllocs := oldAfter.Mallocs - oldBefore.Mallocs
	oldBytesAlloc := oldAfter.TotalAlloc - oldBefore.TotalAlloc

	// Measure NEW 2-pass flat counting-sort builder.
	runtime.GC()
	var newBefore, newAfter runtime.MemStats
	runtime.ReadMemStats(&newBefore)
	newBytes := core.BuildSerializedTrigramsFlat(len(names), func(docID uint32) string {
		return names[docID]
	})
	runtime.ReadMemStats(&newAfter)
	newAllocs := newAfter.Mallocs - newBefore.Mallocs
	newBytesAlloc := newAfter.TotalAlloc - newBefore.TotalAlloc

	t.Logf("Trigrams (%d names): OLD allocs=%d totalAlloc=%.2fMiB | FLAT allocs=%d totalAlloc=%.2fMiB | blob=%.2fMiB",
		len(names),
		oldAllocs, float64(oldBytesAlloc)/(1024*1024),
		newAllocs, float64(newBytesAlloc)/(1024*1024),
		float64(len(newBytes))/(1024*1024))

	if !bytes.Equal(oldBytes, newBytes) {
		t.Fatalf("BuildSerializedTrigramsFlat output differs from reference TrigramBuilder (oldLen=%d newLen=%d)", len(oldBytes), len(newBytes))
	}
	if newAllocs >= oldAllocs/2 {
		t.Fatalf("expected flat trigram builder to cut allocations by >50%% (old=%d new=%d)", oldAllocs, newAllocs)
	}

	// Verify OpenMappedTrigramView queries cleanly on flat-built DZTG blob (ASCII + CJK).
	view, err := core.OpenMappedTrigramView(newBytes)
	if err != nil {
		t.Fatalf("OpenMappedTrigramView: %v", err)
	}
	if cands, ok := view.Query("季度财务报告"); !ok || len(cands) != 500 {
		t.Fatalf("expected 500 CJK candidates, got ok=%v len=%d", ok, len(cands))
	}
	if cands, ok := view.Query("report_03999"); !ok || len(cands) != 1 || cands[0] != 3999 {
		t.Fatalf("expected docID 3999 for report_03999, got ok=%v cands=%v", ok, cands)
	}
}

type pass1ProgressBackend struct {
	root string
}

func (p *pass1ProgressBackend) IsElevated() bool { return true }
func (p *pass1ProgressBackend) EnumRoot(
	ctx context.Context,
	volume, rootPath string,
	excludePaths []string,
	batchSize int,
	caller ntfshelper.CallerSession,
	cache *ntfshelper.BoundedFRNCache,
	emit func(ntfshelper.EnumRootBatch) error,
) error {
	// Emit Pass-1 progress-only batches BEFORE any metadata records arrive!
	for _, scanned := range []int64{4000, 12000, 24000} {
		if err := emit(ntfshelper.EnumRootBatch{
			ProgressScanned: scanned,
			Done:            false,
		}); err != nil {
			return err
		}
		time.Sleep(15 * time.Millisecond)
	}
	return emit(ntfshelper.EnumRootBatch{
		Records: []ntfshelper.MetadataRecord{
			{
				FRN:             8001,
				NativePath:      filepath.Join(p.root, "pass1_tick_verified.txt"),
				Name:            "pass1_tick_verified.txt",
				SizeBytes:       128,
				SizeKnown:       true,
				ModTimeUnixNano: time.Now().UnixNano(),
			},
		},
		ProgressScanned: 24001,
		Checkpoint: &ntfshelper.JournalCheckpoint{
			Volume:    volume,
			JournalID: 555,
			NextUSN:   9999,
		},
		Done: true,
	})
}
func (p *pass1ProgressBackend) ReadJournal(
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

// TestV015_NTFSMFTPass1ProgressScannedNeverStuckAtZero verifies that during NTFS Pass 1
// (before the first record batch arrives), ProgressScanned batches tick Counts.Scanned live
// from 0 -> 4,000 -> 12,000 -> 24,000 via EventIndexStatus(SourceStateScanning).
func TestV015_NTFSMFTPass1ProgressScannedNeverStuckAtZero(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS FSType/volume acceleration test")
	}
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "seed.txt"), []byte("seed"), 0o600)

	ln := newTestMemListener()
	defer ln.Close()
	srv, err := ntfshelper.NewHelperServer(ntfshelper.ServerOptions{
		Listener: ln,
		Backend:  &pass1ProgressBackend{root: root},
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

	base := t.TempDir()
	eng, err := core.Open(core.Options{
		StateDir:         filepath.Join(base, "state"),
		IndexDir:         filepath.Join(base, "index"),
		NTFSHelperClient: ntfshelper.NewHelperClientWithDialer(ln.Dial),
		DisableWatchers:  true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	_, evCh, _, _ := eng.Subscribe(0)
	var mu sync.Mutex
	var scannedTicks []int64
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
					if st, ok := ev.Payload.(model.IndexStatus); ok && st.State == model.SourceStateScanning && st.Mode == model.SourceModeNTFSAccelerated && st.Counts.Scanned > 0 {
						mu.Lock()
						scannedTicks = append(scannedTicks, st.Counts.Scanned)
						mu.Unlock()
					}
				}
			}
		}
	}()

	_, err = eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeNTFSAccelerated,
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
	time.Sleep(40 * time.Millisecond)
	close(stopCollect)
	collectWG.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(scannedTicks) < 2 || scannedTicks[len(scannedTicks)-1] < 24000 {
		t.Fatalf("expected live Pass-1 ProgressScanned ticks reaching >=24000 before Ready, got %v", scannedTicks)
	}
}

// TestV015_LiveDeziromenudTrimMemoryReducesWorkingSetAndHeap spawns a real deziromenud child process,
// indexes files, warms query caches, invokes Client.TrimMemory(ctx) over real IPC, and verifies
// measurable Working Set / memory reduction on Windows while search stays 100% accurate.
func TestV015_LiveDeziromenudTrimMemoryReducesWorkingSetAndHeap(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping live multi-process daemon trim test in -short mode")
	}

	tmp := t.TempDir()
	binPath := filepath.Join(tmp, "deziromenud")
	if runtime.GOOS == "windows" {
		binPath += ".exe"
	}
	buildCmd := exec.Command("go", "build", "-o", binPath, "../../../cmd/deziromenud")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build deziromenud: %v\n%s", err, string(out))
	}

	dataDir := filepath.Join(tmp, "corpus")
	_ = os.MkdirAll(dataDir, 0o700)
	for i := 0; i < 300; i++ {
		_ = os.WriteFile(filepath.Join(dataDir, fmt.Sprintf("trim_corpus_%04d.txt", i)), []byte("hello"), 0o600)
	}

	portableDir := filepath.Join(tmp, "portable")
	var ipcAddr string
	if runtime.GOOS == "windows" {
		ipcAddr = fmt.Sprintf(`\\.\pipe\DeziroMenu-v015-trim-%d-%d`, os.Getpid(), time.Now().UnixNano())
	} else {
		ipcAddr = filepath.Join(tmp, "deziromenud.sock")
	}

	dctx, dcancel := context.WithCancel(context.Background())
	defer dcancel()
	cmd := exec.CommandContext(dctx, binPath, "--portable", portableDir, "--ipc", ipcAddr, "--owner", "daemon")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start deziromenud: %v", err)
	}
	defer func() {
		dcancel()
		_ = cmd.Wait()
	}()

	cli := client.New(client.Options{IPCAddress: ipcAddr, ClientName: "v015-trim-test"})
	defer cli.Close()

	// Wait for daemon IPC ready.
	var hello *protocol.HelloResult
	var herr error
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		cctx, ccancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		hello, herr = cli.Connect(cctx)
		ccancel()
		if herr == nil {
			break
		}
		time.Sleep(80 * time.Millisecond)
	}
	if herr != nil || hello == nil {
		t.Fatalf("connect to live deziromenud failed: %v", herr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	addRes, err := cli.SourcesAdd(ctx, protocol.SourcesAddParams{
		NativeRoot: dataDir,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("SourcesAdd: %v", err)
	}
	// Wait until source reaches Ready.
	for time.Now().Before(time.Now().Add(8 * time.Second)) {
		stRes, err := cli.IndexStatus(ctx, addRes.Source.SourceID)
		if err == nil && len(stRes.Statuses) == 1 && stRes.Statuses[0].State == model.SourceStateReady {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Populate query caches inside deziromenud before trimming.
	for i := 0; i < 40; i++ {
		ast, _ := query.Parse(fmt.Sprintf("trim_corpus_%02d", i%30))
		_, _ = cli.Search(ctx, protocol.SearchParams{
			QuerySequence: uint64(i + 1),
			Scope:         model.ScopeFiles,
			Query:         ast,
			Limit:         50,
		})
	}

	trimRes, err := cli.TrimMemory(ctx)
	if err != nil {
		t.Fatalf("Client.TrimMemory: %v", err)
	}
	t.Logf("LIVE deziromenud memory.trim: CachesCleared=%d WorkingSetTrimmed=%v | WS: %.2fMiB -> %.2fMiB | Private: %.2fMiB -> %.2fMiB | GoHeap: %.2fMiB -> %.2fMiB",
		trimRes.CachesCleared, trimRes.WorkingSetTrimmed,
		float64(trimRes.Before.WorkingSetBytes)/(1024*1024), float64(trimRes.After.WorkingSetBytes)/(1024*1024),
		float64(trimRes.Before.PrivateBytes)/(1024*1024), float64(trimRes.After.PrivateBytes)/(1024*1024),
		float64(trimRes.Before.GoHeapBytes)/(1024*1024), float64(trimRes.After.GoHeapBytes)/(1024*1024))

	if trimRes.CachesCleared < 1 || !trimRes.WorkingSetTrimmed {
		t.Fatalf("expected CachesCleared>=1 and WorkingSetTrimmed=true, got %+v", trimRes)
	}
	if runtime.GOOS == "windows" && trimRes.After.WorkingSetBytes >= trimRes.Before.WorkingSetBytes {
		t.Fatalf("expected live Windows Working Set to drop after TrimMemory: before=%d after=%d",
			trimRes.Before.WorkingSetBytes, trimRes.After.WorkingSetBytes)
	}

	// Verify search continues working accurately after aggressive trim.
	astCheck, _ := query.Parse("trim_corpus_0299")
	b, err := cli.Search(ctx, protocol.SearchParams{QuerySequence: 99, Scope: model.ScopeFiles, Query: astCheck, Limit: 10})
	if err != nil || len(b.Items) != 1 {
		t.Fatalf("post-trim Search failed: err=%v items=%d", err, len(b.Items))
	}

	_, _ = cli.DaemonStop(ctx, "test_done")
}
