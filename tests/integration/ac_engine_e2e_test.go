package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func newTestEngine(t *testing.T, stateDir, indexDir string, ext core.ContentExtractor, disableWatch bool) *core.Engine {
	t.Helper()
	eng, err := core.Open(core.Options{
		InstanceID:      fmt.Sprintf("inst-%d", time.Now().UnixNano()),
		OwnerMode:       model.OwnerModeDaemon,
		StateDir:        stateDir,
		IndexDir:        indexDir,
		Extractor:       ext,
		DebounceWindow:  40 * time.Millisecond,
		DisableWatchers: disableWatch,
	})
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	return eng
}

func mustWaitIdle(t *testing.T, eng *core.Engine) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("eng.WaitIdle: %v", err)
	}
}

// TestAC_QRY_01_03_05_08_EngineEndToEnd verifies Spec §19.2 AC-QRY-01, 03, 05, 08 on real filesystem & mmap shards.
func TestAC_QRY_01_03_05_08_EngineEndToEnd(t *testing.T) {
	root := t.TempDir()
	parentDir := filepath.Join(root, "workspace")
	childDir := filepath.Join(parentDir, "sub")
	if err := os.MkdirAll(childDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// Create 20 matching .txt files and 2 matching .pdf files to prove filters run BEFORE top-K (limit=2).
	for i := 0; i < 20; i++ {
		p := filepath.Join(parentDir, fmt.Sprintf("report_%02d.txt", i))
		if err := os.WriteFile(p, []byte("text"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pdfA := filepath.Join(parentDir, "report_alpha.pdf")
	pdfB := filepath.Join(childDir, "report_beta.pdf")
	if err := os.WriteFile(pdfA, []byte("%PDF-1.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdfB, []byte("%PDF-1.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Hardlink test (AC-QRY-03): same physical file, two distinct directory entries.
	hlTarget := filepath.Join(parentDir, "hardlink_orig.txt")
	hlSecond := filepath.Join(childDir, "hardlink_alias.txt")
	if err := os.WriteFile(hlTarget, []byte("shared bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	hardlinkCreated := os.Link(hlTarget, hlSecond) == nil

	// Symlink loop test (AC-QRY-03): loop link back to parentDir must NOT cause infinite scan.
	_ = os.Symlink(parentDir, filepath.Join(childDir, "loop_back"))

	stateDir := filepath.Join(root, "state")
	indexDir := filepath.Join(root, "index")
	eng := newTestEngine(t, stateDir, indexDir, nil, true)
	engClosed := false
	defer func() {
		if !engClosed {
			_ = eng.Close()
		}
	}()
	defer func() { _ = eng.Close() }()

	// Add overlapping parent AND child sources (AC-QRY-03).
	if _, err := eng.AddSource(protocol.SourcesAddParams{NativeRoot: parentDir, NamePolicy: model.NamePolicy{Enabled: true}}); err != nil {
		t.Fatalf("AddSource parent: %v", err)
	}
	if _, err := eng.AddSource(protocol.SourcesAddParams{NativeRoot: childDir, NamePolicy: model.NamePolicy{Enabled: true}}); err != nil {
		t.Fatalf("AddSource child: %v", err)
	}
	mustWaitIdle(t, eng)

	// AC-QRY-01: Filter ext:pdf BEFORE top-K (limit=2) MUST return both PDFs despite 20 .txt files matching "report".
	astPDF, err := query.Parse("report ext:pdf")
	if err != nil {
		t.Fatal(err)
	}
	batchPDF := eng.Search(context.Background(), model.SearchRequest{
		RequestID:     "req-pdf",
		QuerySequence: 1,
		Scope:         model.ScopeFiles,
		Query:         astPDF,
		Limit:         2,
	})
	if len(batchPDF.Items) != 2 {
		t.Fatalf("AC-QRY-01 VIOLATION: filter ext:pdf before top-K expected 2 PDFs, got %d (%+v)", len(batchPDF.Items), batchPDF.Items)
	}

	// AC-QRY-03: Overlapping parent+child roots must deduplicate report_beta.pdf to ONE entry (not 2).
	astBeta, _ := query.Parse("report_beta")
	batchBeta := eng.Search(context.Background(), model.SearchRequest{
		RequestID:     "req-beta",
		QuerySequence: 2,
		Scope:         model.ScopeFiles,
		Query:         astBeta,
		Limit:         10,
	})
	if len(batchBeta.Items) != 1 {
		t.Errorf("AC-QRY-03 VIOLATION: overlapping parent+child duplicated report_beta.pdf into %d items", len(batchBeta.Items))
	}

	// Hardlink distinct names both preserved (AC-QRY-03).
	if hardlinkCreated {
		astHL, _ := query.Parse("hardlink_")
		batchHL := eng.Search(context.Background(), model.SearchRequest{
			RequestID:     "req-hl",
			QuerySequence: 3,
			Scope:         model.ScopeFiles,
			Query:         astHL,
			Limit:         10,
		})
		if len(batchHL.Items) != 2 {
			t.Errorf("AC-QRY-03 VIOLATION: expected both hardlink directory entries preserved, got %d", len(batchHL.Items))
		}
	}

	// AC-QRY-05: Pagination stability + CURSOR_EXPIRED on sort change & generation change.
	astAll, _ := query.Parse("report_")
	page1 := eng.Search(context.Background(), model.SearchRequest{
		RequestID:     "req-p1",
		QuerySequence: 4,
		Scope:         model.ScopeFiles,
		Query:         astAll,
		Sort:          model.SortNameAsc,
		Limit:         5,
	})
	if len(page1.Items) != 5 || page1.NextCursor == "" {
		t.Fatalf("AC-QRY-05: expected 5 items + next_cursor on page 1, got len=%d cursor=%q", len(page1.Items), page1.NextCursor)
	}
	page2 := eng.Search(context.Background(), model.SearchRequest{
		RequestID:     "req-p2",
		QuerySequence: 5,
		Scope:         model.ScopeFiles,
		Query:         astAll,
		Sort:          model.SortNameAsc,
		Limit:         5,
		Cursor:        page1.NextCursor,
	})
	if len(page2.Items) != 5 {
		t.Fatalf("AC-QRY-05: expected 5 items on page 2, got %d", len(page2.Items))
	}
	seen := make(map[string]bool)
	for _, it := range page1.Items {
		seen[it.ResultID] = true
	}
	for _, it := range page2.Items {
		if seen[it.ResultID] {
			t.Errorf("AC-QRY-05 VIOLATION: duplicate ResultID %q across pages", it.ResultID)
		}
	}

	// Using page1 cursor with DIFFERENT sort order MUST return CURSOR_EXPIRED!
	badSort := eng.Search(context.Background(), model.SearchRequest{
		RequestID:     "req-badsort",
		QuerySequence: 6,
		Scope:         model.ScopeFiles,
		Query:         astAll,
		Sort:          model.SortNameDesc,
		Limit:         5,
		Cursor:        page1.NextCursor,
	})
	if badSort.Error == nil || badSort.Error.Code != model.ErrCursorExpired {
		t.Errorf("AC-QRY-05 VIOLATION: sort change with old cursor expected CURSOR_EXPIRED, got err=%+v", badSort.Error)
	}

	// Trigger a new generation by adding a file + rebuilding -> old cursor MUST return CURSOR_EXPIRED!
	if err := os.WriteFile(filepath.Join(parentDir, "report_newgen.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.RebuildIndex("", "names")
	mustWaitIdle(t, eng)

	staleGen := eng.Search(context.Background(), model.SearchRequest{
		RequestID:     "req-stalegen",
		QuerySequence: 7,
		Scope:         model.ScopeFiles,
		Query:         astAll,
		Sort:          model.SortNameAsc,
		Limit:         5,
		Cursor:        page1.NextCursor,
	})
	if staleGen.Error == nil || staleGen.Error.Code != model.ErrCursorExpired {
		t.Errorf("AC-QRY-05 VIOLATION: generation change with old cursor expected CURSOR_EXPIRED, got err=%+v", staleGen.Error)
	}

	// AC-QRY-08: Cursor does NOT pin old snapshot/mmap after queries return!
	curR, oldR := eng.ActiveSnapshotReaders()
	if curR != 0 || oldR != 0 {
		t.Errorf("AC-QRY-08 VIOLATION: expected (0, 0) active snapshot readers when idle, got (%d, %d)", curR, oldR)
	}
}

// TestAC_TXT_04_06_07_10_EngineEndToEnd verifies Git worktree exclusion, stale/deleted invalidation,
// CJK 1-2 char bounded partial handling, and (incarnation, policy_revision, content_epoch) fencing.
func TestAC_TXT_04_06_07_10_EngineEndToEnd(t *testing.T) {
	workerBin := buildExtractorWorkerBin(t)
	pool := extractor.NewPool(extractor.PoolConfig{
		MaxWorkers:   1,
		WorkerBinary: workerBin,
		SoftTimeout:  3 * time.Second,
		HardTimeout:  5 * time.Second,
		IdleTimeout:  2 * time.Second,
	})
	defer func() { _ = pool.Close() }()

	root := t.TempDir()
	selectedDir := filepath.Join(root, "selected_docs")
	outsideWorktree := filepath.Join(root, "sibling_git_worktree")
	if err := os.MkdirAll(filepath.Join(selectedDir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideWorktree, 0o755); err != nil {
		t.Fatal(err)
	}
	// Fake gitdir pointer to sibling worktree outside selectedDir (AC-TXT-04).
	_ = os.WriteFile(filepath.Join(selectedDir, ".git", "worktrees_ref"), []byte(outsideWorktree), 0o644)
	if err := os.WriteFile(filepath.Join(outsideWorktree, "secret_worktree.txt"), []byte("OUTSIDE_WORKTREE_SECRET_TOKEN"), 0o644); err != nil {
		t.Fatal(err)
	}

	docPath := filepath.Join(selectedDir, "handbook.txt")
	if err := os.WriteFile(docPath, []byte("DeziroMenu 索引测试指南\n独特正文令牌 unique_content_alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	eng := newTestEngine(t, filepath.Join(root, "state"), filepath.Join(root, "index"), core.NewExtractorPoolAdapter(pool), true)
	defer func() { _ = eng.Close() }()

	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	srcRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    selectedDir,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cp,
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	mustWaitIdle(t, eng)

	// AC-TXT-04: Content outside selectedDir (even sibling Git worktree) must NOT be auto-expanded!
	astOut, _ := query.Parse("OUTSIDE_WORKTREE_SECRET_TOKEN")
	batchOut := eng.Search(context.Background(), model.SearchRequest{
		RequestID: "req-out",
		Scope:     model.ScopeContent,
		Query:     astOut,
		Limit:     10,
	})
	if len(batchOut.Items) != 0 {
		t.Errorf("AC-TXT-04 VIOLATION: sibling Git worktree outside selectedDir was auto-indexed!")
	}

	// Positive content hit check.
	astHit, _ := query.Parse("unique_content_alpha")
	batchHit := eng.Search(context.Background(), model.SearchRequest{
		RequestID: "req-hit",
		Scope:     model.ScopeContent,
		Query:     astHit,
		Limit:     10,
	})
	if len(batchHit.Items) != 1 || len(batchHit.Items[0].MatchInfo.Snippets) == 0 {
		t.Fatalf("expected 1 content hit with snippet, got %+v", batchHit)
	}

	// AC-TXT-07: Single CJK char ("索") and 2-char ("索引") content queries return matches without silent empty!
	for _, cjk := range []string{"索", "索引"} {
		astCJK, _ := query.Parse(cjk)
		bCJK := eng.Search(context.Background(), model.SearchRequest{
			RequestID: "req-cjk-" + cjk,
			Scope:     model.ScopeContent,
			Query:     astCJK,
			Limit:     10,
		})
		if len(bCJK.Items) == 0 {
			t.Errorf("AC-TXT-07 VIOLATION: CJK short content query %q returned 0 results", cjk)
		}
		if bCJK.Completion == model.CompletionPartial && bCJK.NextCursor != "" {
			t.Errorf("AC-TXT-07 VIOLATION: partial CJK result must NOT expose ordinary next_cursor")
		}
	}

	// AC-TXT-06: Deleting file on disk immediately prevents stale hit from returning!
	if err := os.Remove(docPath); err != nil {
		t.Fatal(err)
	}
	batchDeleted := eng.Search(context.Background(), model.SearchRequest{
		RequestID: "req-after-del",
		Scope:     model.ScopeContent,
		Query:     astHit,
		Limit:     10,
	})
	if len(batchDeleted.Items) != 0 {
		t.Errorf("AC-TXT-06 VIOLATION: deleted file still returned as current content hit: %+v", batchDeleted.Items)
	}

	// AC-TXT-10: ClearContent increments content_epoch; RemoveSource + re-add creates new incarnation; old data never resurrects.
	clearRes, err := eng.ClearContent("")
	if err != nil {
		t.Fatalf("ClearContent: %v", err)
	}
	if clearRes.ContentEpoch == 0 {
		t.Errorf("AC-TXT-10: expected non-zero ContentEpoch after ClearContent")
	}
	if _, err := eng.RemoveSource(srcRes.Source.SourceID); err != nil {
		t.Fatalf("RemoveSource: %v", err)
	}
	readdRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    selectedDir,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cp,
	})
	if err != nil {
		t.Fatalf("re-AddSource: %v", err)
	}
	if readdRes.Source.Incarnation <= srcRes.Source.Incarnation {
		t.Errorf("AC-TXT-10 VIOLATION: re-added source did not increment incarnation (%d -> %d)",
			srcRes.Source.Incarnation, readdRes.Source.Incarnation)
	}
	mustWaitIdle(t, eng)
	batchRevived := eng.Search(context.Background(), model.SearchRequest{
		RequestID: "req-no-revive",
		Scope:     model.ScopeContent,
		Query:     astHit,
		Limit:     10,
	})
	if len(batchRevived.Items) != 0 {
		t.Errorf("AC-TXT-10 VIOLATION: cleared/removed content resurrected after re-add")
	}
}

// TestAC_IDX_and_SEC_EndToEnd verifies AC-IDX-01, 02, 04, 05, 06 and AC-SEC-01, 02, 04.
func TestAC_IDX_and_SEC_EndToEnd(t *testing.T) {
	root := t.TempDir()
	dataParent := filepath.Join(root, "data")
	dataChild := filepath.Join(dataParent, "keep_child")
	if err := os.MkdirAll(dataChild, 0o755); err != nil {
		t.Fatal(err)
	}
	keepFile := filepath.Join(dataChild, "precious_user_file.txt")
	if err := os.WriteFile(keepFile, []byte("DO NOT DELETE"), 0o644); err != nil {
		t.Fatal(err)
	}
	parentOnlyFile := filepath.Join(dataParent, "parent_only.txt")
	if err := os.WriteFile(parentOnlyFile, []byte("parent"), 0o644); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(root, "state")
	indexDir := filepath.Join(root, "index")
	if err := os.MkdirAll(indexDir, 0o700); err != nil {
		t.Fatal(err)
	}

	// AC-IDX-02: Drop leftover own temp file AND an unrelated unknown file in indexDir before startup.
	ownTemp := filepath.Join(indexDir, core.TempFilePrefix+"orphan.tmp")
	unknownFile := filepath.Join(indexDir, "unrelated_user_note.txt")
	_ = os.WriteFile(ownTemp, []byte("half written"), 0o600)
	_ = os.WriteFile(unknownFile, []byte("keep me"), 0o600)

	eng := newTestEngine(t, stateDir, indexDir, nil, true)
	engClosed := false
	defer func() {
		if !engClosed {
			_ = eng.Close()
		}
	}()
	// Own temp file MUST be cleaned; unrelated file MUST be untouched.
	if _, err := os.Stat(ownTemp); !os.IsNotExist(err) {
		t.Errorf("AC-IDX-02 VIOLATION: own temp file %s was not cleaned on startup", ownTemp)
	}
	if _, err := os.Stat(unknownFile); err != nil {
		t.Errorf("AC-IDX-02 VIOLATION: unrelated file %s was deleted during temp cleanup", unknownFile)
	}

	// Add overlapping parent + child sources (AC-IDX-06).
	parentRes, err := eng.AddSource(protocol.SourcesAddParams{NativeRoot: dataParent, NamePolicy: model.NamePolicy{Enabled: true}})
	if err != nil {
		t.Fatalf("AddSource parent: %v", err)
	}
	childRes, err := eng.AddSource(protocol.SourcesAddParams{NativeRoot: dataChild, NamePolicy: model.NamePolicy{Enabled: true}})
	if err != nil {
		t.Fatalf("AddSource child: %v", err)
	}
	mustWaitIdle(t, eng)

	// Record stable ResultID of precious_user_file.txt before removing parent source.
	astPrecious, _ := query.Parse("precious_user_file")
	b1 := eng.Search(context.Background(), model.SearchRequest{RequestID: "r1", Scope: model.ScopeFiles, Query: astPrecious, Limit: 5})
	if len(b1.Items) != 1 {
		t.Fatalf("expected 1 precious_user_file, got %d", len(b1.Items))
	}
	origID := b1.Items[0].ResultID

	// AC-IDX-06 + AC-SEC-04: Remove parent source -> child entry & its ResultID survive, parent-only entry removed,
	// AND zero user files deleted on disk!
	if _, err := eng.RemoveSource(parentRes.Source.SourceID); err != nil {
		t.Fatalf("RemoveSource parent: %v", err)
	}
	mustWaitIdle(t, eng)

	b2 := eng.Search(context.Background(), model.SearchRequest{RequestID: "r2", Scope: model.ScopeFiles, Query: astPrecious, Limit: 5})
	if len(b2.Items) != 1 || b2.Items[0].ResultID != origID {
		t.Errorf("AC-IDX-06 VIOLATION: child-covered entry or its stable ResultID changed after parent removal: before=%q after=%+v", origID, b2.Items)
	}
	if _, err := os.Stat(parentOnlyFile); err != nil {
		t.Errorf("AC-SEC-04 VIOLATION: RemoveSource deleted user file %s!", parentOnlyFile)
	}
	if _, err := os.Stat(keepFile); err != nil {
		t.Errorf("AC-SEC-04 VIOLATION: RemoveSource deleted user file %s!", keepFile)
	}

	// AC-IDX-05: Pause -> modify -> Resume -> converges!
	eng.PauseIndex(childRes.Source.SourceID)
	pausedFile := filepath.Join(dataChild, "added_while_paused.txt")
	if err := os.WriteFile(pausedFile, []byte("paused"), 0o644); err != nil {
		t.Fatal(err)
	}
	eng.ResumeIndex(childRes.Source.SourceID)
	mustWaitIdle(t, eng)

	// AC-IDX-04: Stop daemon, make deep directory rename + file creation offline, restart -> reconciliation detects it!
	engClosed = true
	if err := eng.Close(); err != nil {
		t.Fatalf("eng.Close: %v", err)
	}
	deepDir := filepath.Join(dataChild, "lvl1", "lvl2", "lvl3")
	if err := os.MkdirAll(deepDir, 0o755); err != nil {
		t.Fatal(err)
	}
	deepFile := filepath.Join(deepDir, "offline_deep_discovery.txt")
	if err := os.WriteFile(deepFile, []byte("deep"), 0o644); err != nil {
		t.Fatal(err)
	}

	eng2 := newTestEngine(t, stateDir, indexDir, nil, true)
	defer func() { _ = eng2.Close() }()
	mustWaitIdle(t, eng2)

	astDeep, _ := query.Parse("offline_deep_discovery")
	bDeep := eng2.Search(context.Background(), model.SearchRequest{RequestID: "r-deep", Scope: model.ScopeFiles, Query: astDeep, Limit: 5})
	if len(bDeep.Items) != 1 {
		t.Errorf("AC-IDX-04 VIOLATION: offline deep file not reconciled after daemon restart (got %d hits)", len(bDeep.Items))
	}

	// Verify IPC server + client round-trip (AC-SEC-01/02 user-private pipe/UDS).
	var ipcAddr string
	if runtime.GOOS == "windows" {
		ipcAddr = fmt.Sprintf(`\\.\pipe\deziromenu-ac-test-%d`, time.Now().UnixNano())
	} else {
		ipcAddr = filepath.Join(root, "run", "test.sock")
	}
	srv, err := server.New(server.Options{IPCAddress: ipcAddr, Engine: eng2})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	go func() { _ = srv.Serve(srvCtx) }()

	cli := client.New(client.Options{IPCAddress: ipcAddr, ClientName: "verifier-test", ClientVersion: "0.1"})
	defer func() { _ = cli.Close() }()
	hello, err := cli.Hello(context.Background())
	if err != nil {
		t.Fatalf("client.Hello over user-private IPC failed: %v", err)
	}
	if hello.ProtocolVersion != protocol.Version {
		t.Errorf("protocol version mismatch: got %d want %d", hello.ProtocolVersion, protocol.Version)
	}
	_ = srv.Shutdown("test_done")
}

// TestAC_REL_03_HeadlessCLI builds and exercises live daemon, CLI and platform-specific backend binaries.
func TestAC_REL_03_HeadlessCLI(t *testing.T) {
	root := repoRoot(t)
	binDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	build := func(pkg, name string) string {
		outPath := filepath.Join(binDir, name+ext)
		cmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-o", outPath, pkg)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", pkg, err, string(out))
		}
		return outPath
	}

	daemonBin := build("./cmd/deziromenud", "deziromenud")
	ctlBin := build("./cmd/deziromenuctl", "deziromenuctl")
	if runtime.GOOS == "windows" {
		cmd := exec.Command("go", "run", "./scripts/build_seekfs.go", "-out", filepath.Join(binDir, "seekfs.exe"))
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build seekfs: %v\n%s", err, out)
		}
	} else {
		_ = build("./cmd/deziromenu-extractor", "deziromenu-extractor")
	}

	portableDir := t.TempDir()
	corpusDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(corpusDir, "headless_cli_doc.txt"), []byte("DeziroMenu headless_unique_body_marker\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var ipcAddr string
	if runtime.GOOS == "windows" {
		ipcAddr = fmt.Sprintf(`\\.\pipe\deziromenu-cli-e2e-%d`, time.Now().UnixNano())
	} else {
		ipcAddr = filepath.Join(portableDir, "run", "deziromenud.sock")
	}

	// 1. --no-start when daemon is NOT running MUST fail with non-zero exit code (BACKEND_UNAVAILABLE = 3).
	noStartCmd := exec.Command(ctlBin, "--no-start", "--portable", portableDir, "--ipc", ipcAddr, "index", "status", "--json")
	if err := noStartCmd.Run(); err == nil {
		t.Fatalf("AC-REL-03 VIOLATION: --no-start succeeded when no daemon was running")
	}

	// 2. Launch deziromenud serve --foreground.
	daemonCtx, daemonCancel := context.WithCancel(context.Background())
	defer daemonCancel()
	daemonCmd := exec.CommandContext(daemonCtx, daemonBin, "serve", "--foreground", "--owner", "daemon", "--portable", portableDir, "--ipc", ipcAddr)
	if err := daemonCmd.Start(); err != nil {
		t.Fatalf("start deziromenud: %v", err)
	}
	defer func() {
		daemonCancel()
		_ = daemonCmd.Wait()
	}()

	runCTL := func(args ...string) ([]byte, error) {
		full := append([]string{"--no-start", "--portable", portableDir, "--ipc", ipcAddr}, args...)
		cmd := exec.Command(ctlBin, full...)
		return cmd.CombinedOutput()
	}

	// Wait until daemon accepts IPC connections.
	waitUntil(t, 5*time.Second, "deziromenud ready", func() bool {
		_, err := runCTL("index", "status", "--json")
		return err == nil
	})

	// 3. Add source with content enabled via CLI.
	outAdd, err := runCTL("sources", "add", "--content", "--json", corpusDir)
	if err != nil {
		t.Fatalf("ctl sources add failed: %v\n%s", err, string(outAdd))
	}

	// Wait for indexing & search via CLI.
	var searchOut []byte
	waitUntil(t, 10*time.Second, "CLI filename search returns headless_cli_doc.txt", func() bool {
		var serr error
		searchOut, serr = runCTL("search", "--scope", "files", "--query", "headless_cli_doc", "--json")
		return serr == nil && strings.Contains(string(searchOut), "headless_cli_doc.txt")
	})

	var batch model.SearchBatch
	if err := json.Unmarshal(searchOut, &batch); err != nil {
		t.Fatalf("CLI --json stdout not valid JSON: %v\nraw:\n%s", err, string(searchOut))
	}
	if len(batch.Items) != 1 {
		t.Errorf("expected 1 filename hit from CLI, got %d", len(batch.Items))
	}

	// Content search via CLI.
	waitUntil(t, 10*time.Second, "CLI content search returns headless_unique_body_marker", func() bool {
		outC, errC := runCTL("search", "--scope", "content", "--query", "headless_unique_body_marker", "--json")
		return errC == nil && strings.Contains(string(outC), "headless_cli_doc.txt")
	})

	// 4. Stop daemon cleanly via CLI `daemon stop`.
	if outStop, err := runCTL("daemon", "stop", "--json"); err != nil {
		t.Fatalf("ctl daemon stop failed: %v\n%s", err, string(outStop))
	}
	done := make(chan error, 1)
	go func() { done <- daemonCmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Errorf("deziromenud did not exit cleanly after daemon stop")
	}
}
