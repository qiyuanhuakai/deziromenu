package core

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// TestV012_WalkAndCompactMemoryBeforeVsAfter directly compares the old path
// (filepath.WalkDir + per-file StatFile + map[string]*IndexedEntry) against the v0.1.2 path
// (batched FindFirstFileExW WalkDirectory + pointer-free CompactWalkBuilder -> DZN2) on runtime.GOROOT().
func TestV012_WalkAndCompactMemoryBeforeVsAfter(t *testing.T) {
	walkRoot := ""
	if out, err := exec.Command("go", "env", "GOROOT").Output(); err == nil {
		goroot := string(out)
		for len(goroot) > 0 && (goroot[len(goroot)-1] == '\n' || goroot[len(goroot)-1] == '\r' || goroot[len(goroot)-1] == ' ') {
			goroot = goroot[:len(goroot)-1]
		}
		cand := filepath.Join(goroot, "src")
		if st, serr := os.Stat(cand); serr == nil && st.IsDir() {
			walkRoot = cand
		}
	}
	if walkRoot == "" {
		// Fallback: generate a real 4,000-file synthetic directory tree.
		walkRoot = t.TempDir()
		for d := 0; d < 40; d++ {
			dir := filepath.Join(walkRoot, fmt.Sprintf("pkg_%02d", d))
			_ = os.MkdirAll(dir, 0o700)
			for f := 0; f < 100; f++ {
				_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("file_%03d.go", f)), []byte("package p\n"), 0o600)
			}
		}
	}
	cs := platform.DefaultCaseSensitive()
	rootStat, err := platform.StatFile(walkRoot)
	if err != nil {
		t.Fatalf("StatFile(GOROOT): %v", err)
	}
	src := model.Source{
		SourceID:           "src_bench",
		NativeRoot:         walkRoot,
		FilesystemIdentity: model.FilesystemIdentity{CaseSensitive: cs},
		NamePolicy:         model.NamePolicy{Enabled: true},
	}

	// --- 1. Measure OLD path (filepath.WalkDir + per-file StatFile + map[string]*IndexedEntry) ---
	runtime.GC()
	var oldBefore, oldAfter runtime.MemStats
	runtime.ReadMemStats(&oldBefore)
	oldStart := time.Now()
	oldMap := make(map[string]*IndexedEntry)
	_ = filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		fid, serr := platform.StatFile(p)
		if serr != nil {
			return nil
		}
		ent := buildIndexedEntryFromStat(p, fid, []string{src.SourceID}, cs)
		oldMap[ent.FileRef.OpaqueEntryID] = ent
		if fid.IsSymlink && d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
	oldDur := time.Since(oldStart)
	runtime.GC()
	runtime.ReadMemStats(&oldAfter)
	oldCount := len(oldMap)
	oldLiveHeap := int64(oldAfter.HeapAlloc) - int64(oldBefore.HeapAlloc)
	if oldLiveHeap < 0 {
		oldLiveHeap = int64(oldAfter.HeapAlloc)
	}
	oldTotalAlloc := oldAfter.TotalAlloc - oldBefore.TotalAlloc
	oldMap = nil
	runtime.GC()
	debug.FreeOSMemory()

	// --- 2. Measure NEW v0.1.2 path (batched WalkDirectory + pointer-free CompactWalkBuilder) ---
	var newBefore, newAfter runtime.MemStats
	runtime.ReadMemStats(&newBefore)
	newStart := time.Now()
	builder := NewCompactWalkBuilder(4096)
	_ = platform.WalkDirectory(context.Background(), platform.WalkOptions{
		Root:          walkRoot,
		RootDeviceID:  rootStat.DeviceID,
		CaseSensitive: cs,
		LowPriority:   false, // measure raw walk speed without artificial sleep
	}, func(we platform.WalkEntry, err error) error {
		if err != nil {
			return nil
		}
		cls := query.ClassifyFile(we.Name, we.IsDir)
		builder.Add(
			we.ParentPath,
			we.Name,
			we.ObjectID,
			we.SizeBytes,
			we.ModTimeUnixNano,
			cls.TypeGroup,
			cls.CompoundExt,
			1,
			we.IsDir,
			we.IsSymlink,
			we.IsOffline,
			we.SizeKnown,
			we.IdentityStable,
			cs,
		)
		if we.IsSymlink && we.IsDir {
			return platform.ErrSkipDir
		}
		return nil
	})
	newDur := time.Since(newStart)
	runtime.GC()
	runtime.ReadMemStats(&newAfter)
	newCount := builder.Len()
	newLiveHeap := int64(newAfter.HeapAlloc) - int64(newBefore.HeapAlloc)
	if newLiveHeap < 0 {
		newLiveHeap = int64(newAfter.HeapAlloc)
	}
	newTotalAlloc := newAfter.TotalAlloc - newBefore.TotalAlloc

	// Also serialize directly to DZN2 shard and verify post-publish drop.
	shardDir := t.TempDir()
	pubStart := time.Now()
	sha, shardBytes, err := WriteDZN2ShardFromCompact(shardDir, "bench.dzn", []string{src.SourceID}, builder)
	pubDur := time.Since(pubStart)
	if err != nil {
		t.Fatalf("WriteDZN2ShardFromCompact: %v", err)
	}
	builder = nil
	runtime.GC()
	debug.FreeOSMemory()
	ni, err := OpenDZN2Mapped(filepath.Join(shardDir, "bench.dzn"), sha)
	if err != nil {
		t.Fatalf("OpenDZN2Mapped: %v", err)
	}
	defer ni.Close()

	t.Logf("GOROOT walk (%d entries): OLD=%v liveHeap=%.2fMiB totalAlloc=%.2fMiB | NEW=%v liveHeap=%.2fMiB totalAlloc=%.2fMiB | DZN2 build=%v disk=%.2fMiB",
		newCount,
		oldDur.Round(time.Millisecond), float64(oldLiveHeap)/(1024*1024), float64(oldTotalAlloc)/(1024*1024),
		newDur.Round(time.Millisecond), float64(newLiveHeap)/(1024*1024), float64(newTotalAlloc)/(1024*1024),
		pubDur.Round(time.Millisecond), float64(shardBytes)/(1024*1024),
	)

	if newCount < 1000 || oldCount < 1000 {
		t.Fatalf("expected >1000 entries in GOROOT, got old=%d new=%d", oldCount, newCount)
	}
	if ni.Count() != newCount {
		t.Fatalf("DZN2 count mismatch: got %d want %d", ni.Count(), newCount)
	}
	// Pointer-free CompactWalkBuilder must use drastically less live Go heap than map[string]*IndexedEntry.
	if newLiveHeap >= oldLiveHeap/2 {
		t.Fatalf("expected NEW live heap (%.2f MiB) < 50%% of OLD live heap (%.2f MiB)",
			float64(newLiveHeap)/(1024*1024), float64(oldLiveHeap)/(1024*1024))
	}
}

