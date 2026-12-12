//go:build windows

package benchmarks

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// TestComparisonEverythingAC_REL_04 runs a strictly apples-to-apples filename search comparison
// between DeziroMenu (deziromenud + deziromenuctl + persistent IPC) and Voidtools Everything
// (portable folder-indexing mode, ordinary user, zero NTFS full-volume auto-include) on the
// exact same real NTFS directory tree (Spec §15.4, AC-REL-04).
//
// Set DEZIRO_EVERYTHING_DIR to a directory containing everything.exe and es.exe to run.
func TestComparisonEverythingAC_REL_04(t *testing.T) {
	evDir := strings.TrimSpace(os.Getenv("DEZIRO_EVERYTHING_DIR"))
	if evDir == "" {
		t.Skip("DEZIRO_EVERYTHING_DIR not set; skipping Everything comparison benchmark")
	}
	evExe := filepath.Join(evDir, "everything.exe")
	esExe := filepath.Join(evDir, "es.exe")
	if _, err := os.Stat(evExe); err != nil {
		t.Fatalf("everything.exe not found at %s: %v", evExe, err)
	}
	if _, err := os.Stat(esExe); err != nil {
		t.Fatalf("es.exe not found at %s: %v", esExe, err)
	}

	// Resolve repo root to build release binaries cleanly.
	wd, _ := os.Getwd()
	repoRoot := filepath.Clean(filepath.Join(wd, "..", ".."))
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Fatalf("cannot locate repo root from %s", wd)
	}

	const seed int64 = 20261212
	fileCount := 10000
	if raw := strings.TrimSpace(os.Getenv("DEZIRO_CMP_FILES")); raw != "" {
		if n, perr := strconv.Atoi(raw); perr == nil && n > 0 {
			fileCount = n
		}
	}
	workRoot := t.TempDir()
	corpusDir := filepath.Join(workRoot, "shared_corpus")
	genStart := time.Now()
	manifest, err := GenerateRealFS(corpusDir, seed, fileCount)
	if err != nil {
		t.Fatalf("GenerateRealFS: %v", err)
	}
	t.Logf("SHARED_CORPUS: root=%s files=%d dirs=%d total_entries=%d avgPath=%.1fB gen=%v",
		corpusDir, fileCount, manifest.DirCount, manifest.EntryCount, manifest.AvgPathBytes, time.Since(genStart).Round(time.Millisecond))

	queries := []string{
		"report",
		"报告",
		"spec",
		"annual report",
		"backup",
		"config",
		"设计",
		"summary",
		"budget",
		"notes",
	}

	// =========================================================================
	// 1. Voidtools Everything 1.4 (Portable Folder Indexing Mode, Ordinary User)
	// =========================================================================
	evWork := filepath.Join(workRoot, "everything_work")
	if err := os.MkdirAll(evWork, 0o755); err != nil {
		t.Fatal(err)
	}
	evIni := filepath.Join(evWork, "Everything.ini")
	evDB := filepath.Join(evWork, "Everything.db")
	evInstance := fmt.Sprintf("deziro_cmp_%d", time.Now().UnixNano()%100000)

	// Escape backslashes for Everything.ini JSON-like folder array.
	iniJSONPath, _ := json.Marshal(corpusDir)
	iniContent := fmt.Sprintf(`[Everything]
run_in_background=1
show_tray_icon=0
check_for_updates_on_startup=0
auto_include_fixed_volumes=0
auto_include_removable_volumes=0
auto_include_fixed_refs_volumes=0
auto_include_removable_refs_volumes=0
auto_include_fixed_fat_volumes=0
auto_include_removable_fat_volumes=0
allow_http_server=0
allow_etp_server=0
index_size=1
index_date_modified=1
folders=%s
folder_monitor_changes=1
folder_buffer_size_list=65536
folder_rescan_if_full_list=0
folder_update_types=0
`, string(iniJSONPath))
	if err := os.WriteFile(evIni, []byte(iniContent), 0o644); err != nil {
		t.Fatal(err)
	}

	evBuildStart := time.Now()
	evCmd := exec.Command(evExe, "-instance", evInstance, "-startup", "-config", evIni, "-db", evDB)
	if err := evCmd.Start(); err != nil {
		t.Fatalf("start everything.exe: %v", err)
	}
	defer func() {
		_ = exec.Command(evExe, "-instance", evInstance, "-exit").Run()
		time.Sleep(300 * time.Millisecond)
		if evCmd.Process != nil {
			_ = evCmd.Process.Kill()
		}
		_, _ = evCmd.Process.Wait()
	}()

	// Wait until Everything finishes indexing the shared corpus (scale timeout for 200k+ entries).
	evReady := false
	var evIndexedCount int
	indexTimeout := 90 * time.Second
	if fileCount >= 100000 {
		indexTimeout = 5 * time.Minute
	}
	deadline := time.Now().Add(indexTimeout)
	for time.Now().Before(deadline) {
		out, err := exec.Command(esExe, "-instance", evInstance, "-get-result-count").Output()
		if err == nil {
			var cnt int
			if _, serr := fmt.Sscanf(strings.TrimSpace(string(out)), "%d", &cnt); serr == nil && cnt >= fileCount {
				evIndexedCount = cnt
				evReady = true
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	evBuildDur := time.Since(evBuildStart)
	if !evReady {
		t.Fatalf("Everything did not finish indexing %d entries within 45s", fileCount)
	}
	evIdleMem, _ := SampleProcess(evCmd.Process.Pid)

	// Measure ES.exe CLI roundtrip latency (50 queries = 5 iters * 10 queries).
	evCLISamples := make([]time.Duration, 0, 50)
	for iter := 0; iter < 5; iter++ {
		for _, q := range queries {
			qCtx, qCancel := context.WithTimeout(context.Background(), 5*time.Second)
			t0 := time.Now()
			out, err := exec.CommandContext(qCtx, esExe, "-instance", evInstance, "-n", "50", q).Output()
			dur := time.Since(t0)
			qCancel()
			if err != nil && len(out) == 0 {
				t.Logf("es.exe query %q note: %v", q, err)
			}
			evCLISamples = append(evCLISamples, dur)
		}
	}
	evActiveMem, _ := SampleProcess(evCmd.Process.Pid)
	evCLIStats := ComputeLatencyStats(evCLISamples)

	// Stop Everything cleanly (which flushes Everything.db to disk) with bounded timeout.
	exitCtx, exitCancel := context.WithTimeout(context.Background(), 3*time.Second)
	_ = exec.CommandContext(exitCtx, evExe, "-instance", evInstance, "-exit").Run()
	exitCancel()
	time.Sleep(500 * time.Millisecond)
	if evCmd.Process != nil {
		_ = evCmd.Process.Kill()
		_, _ = evCmd.Process.Wait()
	}
	evDBSize := fileSizeOrZero(evDB)

	// =========================================================================
	// 2. DeziroMenu (deziromenud + deziromenuctl + persistent IPC, Ordinary User)
	// =========================================================================
	binDir := filepath.Join(workRoot, "bins")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	daemonBin := filepath.Join(binDir, "deziromenud.exe")
	ctlBin := filepath.Join(binDir, "deziromenuctl.exe")
	for _, b := range []struct{ out, pkg string }{
		{daemonBin, "./cmd/deziromenud"},
		{ctlBin, "./cmd/deziromenuctl"},
	} {
		cmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-o", b.out, b.pkg)
		cmd.Dir = repoRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", b.pkg, err, string(out))
		}
	}

	dzPort := filepath.Join(workRoot, "deziro_port")
	dzPipe := fmt.Sprintf(`\\.\pipe\deziromenu-ev-cmp-%d`, time.Now().UnixNano())
	dCmd := exec.Command(daemonBin, "serve", "--foreground", "--owner", "daemon", "--portable", dzPort, "--ipc", dzPipe)
	if err := dCmd.Start(); err != nil {
		t.Fatalf("start deziromenud: %v", err)
	}
	defer func() {
		_ = exec.Command(ctlBin, "--no-start", "--portable", dzPort, "--ipc", dzPipe, "daemon", "stop", "--json").Run()
		time.Sleep(300 * time.Millisecond)
		if dCmd.Process != nil {
			_ = dCmd.Process.Kill()
		}
		_, _ = dCmd.Process.Wait()
	}()

	// Wait until daemon accepts IPC.
	ctx := context.Background()
	cli := client.New(client.Options{IPCAddress: dzPipe, ClientName: "ev-cmp", ClientVersion: "0.0.1"})
	defer func() { _ = cli.Close() }()
	for i := 0; i < 50; i++ {
		if _, err := cli.Hello(ctx); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	dzBuildStart := time.Now()
	if _, err := cli.SourcesAdd(ctx, protocol.SourcesAddParams{
		NativeRoot: corpusDir,
		NamePolicy: model.NamePolicy{Enabled: true},
	}); err != nil {
		t.Fatalf("SourcesAdd: %v", err)
	}
	// Poll IndexStatus until Ready.
	var dzIndexedCount int64
	dzDeadline := time.Now().Add(indexTimeout)
	for time.Now().Before(dzDeadline) {
		st, err := cli.IndexStatus(ctx, "")
		if err == nil && len(st.Statuses) == 1 && st.Statuses[0].State == model.SourceStateReady {
			dzIndexedCount = st.Statuses[0].Counts.Indexed
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	dzBuildDur := time.Since(dzBuildStart)

	time.Sleep(300 * time.Millisecond)
	dzIdleMem, _ := SampleProcess(dCmd.Process.Pid)
	dzIndexDisk := dirSizeBytes(filepath.Join(dzPort, "index"))

	// Measure DeziroMenu persistent IPC search latency (same 50 queries, matching GUI search path).
	dzIPCSamples := make([]time.Duration, 0, 50)
	var seq uint64
	for iter := 0; iter < 5; iter++ {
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
			dur := time.Since(t0)
			if err != nil {
				t.Fatalf("DeziroMenu IPC search %q: %v", q, err)
			}
			dzIPCSamples = append(dzIPCSamples, dur)
		}
	}

	// Also measure DeziroMenu CLI (deziromenuctl.exe) roundtrip latency for direct CLI-to-CLI comparison with es.exe.
	dzCLISamples := make([]time.Duration, 0, 50)
	for iter := 0; iter < 5; iter++ {
		for _, q := range queries {
			t0 := time.Now()
			_ = exec.Command(ctlBin, "--no-start", "--portable", dzPort, "--ipc", dzPipe, "search", "--scope", "files", "--limit", "50", "--query", q, "--json").Run()
			dzCLISamples = append(dzCLISamples, time.Since(t0))
		}
	}
	dzActiveMem, _ := SampleProcess(dCmd.Process.Pid)
	dzIPCStats := ComputeLatencyStats(dzIPCSamples)
	dzCLIStats := ComputeLatencyStats(dzCLISamples)

	t.Logf("CMP_EVERYTHING: indexed=%d build=%v disk=%.2fMiB | IdlePrivate=%.2fMiB IdleWS=%.2fMiB ActivePrivate=%.2fMiB ActiveWS=%.2fMiB PeakWS=%.2fMiB Handles=%d | ES_CLI p50=%.2fms p95=%.2fms p99=%.2fms",
		evIndexedCount, evBuildDur.Round(time.Millisecond), float64(evDBSize)/(1024*1024),
		evIdleMem.PrivateMiB, evIdleMem.WorkingSetMiB, evActiveMem.PrivateMiB, evActiveMem.WorkingSetMiB, float64(evActiveMem.PeakWorkingSet)/(1024*1024), evActiveMem.HandleCount,
		evCLIStats.P50Ms, evCLIStats.P95Ms, evCLIStats.P99Ms)

	t.Logf("CMP_DEZIROMENU: indexed=%d build=%v disk=%.2fMiB | IdlePrivate=%.2fMiB IdleWS=%.2fMiB ActivePrivate=%.2fMiB ActiveWS=%.2fMiB PeakWS=%.2fMiB Handles=%d | IPC p50=%.2fms p95=%.2fms p99=%.2fms | CTL_CLI p50=%.2fms p95=%.2fms p99=%.2fms",
		dzIndexedCount, dzBuildDur.Round(time.Millisecond), float64(dzIndexDisk)/(1024*1024),
		dzIdleMem.PrivateMiB, dzIdleMem.WorkingSetMiB, dzActiveMem.PrivateMiB, dzActiveMem.WorkingSetMiB, float64(dzActiveMem.PeakWorkingSet)/(1024*1024), dzActiveMem.HandleCount,
		dzIPCStats.P50Ms, dzIPCStats.P95Ms, dzIPCStats.P99Ms,
		dzCLIStats.P50Ms, dzCLIStats.P95Ms, dzCLIStats.P99Ms)
}

func fileSizeOrZero(p string) int64 {
	if fi, err := os.Stat(p); err == nil {
		return fi.Size()
	}
	return 0
}

func dirSizeBytes(dir string) int64 {
	var total int64
	_ = filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			total += info.Size()
		}
		return nil
	})
	return total
}
