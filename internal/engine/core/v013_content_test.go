package core_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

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