// TestV012_HighChurnWatcherOverlayZeroFullShardRebuilds proves that 500 rapid file churn events
// on a 50,000+ entry index update ONLY the lightweight in-memory delta overlay with:
//   - ZERO full DZN2 shard rebuilds
//   - < 5 MiB heap growth
//   - 100% accurate live Search results for creates, modifies, deletes, and renames
//   - Clean deferred compaction on Close() / threshold
func TestV012_HighChurnWatcherOverlayZeroFullShardRebuilds(t *testing.T) {
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	indexDir := filepath.Join(base, "index")
	watchRoot := filepath.Join(base, "watched")
	_ = os.MkdirAll(watchRoot, 0o700)

	// Seed 2 real files that will be deleted/modified during churn.
	victimFile := filepath.Join(watchRoot, "base_victim_delete_me.txt")
	_ = os.WriteFile(victimFile, []byte("initial"), 0o600)
	renameSrc := filepath.Join(watchRoot, "base_rename_old.txt")
	_ = os.WriteFile(renameSrc, []byte("rename me"), 0o600)

	eng, err := Open(Options{
		StateDir:              stateDir,
		IndexDir:              indexDir,
		DebounceWindow:        40 * time.Millisecond,
		DeltaCompactThreshold: 4096,
		DeltaCompactQuiet:     5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer eng.Close()

	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: watchRoot,
		NamePolicy: model.NamePolicy{
			Enabled:      true,
			ExcludeGlobs: []string{"**/VolatileCache/Temp", "**/VolatileCache/Temp/**"},
		},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	initial, cancelInitial := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancelInitial()
	if err := eng.WaitIdle(initial); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

	// Inject a 50,000-entry base DZN2 shard into the engine alongside the real watched files
	// to simulate a large drive (50k+ entries) without spending 20s creating 50k files on NTFS.
	const syntheticCount = 50_000
	bigBuilder := NewCompactWalkBuilder(syntheticCount + 4)
	srcID := addRes.Source.SourceID
	cs := addRes.Source.FilesystemIdentity.CaseSensitive
	bigBuilder.Add(filepath.Dir(watchRoot), filepath.Base(watchRoot), 0, 0, time.Now().UnixNano(), model.TypeGroupFolder, "", 1, true, false, false, false, false, cs)
	bigBuilder.Add(watchRoot, "base_victim_delete_me.txt", 0, 7, time.Now().UnixNano(), model.TypeGroupDocument, "txt", 1, false, false, false, true, false, cs)
	bigBuilder.Add(watchRoot, "base_rename_old.txt", 0, 9, time.Now().UnixNano(), model.TypeGroupDocument, "txt", 1, false, false, false, true, false, cs)
	for i := 0; i < syntheticCount; i++ {
		dir := filepath.Join(watchRoot, fmt.Sprintf("bucket_%03d", i/200))
		name := fmt.Sprintf("corpus_doc_%06d.txt", i)
		bigBuilder.Add(dir, name, uint64(i+100), int64(1024+i), time.Now().UnixNano(), model.TypeGroupDocument, "txt", 1, false, false, false, true, false, cs)
	}
	nextGen := eng.generation + 1
	nameFile := fmt.Sprintf("gen_%d_names.dzn", nextGen)
	sha, sz, err := WriteDZN2ShardFromCompact(indexDir, nameFile, []string{srcID}, bigBuilder)
	if err != nil {
		t.Fatalf("WriteDZN2ShardFromCompact(50k): %v", err)
	}
	bigBuilder = nil
	ni, err := OpenDZN2Mapped(filepath.Join(indexDir, nameFile), sha)
	if err != nil {
		t.Fatalf("OpenDZN2Mapped(50k): %v", err)
	}
	snap50k := &Snapshot{
		Generation:     nextGen,
		PolicyRevision: eng.policyRevision,
		ContentEpoch:   eng.contentEpoch,
		NameIndex:      ni,
		NameTrigrams:   ni.Trigrams(),
		diskBytes:      sz,
		activeCancel:   make(map[uint64]func()),
	}
	snap50k.refs.Store(1)
	eng.mu.Lock()
	eng.generation = nextGen
	eng.currentNameShard = nameFile
	eng.currentNameSHA256 = sha
	eng.currentNameCount = ni.Count()
	eng.mu.Unlock()
	eng.swapSnapshotAndResetDelta(snap50k, 0)

	runtime.GC()
	debug.FreeOSMemory()
	var memBefore runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	publishesBefore := eng.ShardPublishCount()

	// Drive 500 rapid file churn operations (creates, modifies, delete, rename, plus excluded Temp writes).
	churnDir := filepath.Join(watchRoot, "churn_live")
	_ = os.MkdirAll(churnDir, 0o700)
	excludedTemp := filepath.Join(watchRoot, "Users", "me", "VolatileCache", "Temp")
	_ = os.MkdirAll(excludedTemp, 0o700)

	churnStart := time.Now()
	const churnWrites = 500
	paths := make([]string, 0, churnWrites+4)
	for i := 0; i < churnWrites; i++ {
		fp := filepath.Join(churnDir, fmt.Sprintf("live_churn_%04d.log", i))
		if err := os.WriteFile(fp, []byte("burst"), 0o600); err != nil {
			t.Fatalf("WriteFile(%d): %v", i, err)
		}
		paths = append(paths, fp)
		// Also write to excluded AppData/Local/Temp to prove excluded churn is dropped!
		if i%10 == 0 {
			tp := filepath.Join(excludedTemp, fmt.Sprintf("ignored_%04d.tmp", i))
			_ = os.WriteFile(tp, []byte("ignore"), 0o600)
			paths = append(paths, tp)
		}
	}
	_ = os.Remove(victimFile)
	renameDst := filepath.Join(watchRoot, "base_rename_new_live.txt")
	_ = os.Rename(renameSrc, renameDst)
	paths = append(paths, victimFile, renameSrc, renameDst)

	// Apply directly as coalesced watcher batches (5 batches of ~100 paths) to exercise
	// applyWatchDelta deterministically without OS watcher delivery race/timing flakiness.
	for off := 0; off < len(paths); off += 100 {
		end := min(off+100, len(paths))
		eng.applyWatchDelta(srcID, addRes.Source.Incarnation, paths[off:end])
	}
	churnDur := time.Since(churnStart)

	runtime.GC()
	var memAfter runtime.MemStats
	runtime.ReadMemStats(&memAfter)
	publishesAfter := eng.ShardPublishCount()
	deltaStats := eng.DeltaStats()
	heapDeltaBytes := int64(memAfter.HeapAlloc) - int64(memBefore.HeapAlloc)

	t.Logf("50k base + %d churn writes: dur=%v shardRebuilds=%d deltaUpserts=%d maskedBase=%d heapDelta=%.2fMiB",
		churnWrites, churnDur.Round(time.Millisecond), publishesAfter-publishesBefore,
		deltaStats.Upserts, deltaStats.MaskedBaseDocs, float64(heapDeltaBytes)/(1024*1024))

	// 1. ZERO full DZN2 shard rebuilds during high watcher churn!
	if publishesAfter != publishesBefore {
		t.Fatalf("expected ZERO full-shard rebuilds during watcher churn, got %d", publishesAfter-publishesBefore)
	}
	// 2. Heap delta stays tiny (< 5 MiB)!
	if heapDeltaBytes > 5<<20 {
		t.Fatalf("expected heap delta < 5 MiB during 500 churn writes, got %.2f MiB", float64(heapDeltaBytes)/(1024*1024))
	}
	// Budget each interactive phase independently. Building the synthetic
	// shard and compacting it under the race detector can consume the
	// original WaitIdle deadline before ResumeIndex is even called.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	// 3. Newly created file is immediately searchable via delta overlay.
	astNew, _ := query.Parse("live_churn_0499")
	bNew := eng.Search(ctx, model.SearchRequest{RequestID: "c1", Scope: model.ScopeFiles, Query: astNew, Limit: 10})
	if len(bNew.Items) != 1 {
		t.Fatalf("expected live_churn_0499.log in search results, got %d", len(bNew.Items))
	}
	// 4. Deleted base DZN2 file is masked and NOT returned!
	astDel, _ := query.Parse("base_victim_delete_me")
	bDel := eng.Search(ctx, model.SearchRequest{RequestID: "c2", Scope: model.ScopeFiles, Query: astDel, Limit: 10})
	if len(bDel.Items) != 0 {
		t.Fatalf("expected deleted base_victim_delete_me.txt to be masked, got %d", len(bDel.Items))
	}
	// 5. Renamed file: old name gone, new name found!
	astOldRen, _ := query.Parse("base_rename_old")
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c3", Scope: model.ScopeFiles, Query: astOldRen, Limit: 10}); len(b.Items) != 0 {
		t.Fatalf("expected base_rename_old.txt masked, got %d", len(b.Items))
	}
	astNewRen, _ := query.Parse("base_rename_new_live")
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c4", Scope: model.ScopeFiles, Query: astNewRen, Limit: 10}); len(b.Items) != 1 {
		t.Fatalf("expected base_rename_new_live.txt found, got %d", len(b.Items))
	}
	// 6. Excluded AppData/Local/Temp files were NEVER indexed into delta!
	astIgnored, _ := query.Parse("ignored_0000")
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c5", Scope: model.ScopeFiles, Query: astIgnored, Limit: 10}); len(b.Items) != 0 {
		t.Fatalf("expected excluded AppData/Local/Temp file to be ignored, got %d", len(b.Items))
	}
	// 7. Base 50k entries remain searchable alongside delta!
	astBase, _ := query.Parse("corpus_doc_049999")
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c6", Scope: model.ScopeFiles, Query: astBase, Limit: 10}); len(b.Items) != 1 {
		t.Fatalf("expected base 50k entry corpus_doc_049999.txt found, got %d", len(b.Items))
	}

	// 8. Deferred compaction merges cleanly into new base DZN2 and clears delta!
	// Pause watcher so no asynchronous OS directory-mtime flush races with the compaction assertion under -race.
	_ = eng.PauseIndex(srcID)
	time.Sleep(100 * time.Millisecond)
	if err := eng.compactDeltaToBase(); err != nil {
		t.Fatalf("compactDeltaToBase: %v", err)
	}
	if ds := eng.DeltaStats(); ds.Upserts != 0 || ds.MaskedBaseDocs != 0 || ds.DirtyCount != 0 {
		t.Fatalf("expected empty delta after compaction, got %+v", ds)
	}
	// A paused location is hidden from search. Reopen the committed shard
	// independently before resuming so a rescan cannot mask a bad compaction.
	eng.mu.RLock()
	path, digest := filepath.Join(indexDir, eng.currentNameShard), eng.currentNameSHA256
	eng.mu.RUnlock()
	committed, err := OpenDZN2Mapped(path, digest)
	if err != nil {
		t.Fatal(err)
	}
	_, found := committed.FindByNativePath(filepath.Join(churnDir, "live_churn_0499.log"), cs, nil)
	_, deleted := committed.FindByNativePath(victimFile, cs, nil)
	_ = committed.Close()
	if !found || deleted {
		t.Fatalf("compacted DZN2 contains new=%v removed=%v", found, deleted)
	}
	resumed, cancelResume := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancelResume()
	if b := eng.Search(resumed, model.SearchRequest{Scope: model.ScopeFiles, Query: astNew, Limit: 10}); len(b.Items) != 0 {
		t.Fatal("paused location still visible")
	}
	eng.ResumeIndex(srcID)
	if err := eng.WaitIdle(resumed); err != nil {
		t.Fatal(err)
	}
	if b := eng.Search(resumed, model.SearchRequest{RequestID: "c7", Scope: model.ScopeFiles, Query: astNew, Limit: 10}); len(b.Items) != 1 {
		t.Fatalf("expected live_churn_0499.log persisted in compacted DZN2, got %d", len(b.Items))
	}
	if b := eng.Search(resumed, model.SearchRequest{RequestID: "c8", Scope: model.ScopeFiles, Query: astDel, Limit: 10}); len(b.Items) != 0 {
		t.Fatalf("expected deleted base_victim_delete_me.txt absent after compaction, got %d", len(b.Items))
	}
}

