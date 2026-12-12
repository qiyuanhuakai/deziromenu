package core_test

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"runtime"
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

// TestV013_UpdateSourceLiveSwitchToNTFSAcceleration verifies that calling UpdateSource to switch
// an existing directory_walk source to ntfs_accelerated probes the helper live (never stale cache),
// immediately transitions effective mode to ntfs_accelerated, clears FallbackReason, and triggers
// a fresh NTFS MFT enumeration + USN checkpoint.
func TestV013_UpdateSourceLiveSwitchToNTFSAcceleration(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS FSType/volume acceleration test")
	}

	root := t.TempDir()
	localFile := filepath.Join(root, "ordinary_walk_seed.txt")
	_ = os.WriteFile(localFile, []byte("seed"), 0o600)
	ntfsOnlyPath := filepath.Join(root, "mft_switched_record.docx")

	ln := newTestMemListener()
	defer ln.Close()

	backend := &fakeElevatedBackend{
		enumRecords: []ntfshelper.MetadataRecord{
			{
				FRN:             5001,
				NativePath:      localFile,
				Name:            "ordinary_walk_seed.txt",
				SizeBytes:       4,
				SizeKnown:       true,
				ModTimeUnixNano: time.Now().UnixNano(),
			},
			{
				FRN:             5002,
				NativePath:      ntfsOnlyPath,
				Name:            "mft_switched_record.docx",
				SizeBytes:       2048,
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

	// Helper starts OFFLINE so initial AddSource runs in ordinary directory_walk mode.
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
		NTFSProbeTTL:     2 * time.Second,
		DisableWatchers:  true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	// Prime the 2-second negative probe cache while helper is still offline.
	if caps := eng.Capabilities(); caps.NTFSAccelerationAvailable {
		t.Fatalf("expected NTFS unavailable while helper offline")
	}

	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeDirectoryWalk,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(initial): %v", err)
	}
	if st := eng.IndexStatus(addRes.Source.SourceID).Statuses[0]; st.Mode != model.SourceModeDirectoryWalk {
		t.Fatalf("expected initial Mode=directory_walk, got %+v", st)
	}

	// Bring NTFS helper online WITHOUT waiting for the 2s probe cache TTL, then switch mode via UpdateSource!
	helperOnline.Store(true)
	targetMode := model.SourceModeNTFSAccelerated
	updRes, err := eng.UpdateSource(protocol.SourcesUpdateParams{
		SourceID: addRes.Source.SourceID,
		Mode:     &targetMode,
	})
	if err != nil {
		t.Fatalf("UpdateSource(ntfs_accelerated): %v", err)
	}
	if updRes.Status.Mode != model.SourceModeNTFSAccelerated || updRes.Status.FallbackReason != "" {
		t.Fatalf("expected immediate live switch to ntfs_accelerated with empty FallbackReason, got %+v", updRes.Status)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(after switch): %v", err)
	}

	stAfter := eng.IndexStatus(addRes.Source.SourceID).Statuses[0]
	if stAfter.Mode != model.SourceModeNTFSAccelerated || stAfter.FallbackReason != "" || stAfter.State != model.SourceStateReady {
		t.Fatalf("expected Ready + ntfs_accelerated after switch, got %+v", stAfter)
	}

	ast, _ := query.Parse("mft_switched_record")
	batch := eng.Search(ctx, model.SearchRequest{RequestID: "s1", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(batch.Items) != 1 {
		t.Fatalf("expected MFT-enumerated record mft_switched_record.docx after switch, got %d items", len(batch.Items))
	}
}

// TestV013_NTFSHelperComingOnlineAutoUpgradesExistingSources verifies that when the NTFS helper
// launches AFTER deziromenud started (e.g., via UAC admin launch), polling IndexStatus /
// DiagnosticsSummary detects the helper live (throttled) and automatically upgrades existing
// auto/ntfs_accelerated sources from directory_walk fallback onto NTFS acceleration without restart.
func TestV013_NTFSHelperComingOnlineAutoUpgradesExistingSources(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows NTFS FSType/volume acceleration test")
	}

	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "seed.txt"), []byte("seed"), 0o600)
	autoUpgradedPath := filepath.Join(root, "auto_upgraded_mft_item.pdf")

	ln := newTestMemListener()
	defer ln.Close()

	backend := &fakeElevatedBackend{
		enumRecords: []ntfshelper.MetadataRecord{
			{
				FRN:             6001,
				NativePath:      autoUpgradedPath,
				Name:            "auto_upgraded_mft_item.pdf",
				SizeBytes:       4096,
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

	// Add source in Mode=Auto while helper is offline -> falls back to ordinary directory walk.
	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		Mode:       model.SourceModeAuto,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(initial): %v", err)
	}
	stBefore := eng.IndexStatus(addRes.Source.SourceID).Statuses[0]
	if stBefore.Mode != model.SourceModeDirectoryWalk || stBefore.FallbackReason == "" {
		t.Fatalf("expected initial directory_walk fallback while helper offline, got %+v", stBefore)
	}

	// Bring helper online (simulating user clicking UAC Admin Launch) and wait past probe TTL.
	helperOnline.Store(true)
	time.Sleep(60 * time.Millisecond)

	// Polling IndexStatus / DiagnosticsSummary must detect the live helper and auto-upgrade!
	diag := eng.DiagnosticsSummary(false)
	if diag.Capabilities.Engine == nil || diag.Capabilities.Engine.NTFSHelper == nil || !diag.Capabilities.Engine.NTFSHelper.Available {
		t.Fatalf("expected live DiagnosticsSummary to report NTFSHelper.Available=true, got %+v", diag.Capabilities.Engine)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(after auto-upgrade): %v", err)
	}

	stAfter := eng.IndexStatus(addRes.Source.SourceID).Statuses[0]
	if stAfter.Mode != model.SourceModeNTFSAccelerated || stAfter.FallbackReason != "" {
		t.Fatalf("expected existing auto source to auto-upgrade to ntfs_accelerated, got %+v", stAfter)
	}

	ast, _ := query.Parse("auto_upgraded_mft_item")
	batch := eng.Search(ctx, model.SearchRequest{RequestID: "s2", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(batch.Items) != 1 {
		t.Fatalf("expected MFT record auto_upgraded_mft_item.pdf after auto-upgrade, got %d items", len(batch.Items))
	}
}

// TestV013_ConfigureContentEndToEndAndToggleLifecycle verifies content.configure end-to-end:
//   - Toggling format groups while disabled does NOT permanently close the extractor pool.
//   - Enabling content indexing (both per-source and global SourceID=="") with IncludePaths,
//     FormatGroups, MaxPlainRawBytes, and MaxPlainTextBytes persists cleanly and extracts content.
//   - Narrowing FormatGroups prunes excluded formats cleanly without corrupting Counts.Scanned/Extracted.
//   - Disabling content immediately prunes live content search results and re-enabling works cleanly.
//   - Restarting Engine preserves all configured content settings.
func TestV013_ConfigureContentEndToEndAndToggleLifecycle(t *testing.T) {
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	indexDir := filepath.Join(base, "index")
	root := filepath.Join(base, "workspace")
	docsDir := filepath.Join(root, "docs")
	notesDir := filepath.Join(root, "notes")
	_ = os.MkdirAll(docsDir, 0o700)
	_ = os.MkdirAll(notesDir, 0o700)

	_ = os.WriteFile(filepath.Join(docsDir, "guide.txt"), []byte("quantum_zebra_plain_token"), 0o600)
	_ = os.WriteFile(filepath.Join(docsDir, "page.html"), []byte("<html><body><p>quantum_omega_html_token</p></body></html>"), 0o600)
	_ = os.WriteFile(filepath.Join(notesDir, "outside.txt"), []byte("outside_root_secret_token"), 0o600)

	poolCfg := extractor.DefaultPoolConfig()
	poolCfg.AllowInProcessFallback = true

	eng, err := core.Open(core.Options{
		StateDir:        stateDir,
		IndexDir:        indexDir,
		Extractor:       core.NewExtractorPoolAdapterWithConfig(poolCfg),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer eng.Close()

	cpInit := model.DefaultContentPolicy()
	cpInit.Enabled = false
	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    root,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cpInit,
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	srcID := addRes.Source.SourceID
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(initial): %v", err)
	}
	scannedBefore := eng.IndexStatus(srcID).Statuses[0].Counts.Scanned
	indexedBefore := eng.IndexStatus(srcID).Statuses[0].Counts.Indexed
	if scannedBefore == 0 || indexedBefore == 0 {
		t.Fatalf("expected non-zero initial filename counts, got scanned=%d indexed=%d", scannedBefore, indexedBefore)
	}

	// Step 1: Change FormatGroups while content is still disabled (previously called extractor.Close()
	// and permanently bricked future extraction!).
	cpDisabledEdit := model.DefaultContentPolicy()
	cpDisabledEdit.Enabled = false
	cpDisabledEdit.FormatGroups = []string{"text"}
	if _, err := eng.ConfigureContent(protocol.ContentConfigureParams{
		SourceID:      srcID,
		ContentPolicy: &cpDisabledEdit,
	}); err != nil {
		t.Fatalf("ConfigureContent(disabled edit): %v", err)
	}

	// Step 2: Enable content indexing with global SourceID=="" + IncludePaths=[docsDir], text+html, custom limits.
	cpEnable := model.DefaultContentPolicy()
	cpEnable.Enabled = true
	cpEnable.IncludePaths = []string{docsDir}
	cpEnable.FormatGroups = []string{"text", "html"}
	cpEnable.MaxPlainRawBytes = 2 << 20
	cpEnable.MaxPlainTextBytes = 1 << 20
	cfgRes, err := eng.ConfigureContent(protocol.ContentConfigureParams{
		SourceID:      "",
		ContentPolicy: &cpEnable,
	})
	if err != nil {
		t.Fatalf("ConfigureContent(enable global): %v", err)
	}
	if cfgRes.Source == nil || !cfgRes.Source.ContentPolicy.Enabled {
		t.Fatalf("expected updated enabled source in ContentConfigureResult, got %+v", cfgRes)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(after enable): %v", err)
	}

	// Filename Counts.Scanned / Counts.Indexed MUST be preserved by content-only scan!
	stEnabled := eng.IndexStatus(srcID).Statuses[0]
	if stEnabled.Counts.Scanned != scannedBefore || stEnabled.Counts.Indexed != indexedBefore {
		t.Fatalf("content-only scan clobbered filename counts: before=(%d,%d) after=(%d,%d)",
			scannedBefore, indexedBefore, stEnabled.Counts.Scanned, stEnabled.Counts.Indexed)
	}
	if stEnabled.Counts.Extracted != 2 {
		t.Fatalf("expected 2 extracted docs (guide.txt + page.html), got %+v", stEnabled.Counts)
	}

	// Both txt and html inside docsDir are searchable; notesDir outside IncludePaths is NOT!
	astTxt, _ := query.Parse("quantum_zebra_plain_token")
	astHTML, _ := query.Parse("quantum_omega_html_token")
	astOut, _ := query.Parse("outside_root_secret_token")
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c1", Scope: model.ScopeContent, Query: astTxt, Limit: 10}); len(b.Items) != 1 {
		t.Fatalf("expected guide.txt match in ScopeContent, got %d", len(b.Items))
	}
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c2", Scope: model.ScopeContent, Query: astHTML, Limit: 10}); len(b.Items) != 1 {
		t.Fatalf("expected page.html match in ScopeContent, got %d", len(b.Items))
	}
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c3", Scope: model.ScopeContent, Query: astOut, Limit: 10}); len(b.Items) != 0 {
		t.Fatalf("expected notes/outside.txt excluded by IncludePaths, got %d", len(b.Items))
	}

	// Step 3: Narrow FormatGroups to ["text"] only -> html match disappears, txt stays, Extracted == 1!
	cpTextOnly := cpEnable
	cpTextOnly.FormatGroups = []string{"text"}
	if _, err := eng.ConfigureContent(protocol.ContentConfigureParams{
		SourceID:      srcID,
		ContentPolicy: &cpTextOnly,
	}); err != nil {
		t.Fatalf("ConfigureContent(text only): %v", err)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(text only): %v", err)
	}
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c4", Scope: model.ScopeContent, Query: astHTML, Limit: 10}); len(b.Items) != 0 {
		t.Fatalf("expected page.html content cleared after unchecking html format group, got %d", len(b.Items))
	}
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c5", Scope: model.ScopeContent, Query: astTxt, Limit: 10}); len(b.Items) != 1 {
		t.Fatalf("expected guide.txt still matched, got %d", len(b.Items))
	}
	if got := eng.IndexStatus(srcID).Statuses[0].Counts.Extracted; got != 1 {
		t.Fatalf("expected Counts.Extracted==1 after narrowing to text-only, got %d", got)
	}

	// Step 4: Disable content indexing -> live ScopeContent immediately returns 0 items!
	cpOff := cpTextOnly
	cpOff.Enabled = false
	if _, err := eng.ConfigureContent(protocol.ContentConfigureParams{
		SourceID:      srcID,
		ContentPolicy: &cpOff,
	}); err != nil {
		t.Fatalf("ConfigureContent(disable): %v", err)
	}
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c6", Scope: model.ScopeContent, Query: astTxt, Limit: 10}); len(b.Items) != 0 {
		t.Fatalf("expected 0 ScopeContent results immediately after disabling content indexing, got %d", len(b.Items))
	}
	if got := eng.IndexStatus(srcID).Statuses[0].Counts.Extracted; got != 0 {
		t.Fatalf("expected Counts.Extracted==0 after disabling content, got %d", got)
	}

	// Step 5: Re-enable content indexing -> extractor pool re-opens cleanly and extracts again!
	cpReEnable := cpTextOnly
	cpReEnable.Enabled = true
	if _, err := eng.ConfigureContent(protocol.ContentConfigureParams{
		SourceID:      srcID,
		ContentPolicy: &cpReEnable,
	}); err != nil {
		t.Fatalf("ConfigureContent(re-enable): %v", err)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle(re-enable): %v", err)
	}
	if b := eng.Search(ctx, model.SearchRequest{RequestID: "c7", Scope: model.ScopeContent, Query: astTxt, Limit: 10}); len(b.Items) != 1 {
		t.Fatalf("expected guide.txt re-extracted after off->on toggle, got %d", len(b.Items))
	}

	// Step 6: Restart engine and confirm ContentPolicy persisted cleanly.
	if err := eng.Close(); err != nil {
		t.Fatalf("eng.Close: %v", err)
	}
	eng2, err := core.Open(core.Options{
		StateDir:        stateDir,
		IndexDir:        indexDir,
		Extractor:       core.NewExtractorPoolAdapterWithConfig(poolCfg),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open(restart): %v", err)
	}
	defer eng2.Close()

	list := eng2.ListSources()
	if len(list.Sources) != 1 {
		t.Fatalf("expected 1 persisted source, got %d", len(list.Sources))
	}
	persisted := list.Sources[0].ContentPolicy
	if !persisted.Enabled || len(persisted.FormatGroups) != 1 || persisted.FormatGroups[0] != "text" ||
		persisted.MaxPlainRawBytes != 2<<20 || persisted.MaxPlainTextBytes != 1<<20 || len(persisted.IncludePaths) != 1 {
		t.Fatalf("persisted ContentPolicy mismatch: %+v", persisted)
	}
}
