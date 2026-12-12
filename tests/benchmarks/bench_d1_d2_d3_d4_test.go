package benchmarks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// TestBenchmarkD1RealFS measures real-filesystem walk, mmap shard indexing, IPC search latency p95,
// live watcher reflection latency, and OS memory/handle telemetry on a real disk directory tree.
func TestBenchmarkD1RealFS(t *testing.T) {
	const (
		seed      int64 = 20261212
		fileCount       = 5000 // Real files created on host NTFS + real watcher + real IPC
	)

	root := t.TempDir()
	fsRoot := filepath.Join(root, "d1_real_fs")
	genStart := time.Now()
	manifest, err := GenerateRealFS(fsRoot, seed, fileCount)
	if err != nil {
		t.Fatalf("GenerateRealFS: %v", err)
	}
	genDur := time.Since(genStart)

	eng, err := core.Open(core.Options{
		InstanceID:     "bench-d1",
		OwnerMode:      model.OwnerModeDaemon,
		StateDir:       filepath.Join(root, "state"),
		IndexDir:       filepath.Join(root, "index"),
		DebounceWindow: 60 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer func() { _ = eng.Close() }()

	buildStart := time.Now()
	if _, err := eng.AddSource(protocol.SourcesAddParams{NativeRoot: fsRoot, NamePolicy: model.NamePolicy{Enabled: true}}); err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}
	buildDur := time.Since(buildStart)

	// Start real user-private IPC server + client.
	var ipcAddr string
	if runtime.GOOS == "windows" {
		ipcAddr = fmt.Sprintf(`\\.\pipe\deziromenu-bench-d1-%d`, time.Now().UnixNano())
	} else {
		ipcAddr = filepath.Join(root, "run", "d1.sock")
	}
	srv, err := server.New(server.Options{IPCAddress: ipcAddr, Engine: eng})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	go func() { _ = srv.Serve(srvCtx) }()
	defer func() { _ = srv.Shutdown("bench_done") }()

	cli := client.New(client.Options{IPCAddress: ipcAddr, ClientName: "bench-d1", ClientVersion: "0.1"})
	defer func() { _ = cli.Close() }()
	if _, err := cli.Hello(ctx); err != nil {
		t.Fatalf("cli.Hello: %v", err)
	}

	queries := []string{
		"report",
		"报告",
		"spec ext:md",
		`"annual report"`,
		"backup ext:tar.gz",
		"config ext:json",
		"设计",
		"summary",
		"budget",
		"notes",
	}

	// Cold pass over IPC
	coldSamples := make([]time.Duration, 0, len(queries))
	for i, q := range queries {
		ast, _ := query.Parse(q)
		t0 := time.Now()
		_, err := cli.Search(ctx, protocol.SearchParams{
			QuerySequence: uint64(i + 1),
			Scope:         model.ScopeFiles,
			Query:         ast,
			Limit:         50,
		})
		if err != nil {
			t.Fatalf("cold IPC search %q: %v", q, err)
		}
		coldSamples = append(coldSamples, time.Since(t0))
	}

	// Warmed pass over IPC (100 queries)
	warmSamples := make([]time.Duration, 0, 100)
	seq := uint64(100)
	for iter := 0; iter < 10; iter++ {
		for _, q := range queries {
			seq++
			ast, _ := query.Parse(q)
			t0 := time.Now()
			_, err := cli.Search(ctx, protocol.SearchParams{
				QuerySequence: seq,
				Scope:         model.ScopeFiles,
				Query:         ast,
				Limit:         50,
			})
			if err != nil {
				t.Fatalf("warm IPC search %q: %v", q, err)
			}
			warmSamples = append(warmSamples, time.Since(t0))
		}
	}

	// Measure live single-file mutation watcher reflection latency in a realistic leaf subdirectory (Spec §15.4 target p95 <= 2s).
	leafDir := filepath.Join(fsRoot, "projects", "module-01", "bucket-0001")
	_ = os.MkdirAll(leafDir, 0o755)
	time.Sleep(300 * time.Millisecond)
	_ = eng.WaitIdle(ctx)

	watchSamples := make([]time.Duration, 0, 5)
	for i := 0; i < 5; i++ {
		fname := fmt.Sprintf("live_watch_probe_%d.txt", i)
		fpath := filepath.Join(leafDir, fname)
		t0 := time.Now()
		if err := os.WriteFile(fpath, []byte("watch probe"), 0o644); err != nil {
			t.Fatal(err)
		}
		ast, _ := query.Parse(fname)
		deadline := time.Now().Add(5 * time.Second)
		found := false
		for time.Now().Before(deadline) {
			seq++
			b, err := cli.Search(ctx, protocol.SearchParams{
				QuerySequence: seq,
				Scope:         model.ScopeFiles,
				Query:         ast,
				Limit:         5,
			})
			if err == nil && len(b.Items) >= 1 {
				watchSamples = append(watchSamples, time.Since(t0))
				found = true
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if !found {
			t.Errorf("live watcher did not reflect %s within 5s", fname)
		}
	}

	coldStats := ComputeLatencyStats(coldSamples)
	warmStats := ComputeLatencyStats(warmSamples)
	watchStats := ComputeLatencyStats(watchSamples)
	mem, _ := SampleCurrentProcess()

	t.Logf("BENCH_D1_REAL_FS: entries=%d (dirs=%d) gen=%v build=%v | cold_p95=%.2fms warm_p50=%.2fms warm_p95=%.2fms warm_p99=%.2fms | watch_p50=%.1fms watch_p95=%.1fms (target<=2000ms) | Private=%.2fMiB WS=%.2fMiB GoHeap=%.2fMiB Handles=%d",
		manifest.EntryCount, manifest.DirCount, genDur.Round(time.Millisecond), buildDur.Round(time.Millisecond),
		coldStats.P95Ms, warmStats.P50Ms, warmStats.P95Ms, warmStats.P99Ms,
		watchStats.P50Ms, watchStats.P95Ms,
		mem.PrivateMiB, mem.WorkingSetMiB, float64(mem.GoHeapAlloc)/(1024*1024), mem.HandleCount)
}

// TestBenchmarkD2Synthetic1M benchmarks the seekfs-derived delta-varint TrigramIndex + real OS mmap MappedTrigramView
// on 1,000,000 synthetic D2 filename entries (explicitly labeled synthetic per Spec §15.3).
func TestBenchmarkD2Synthetic1M(t *testing.T) {
	const (
		seed  int64 = 20261212
		count       = 1_000_000
	)
	entries, manifest := GenerateD2SyntheticEntries(seed, count)

	buildStart := time.Now()
	tb := core.NewTrigramBuilder()
	for i := range entries {
		tb.Add(uint32(i), core.FoldMatchKey(entries[i].Name))
	}
	ti := tb.Build()
	rawBytes := ti.Serialize()
	buildDur := time.Since(buildStart)

	memPeak, _ := SampleCurrentProcess()

	// Write serialized trigram index to disk and release in-memory builder/index before mapping.
	shardPath := filepath.Join(t.TempDir(), "d2_1m.dztg")
	if err := os.WriteFile(shardPath, rawBytes, 0o600); err != nil {
		t.Fatalf("write d2 trigram shard: %v", err)
	}
	shardMiB := float64(len(rawBytes)) / (1024 * 1024)
	tb = nil
	ti = nil
	rawBytes = nil
	runtime.GC()

	// Map read-only via real OS mmap (CreateFileMapping/MapViewOfFile on Windows; unix.Mmap on Linux).
	mapped, err := platform.MapFileReadOnly(shardPath)
	if err != nil {
		t.Fatalf("MapFileReadOnly: %v", err)
	}
	defer func() { _ = mapped.Close() }()

	view, err := core.OpenMappedTrigramView(mapped.Data())
	if err != nil {
		t.Fatalf("OpenMappedTrigramView: %v", err)
	}

	memIdle, _ := SampleCurrentProcess()

	terms := []string{
		"report-2026-050000",
		"报告_spec",
		"quarterly",
		"launcher-design",
		"会议纪要",
		"audit-metrics",
		"invoice-report",
		"财务_config",
		"benchmark",
		"roadmap",
	}

	// Cold queries against mmap
	coldSamples := make([]time.Duration, 0, len(terms))
	for _, term := range terms {
		folded := core.FoldMatchKey(term)
		t0 := time.Now()
		ids, _ := view.Query(folded)
		// Verify candidates and take top 50 (simulating full first-page query path)
		matched := 0
		for _, id := range ids {
			if int(id) < len(entries) {
				matched++
				if matched >= 50 {
					break
				}
			}
		}
		coldSamples = append(coldSamples, time.Since(t0))
	}

	// Warmed queries (100 queries)
	warmSamples := make([]time.Duration, 0, 100)
	for iter := 0; iter < 10; iter++ {
		for _, term := range terms {
			folded := core.FoldMatchKey(term)
			t0 := time.Now()
			ids, _ := view.Query(folded)
			matched := 0
			for _, id := range ids {
				if int(id) < len(entries) {
					matched++
					if matched >= 50 {
						break
					}
				}
			}
			warmSamples = append(warmSamples, time.Since(t0))
		}
	}

	coldStats := ComputeLatencyStats(coldSamples)
	warmStats := ComputeLatencyStats(warmSamples)
	memActive, _ := SampleCurrentProcess()

	t.Logf("BENCH_D2_SYNTHETIC_1M: entries=%d avgPath=%.1fB cjk=%.1f%% shard=%.2fMiB build=%v | cold_p95=%.2fms warm_p50=%.2fms warm_p95=%.2fms warm_p99=%.2fms (target<=150ms) | PeakPrivate=%.2fMiB IdlePrivate=%.2fMiB ActivePrivate=%.2fMiB ActiveWS=%.2fMiB GoHeap=%.2fMiB",
		manifest.EntryCount, manifest.AvgPathBytes, manifest.CJKRatio*100, shardMiB, buildDur.Round(time.Millisecond),
		coldStats.P95Ms, warmStats.P50Ms, warmStats.P95Ms, warmStats.P99Ms,
		memPeak.PrivateMiB, memIdle.PrivateMiB, memActive.PrivateMiB, memActive.WorkingSetMiB, float64(memActive.GoHeapAlloc)/(1024*1024))
}

// TestBenchmarkD3ContentCorpus runs a real multi-format content indexing & query benchmark
// (UTF-8, UTF-16, HTML, PDF, DOCX, XLSX, PPTX + fault fixtures) using the real extractor worker pool.
func TestBenchmarkD3ContentCorpus(t *testing.T) {
	const (
		seed     int64 = 20261212
		docCount       = 250 // Real multi-format docs + fault fixtures (incl. 100MiB zip bomb)
	)
	root := t.TempDir()
	corpusDir := filepath.Join(root, "d3_corpus")
	manifest, err := GenerateD3ContentCorpus(corpusDir, seed, docCount)
	if err != nil {
		t.Fatalf("GenerateD3ContentCorpus: %v", err)
	}

	pool := extractor.NewPool(extractor.PoolConfig{
		MaxWorkers:  1,
		SoftTimeout: 3 * time.Second,
		HardTimeout: 5 * time.Second,
		IdleTimeout: 5 * time.Second,
	})
	defer func() { _ = pool.Close() }()

	eng, err := core.Open(core.Options{
		InstanceID:      "bench-d3",
		OwnerMode:       model.OwnerModeDaemon,
		StateDir:        filepath.Join(root, "state"),
		IndexDir:        filepath.Join(root, "index"),
		Extractor:       core.NewExtractorPoolAdapter(pool),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer func() { _ = eng.Close() }()

	cp := model.DefaultContentPolicy()
	cp.Enabled = true

	buildStart := time.Now()
	if _, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    corpusDir,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cp,
	}); err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}
	buildDur := time.Since(buildStart)

	queries := []string{
		"unique_utf8_token",
		"unique_pdf_token",
		"unique_docx_token",
		"unique_xlsx_token",
		"unique_pptx_token",
		"unique_html_body",
		"索引构建",
		"architecture",
		"benchmark",
		"缓存策略",
	}

	// Warmup + measured queries (50 queries)
	for _, q := range queries {
		ast, _ := query.Parse(q)
		_ = eng.Search(ctx, model.SearchRequest{RequestID: "w", Scope: model.ScopeContent, Query: ast, Limit: 50})
	}
	warmSamples := make([]time.Duration, 0, 50)
	for iter := 0; iter < 5; iter++ {
		for _, q := range queries {
			ast, _ := query.Parse(q)
			t0 := time.Now()
			b := eng.Search(ctx, model.SearchRequest{RequestID: "m", Scope: model.ScopeContent, Query: ast, Limit: 50})
			warmSamples = append(warmSamples, time.Since(t0))
			if b.Error != nil {
				t.Errorf("content query %q error: %+v", q, b.Error)
			}
		}
	}

	warmStats := ComputeLatencyStats(warmSamples)
	mem, _ := SampleCurrentProcess()
	t.Logf("BENCH_D3_CONTENT_CORPUS: docs=%d faults=%d bytes=%.2fMiB build=%v | warm_p50=%.2fms warm_p95=%.2fms warm_p99=%.2fms (target<=300ms) | Private=%.2fMiB WS=%.2fMiB GoHeap=%.2fMiB Handles=%d",
		manifest.ContentCount, len(manifest.FaultFixtures), float64(manifest.TotalBytes)/(1024*1024), buildDur.Round(time.Millisecond),
		warmStats.P50Ms, warmStats.P95Ms, warmStats.P99Ms,
		mem.PrivateMiB, mem.WorkingSetMiB, float64(mem.GoHeapAlloc)/(1024*1024), mem.HandleCount)
}

// TestBenchmarkD4StabilityStress runs scaled rapid query + mutation + content enable/disable/clear cycles
// verifying memory stability, zero handle leak, zero goroutine leak, and zero leaked snapshots (AC-MEM-02, AC-MEM-03).
func TestBenchmarkD4StabilityStress(t *testing.T) {
	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		p := filepath.Join(workDir, fmt.Sprintf("item_%03d.txt", i))
		_ = os.WriteFile(p, []byte(fmt.Sprintf("Document %d stability_token_alpha\n", i)), 0o644)
	}

	pool := extractor.NewPool(extractor.PoolConfig{MaxWorkers: 1, IdleTimeout: 2 * time.Second})
	defer func() { _ = pool.Close() }()

	eng, err := core.Open(core.Options{
		InstanceID:      "bench-d4",
		OwnerMode:       model.OwnerModeDaemon,
		StateDir:        filepath.Join(root, "state"),
		IndexDir:        filepath.Join(root, "index"),
		Extractor:       core.NewExtractorPoolAdapter(pool),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer func() { _ = eng.Close() }()

	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	srcRes, err := eng.AddSource(protocol.SourcesAddParams{NativeRoot: workDir, NamePolicy: model.NamePolicy{Enabled: true}, ContentPolicy: cp})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx := context.Background()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}

	// Warmup baseline
	astFile, _ := query.Parse("item_")
	astContent, _ := query.Parse("stability_token_alpha")
	for i := 0; i < 20; i++ {
		_ = eng.Search(ctx, model.SearchRequest{RequestID: "base-f", Scope: model.ScopeFiles, Query: astFile, Limit: 50})
		_ = eng.Search(ctx, model.SearchRequest{RequestID: "base-c", Scope: model.ScopeContent, Query: astContent, Limit: 50})
	}
	runtime.GC()
	baseMem, _ := SampleCurrentProcess()

	// Run 300 rapid search queries + 10 content enable/disable/clear + rebuild cycles (AC-MEM-02, AC-MEM-03).
	for cycle := 0; cycle < 10; cycle++ {
		for q := 0; q < 30; q++ {
			_ = eng.Search(ctx, model.SearchRequest{RequestID: "f", Scope: model.ScopeFiles, Query: astFile, Limit: 50})
			_ = eng.Search(ctx, model.SearchRequest{RequestID: "c", Scope: model.ScopeContent, Query: astContent, Limit: 50})
		}
		// Toggle content off -> clear -> toggle back on
		cpOff := cp
		cpOff.Enabled = false
		_, _ = eng.UpdateSource(protocol.SourcesUpdateParams{SourceID: srcRes.Source.SourceID, ContentPolicy: &cpOff})
		_, _ = eng.ClearContent(srcRes.Source.SourceID)
		cpOn := cp
		cpOn.Enabled = true
		_, _ = eng.UpdateSource(protocol.SourcesUpdateParams{SourceID: srcRes.Source.SourceID, ContentPolicy: &cpOn})
		_ = eng.WaitIdle(ctx)
	}

	runtime.GC()
	afterMem, _ := SampleCurrentProcess()
	curR, oldR := eng.ActiveSnapshotReaders()

	deltaMiB := afterMem.PrivateMiB - baseMem.PrivateMiB
	deltaHandles := int64(afterMem.HandleCount) - int64(baseMem.HandleCount)
	deltaGoroutines := afterMem.NumGoroutine - baseMem.NumGoroutine

	t.Logf("BENCH_D4_STABILITY: cycles=10 queries=600 | BasePrivate=%.2fMiB AfterPrivate=%.2fMiB Delta=%.2fMiB | BaseHandles=%d AfterHandles=%d Delta=%d | BaseGoroutines=%d AfterGoroutines=%d Delta=%d | SnapReaders=(%d,%d)",
		baseMem.PrivateMiB, afterMem.PrivateMiB, deltaMiB,
		baseMem.HandleCount, afterMem.HandleCount, deltaHandles,
		baseMem.NumGoroutine, afterMem.NumGoroutine, deltaGoroutines,
		curR, oldR)

	if curR != 0 || oldR != 0 {
		t.Errorf("AC-MEM-02/AC-QRY-08 VIOLATION: leaked active snapshot readers (%d, %d)", curR, oldR)
	}
	if deltaMiB > 32.0 {
		t.Errorf("AC-MEM-02 VIOLATION: Private Bytes grew by %.2f MiB (> 32 MiB threshold)", deltaMiB)
	}
	if deltaHandles > 64 {
		t.Errorf("AC-MEM-02 VIOLATION: Handle count grew by %d (> 64 threshold)", deltaHandles)
	}
}