func TestV012_DriveRootDefaultExclusions(t *testing.T) {
	if runtime.GOOS != "windows" {
		exPaths, exGlobs := platform.DefaultDriveExclusions("/home/user")
		if len(exPaths) != 0 || len(exGlobs) != 0 {
			t.Fatalf("expected empty drive exclusions on Linux, got %v %v", exPaths, exGlobs)
		}
		return
	}
	if !platform.IsDriveRoot(`C:\`) {
		t.Fatalf("expected C:\\ to be recognized as drive root")
	}
	if platform.IsDriveRoot(`C:\Users\me`) {
		t.Fatalf("expected C:\\Users\\me NOT to be drive root")
	}
	exPaths, exGlobs := platform.DefaultDriveExclusions(`C:\`)
	if len(exPaths) < 6 || len(exGlobs) < 2 {
		t.Fatalf("expected default Windows drive exclusions, got paths=%v globs=%v", exPaths, exGlobs)
	}
	src := model.Source{
		SourceID:           "src_c",
		NativeRoot:         `C:\`,
		FilesystemIdentity: model.FilesystemIdentity{CaseSensitive: false},
		NamePolicy: model.NamePolicy{
			Enabled:      true,
			ExcludePaths: exPaths,
			ExcludeGlobs: exGlobs,
		},
	}
	for _, excluded := range []string{
		`C:\$Recycle.Bin\S-1-5-21\foo.tmp`,
		`C:\System Volume Information\tracking.log`,
		`C:\Windows\WinSxS\amd64_microsoft\a.dll`,
		`C:\Windows\Temp\cab_123.tmp`,
		`C:\Windows\Prefetch\CHROME.EXE.pf`,
		`C:\Windows\SoftwareDistribution\Download\x.cab`,
		`C:\Users\alice\AppData\Local\Temp\cache.tmp`,
	} {
		if m := EffectiveNameMembership(excluded, []model.Source{src}, nil, nil); len(m) != 0 {
			t.Errorf("expected volatile path %q to be excluded by default drive exclusions", excluded)
		}
	}
	if m := EffectiveNameMembership(`C:\Users\alice\Documents\report.pdf`, []model.Source{src}, nil, nil); len(m) != 1 {
		t.Errorf("expected normal user document to remain included, got %v", m)
	}
}

// TestV012_ContentPublishPreservesDeltaAndIgnoresTransientDeletes verifies:
// 1. A content-only publishSnapshot() (namesMutated=false) rebases and preserves the live delta overlay.
// 2. Deleting a transient path that never existed in base DZN2 or delta does NOT inflate DirtyCount.
func TestV012_ContentPublishPreservesDeltaAndIgnoresTransientDeletes(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "docs")
	_ = os.MkdirAll(root, 0o700)
	_ = os.WriteFile(filepath.Join(root, "seed.txt"), []byte("seed document"), 0o600)

	eng, err := Open(Options{
		StateDir:              filepath.Join(base, "state"),
		IndexDir:              filepath.Join(base, "index"),
		DisableWatchers:       true,
		DeltaCompactThreshold: 4096,
		DeltaCompactQuiet:     5 * time.Minute,
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer eng.Close()

	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		NamePolicy: model.NamePolicy{Enabled: true},
		ContentPolicy: model.ContentPolicy{
			Enabled: true,
		},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

	// Apply a transient delete for a path that never existed in base DZN2 or delta.
	eng.applyWatchDelta(addRes.Source.SourceID, addRes.Source.Incarnation, []string{
		filepath.Join(root, "never_existed_transient.tmp"),
	})
	if ds := eng.DeltaStats(); ds.DirtyCount != 0 || ds.Upserts != 0 || ds.MaskedBaseDocs != 0 {
		t.Fatalf("expected transient nonexistent delete to be a no-op, got %+v", ds)
	}

	// Create a new file and feed it via delta overlay; trigger content-only publishSnapshot()!
	newFile := filepath.Join(root, "fresh_delta_note.txt")
	if err := os.WriteFile(newFile, []byte("alpha delta overlay survives content publish"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	publishesBefore := eng.ShardPublishCount()
	eng.applyWatchDelta(addRes.Source.SourceID, addRes.Source.Incarnation, []string{newFile})

	// Simulate content-only publish (namesMutated=false, contentDirty=true).
	eng.mu.Lock()
	eng.contentDirty = true
	eng.mu.Unlock()
	if err := eng.publishSnapshot(); err != nil {
		t.Fatalf("content-only publishSnapshot: %v", err)
	}
	if eng.ShardPublishCount() != publishesBefore {
		t.Fatalf("expected content-only publish not to count as full name shard rebuild")
	}

	// The delta entry MUST still be searchable under the new snapshot generation!
	ast, _ := query.Parse("fresh_delta_note")
	batch := eng.Search(ctx, model.SearchRequest{RequestID: "d1", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(batch.Items) != 1 {
		t.Fatalf("expected fresh_delta_note.txt to survive content-only publishSnapshot, got %d items", len(batch.Items))
	}
}
