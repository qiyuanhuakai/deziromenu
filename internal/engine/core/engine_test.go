package core

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/internal/searchcheck"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func openTestEngine(t *testing.T) (*Engine, string, string) {
	t.Helper()
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	indexDir := filepath.Join(base, "index")
	eng, err := Open(Options{
		StateDir:       stateDir,
		IndexDir:       indexDir,
		OwnerMode:      model.OwnerModeDaemon,
		DebounceWindow: 40 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("Open engine: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng, stateDir, indexDir
}

func TestTrigramIndexAndMappedView(t *testing.T) {
	b := NewTrigramBuilder()
	b.Add(1, FoldMatchKey("annual_report_2026.pdf"))
	b.Add(2, FoldMatchKey("quarterly_report_2026.docx"))
	b.Add(5, FoldMatchKey("年度报告2026.pdf"))
	ti := b.Build()

	ids, used := ti.Query(FoldMatchKey("report"))
	if !used || len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
		t.Fatalf("unexpected trigram query results: ids=%v used=%v", ids, used)
	}

	raw := ti.Serialize()
	view, err := OpenMappedTrigramView(raw)
	if err != nil {
		t.Fatalf("OpenMappedTrigramView: %v", err)
	}
	ids2, used2 := view.Query(FoldMatchKey("报告"))
	if !used2 || len(ids2) != 1 || ids2[0] != 5 {
		t.Fatalf("unexpected CJK mapped trigram results: ids=%v used=%v", ids2, used2)
	}
}

func TestCleanupOwnTempFilesPreservesUnknownFiles(t *testing.T) {
	dir := t.TempDir()
	ownTmp := filepath.Join(dir, TempFilePrefix+"shard-123.tmp")
	foreign := filepath.Join(dir, "user-keep.txt")
	if err := os.WriteFile(ownTmp, []byte("partial"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreign, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	removed, err := CleanupOwnTempFiles(dir)
	if err != nil || removed != 1 {
		t.Fatalf("expected removed=1 err=nil, got removed=%d err=%v", removed, err)
	}
	if _, err := os.Stat(ownTmp); !os.IsNotExist(err) {
		t.Fatalf("own temp file should have been removed")
	}
	if _, err := os.Stat(foreign); err != nil {
		t.Fatalf("foreign file must NOT be removed: %v", err)
	}
}

func TestFilenameSearchFiltersBeforeTopKAndCursorLifecycle(t *testing.T) {
	eng, _, _ := openTestEngine(t)
	root := t.TempDir()

	// Create 30 .txt files and 5 .pdf files + 1 folder so top-K filtering before limit is exercised.
	sub := filepath.Join(root, "docs")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		p := filepath.Join(root, "report_"+string(rune('a'+i%26))+string(rune('0'+i/26))+".txt")
		if err := os.WriteFile(p, []byte("hello"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 5; i++ {
		p := filepath.Join(sub, "report_"+string(rune('1'+i))+".pdf")
		if err := os.WriteFile(p, make([]byte, 2048), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	_, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

	// Filter ext:pdf with limit=2: must find PDFs even though 30 .txt files also match "report" (AC-QRY-01).
	ast, err := query.Parse("report ext:pdf size:>1KiB")
	if err != nil {
		t.Fatalf("query.Parse: %v", err)
	}
	page1 := eng.Search(ctx, model.SearchRequest{
		RequestID: "r1",
		Scope:     model.ScopeFiles,
		Query:     ast,
		Sort:      model.SortNameAsc,
		Limit:     2,
	})
	if page1.Error != nil || len(page1.Items) != 2 || page1.NextCursor == "" {
		t.Fatalf("unexpected page1: len=%d cursor=%q err=%v", len(page1.Items), page1.NextCursor, page1.Error)
	}
	// Cursor MUST NOT pin snapshot readers after Search returns (AC-QRY-08).
	curR, oldR := eng.ActiveSnapshotReaders()
	if curR != 0 || oldR != 0 {
		t.Fatalf("cursor must not pin snapshot readers, got cur=%d old=%d", curR, oldR)
	}

	// Page 2 with valid cursor must return next 2 distinct PDFs.
	page2 := eng.Search(ctx, model.SearchRequest{
		RequestID: "r2",
		Scope:     model.ScopeFiles,
		Query:     ast,
		Sort:      model.SortNameAsc,
		Limit:     2,
		Cursor:    page1.NextCursor,
	})
	if page2.Error != nil || len(page2.Items) != 2 {
		t.Fatalf("unexpected page2: len=%d err=%v", len(page2.Items), page2.Error)
	}
	if page2.Items[0].ResultID == page1.Items[0].ResultID || page2.Items[0].ResultID == page1.Items[1].ResultID {
		t.Fatalf("duplicate item across pages")
	}

	// Changing sort order with old cursor MUST return CURSOR_EXPIRED (AC-QRY-05).
	badSort := eng.Search(ctx, model.SearchRequest{
		RequestID: "r3",
		Scope:     model.ScopeFiles,
		Query:     ast,
		Sort:      model.SortNameDesc,
		Limit:     2,
		Cursor:    page1.NextCursor,
	})
	if badSort.Error == nil || badSort.Error.Code != model.ErrCursorExpired {
		t.Fatalf("expected CURSOR_EXPIRED on sort change, got %+v", badSort.Error)
	}

	// Size filter MUST NOT match folders as 0-byte files (QRY-002).
	astSize, _ := query.Parse("docs size:0..100")
	sizeBatch := eng.Search(ctx, model.SearchRequest{
		RequestID: "r4",
		Scope:     model.ScopeFiles,
		Query:     astSize,
		Limit:     10,
	})
	if len(sizeBatch.Items) != 0 {
		t.Fatalf("folder must not match size filter as 0-byte file: got %+v", sizeBatch.Items)
	}
}

func TestOverlappingSourcesMembershipAndChildReInclude(t *testing.T) {
	eng, _, _ := openTestEngine(t)
	parent := t.TempDir()
	excludedSub := filepath.Join(parent, "secret_sub")
	if err := os.MkdirAll(excludedSub, 0o700); err != nil {
		t.Fatal(err)
	}
	fParent := filepath.Join(parent, "top.txt")
	fChild := filepath.Join(excludedSub, "inside.txt")
	_ = os.WriteFile(fParent, []byte("top"), 0o600)
	_ = os.WriteFile(fChild, []byte("inside"), 0o600)

	// Parent excludes secret_sub.
	resParent, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: parent,
		NamePolicy: model.NamePolicy{
			Enabled:      true,
			ExcludePaths: []string{excludedSub},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Explicit child source re-includes secret_sub (Spec IDX-001, AC-IDX-06).
	resChild, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: excludedSub,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}

	astInside, _ := query.Parse("inside")
	b1 := eng.Search(ctx, model.SearchRequest{RequestID: "s1", Scope: model.ScopeFiles, Query: astInside, Limit: 10})
	if len(b1.Items) != 1 {
		t.Fatalf("expected child source to re-include inside.txt (1 item), got %d", len(b1.Items))
	}
	origID := b1.Items[0].ResultID

	// Removing parent source MUST keep inside.txt with the exact same stable ResultID (AC-IDX-06)
	// and MUST NOT delete any user files on disk (AC-SEC-04).
	if _, err := eng.RemoveSource(resParent.Source.SourceID); err != nil {
		t.Fatal(err)
	}
	b2 := eng.Search(ctx, model.SearchRequest{RequestID: "s2", Scope: model.ScopeFiles, Query: astInside, Limit: 10})
	if len(b2.Items) != 1 || b2.Items[0].ResultID != origID {
		t.Fatalf("expected inside.txt to keep stable ResultID %q after parent removal, got %+v", origID, b2.Items)
	}
	if _, err := os.Stat(fParent); err != nil {
		t.Fatalf("RemoveSource must NEVER delete user files: %v", err)
	}
	_ = resChild
}

func TestContentSearchFreshnessMutationAndEpochFencing(t *testing.T) {
	eng, _, _ := openTestEngine(t)
	root := t.TempDir()
	includedDir := filepath.Join(root, "notes")
	outsideDir := filepath.Join(root, "outside_worktree")
	_ = os.MkdirAll(includedDir, 0o700)
	_ = os.MkdirAll(outsideDir, 0o700)

	noteFile := filepath.Join(includedDir, "plan.txt")
	outsideFile := filepath.Join(outsideDir, "leak.txt")
	origContent := "Line one\nDeziroMenu alpha token here\nLine three\n"
	_ = os.WriteFile(noteFile, []byte(origContent), 0o600)
	_ = os.WriteFile(outsideFile, []byte("DeziroMenu alpha token outside"), 0o600)

	// Unconfigured content search must return CONTENT_NOT_CONFIGURED (TXT-001).
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	astAlpha, _ := query.Parse("alpha")
	unconf := eng.Search(ctx, model.SearchRequest{RequestID: "c0", Scope: model.ScopeContent, Query: astAlpha, Limit: 10})
	if unconf.Error == nil || unconf.Error.Code != model.ErrContentNotConfigured {
		t.Fatalf("expected CONTENT_NOT_CONFIGURED, got %+v", unconf.Error)
	}

	// Add source with explicit content scope restricted ONLY to includedDir (AC-TXT-04).
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	cp.IncludePaths = []string{includedDir}
	addRes, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    root,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cp,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	// Allow content worker publish tick to commit generation.
	time.Sleep(300 * time.Millisecond)

	b := eng.Search(ctx, model.SearchRequest{RequestID: "c1", Scope: model.ScopeContent, Query: astAlpha, Limit: 10})
	if b.Error != nil || len(b.Items) != 1 || b.Items[0].DisplayName != "plan.txt" {
		t.Fatalf("expected exactly 1 hit in plan.txt (excluding outsideDir), got len=%d err=%v items=%+v", len(b.Items), b.Error, b.Items)
	}
	if len(b.Items[0].MatchInfo.Snippets) == 0 || b.Items[0].MatchInfo.Snippets[0].LineNumber == nil || *b.Items[0].MatchInfo.Snippets[0].LineNumber != 2 {
		t.Fatalf("expected verified line number 2 in snippet, got %+v", b.Items[0].MatchInfo.Snippets)
	}

	// AC-TXT-09: Same-size + preserved-mtime edit must be detected via content fingerprint and NEVER return stale hit!
	stBefore, _ := os.Stat(noteFile)
	mutatedContent := "Line one\nDeziroMenu omega token here\nLine three\n" // Exact same byte length!
	if len(mutatedContent) != len(origContent) {
		t.Fatalf("test setup error: length mismatch")
	}
	_ = os.WriteFile(noteFile, []byte(mutatedContent), 0o600)
	_ = os.Chtimes(noteFile, stBefore.ModTime(), stBefore.ModTime())

	staleCheck := eng.Search(ctx, model.SearchRequest{RequestID: "c2", Scope: model.ScopeContent, Query: astAlpha, Limit: 10})
	if len(staleCheck.Items) != 0 {
		t.Fatalf("same-size+preserved-mtime mutation must invalidate stale hit, got %+v", staleCheck.Items)
	}

	// AC-TXT-10: ClearContent increments content_epoch and keeps filename index intact.
	clr, err := eng.ClearContent(addRes.Source.SourceID)
	if err != nil || clr.ContentEpoch == 0 {
		t.Fatalf("ClearContent failed: res=%+v err=%v", clr, err)
	}
	astPlan, _ := query.Parse("plan")
	fnStillThere := eng.Search(ctx, model.SearchRequest{RequestID: "f1", Scope: model.ScopeFiles, Query: astPlan, Limit: 10})
	if len(fnStillThere.Items) != 1 {
		t.Fatalf("ClearContent must NOT delete filename index, got %d items", len(fnStillThere.Items))
	}
}

func TestShortCJKContentBudgetReturnsPartialWithoutCursor(t *testing.T) {
	base := t.TempDir()
	limits := model.DefaultResourceLimits()
	limits.MaxVerifyCandidates = 2 // Small budget to trigger partial deterministically (AC-TXT-07)
	eng, err := Open(Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
		Limits:          limits,
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer eng.Close()

	root := t.TempDir()
	for i := 0; i < 5; i++ {
		p := filepath.Join(root, "doc_"+string(rune('a'+i))+".txt")
		_ = os.WriteFile(p, []byte("中文报告内容测试"), 0o600)
	}
	cp := model.DefaultContentPolicy()
	cp.Enabled = true
	_, err = eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    root,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: cp,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = eng.WaitIdle(ctx)
	time.Sleep(300 * time.Millisecond)

	// Single CJK char triggers bounded fallback; hitting MaxVerifyCandidates=2 MUST return partial with empty NextCursor!
	astCJK, _ := query.Parse("报")
	batch := eng.Search(ctx, model.SearchRequest{RequestID: "cjk1", Scope: model.ScopeContent, Query: astCJK, Limit: 1})
	if batch.Completion != model.CompletionPartial || !batch.Coverage.BudgetExhausted {
		t.Fatalf("expected CompletionPartial with BudgetExhausted=true, got completion=%s cov=%+v", batch.Completion, batch.Coverage)
	}
	if batch.NextCursor != "" {
		t.Fatalf("partial batch MUST NOT emit ordinary NextCursor, got %q", batch.NextCursor)
	}
}

func TestOfflineDeepChangeReconciliationOnRestart(t *testing.T) {
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	indexDir := filepath.Join(base, "index")
	root := t.TempDir()
	deepDir := filepath.Join(root, "a", "b", "c")
	_ = os.MkdirAll(deepDir, 0o700)
	deepFile := filepath.Join(deepDir, "deep_before.txt")
	_ = os.WriteFile(deepFile, []byte("v1"), 0o600)

	eng1, err := Open(Options{StateDir: stateDir, IndexDir: indexDir, DisableWatchers: true})
	if err != nil {
		t.Fatal(err)
	}
	_, err = eng1.AddSource(protocol.SourcesAddParams{
		NativeRoot: root,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = eng1.WaitIdle(ctx)
	_ = eng1.Close()

	// Offline mutation deep inside tree while engine is stopped (AC-IDX-04).
	renamedFile := filepath.Join(deepDir, "deep_after_offline.txt")
	if err := os.Rename(deepFile, renamedFile); err != nil {
		t.Fatal(err)
	}

	// Restart engine; startup bounded metadata reconciliation MUST detect the deep rename!
	eng2, err := Open(Options{StateDir: stateDir, IndexDir: indexDir, DisableWatchers: true})
	if err != nil {
		t.Fatal(err)
	}
	defer eng2.Close()
	_ = eng2.WaitIdle(ctx)

	astNew, _ := query.Parse("deep_after_offline")
	bNew := eng2.Search(ctx, model.SearchRequest{RequestID: "rnew", Scope: model.ScopeFiles, Query: astNew, Limit: 10})
	if len(bNew.Items) != 1 {
		t.Fatalf("expected startup reconciliation to find deep_after_offline.txt, got %d items", len(bNew.Items))
	}
	astOld, _ := query.Parse("deep_before")
	bOld := eng2.Search(ctx, model.SearchRequest{RequestID: "rold", Scope: model.ScopeFiles, Query: astOld, Limit: 10})
	if len(bOld.Items) != 0 {
		t.Fatalf("expected old renamed file to be pruned, got %d items", len(bOld.Items))
	}
}

func TestEngineTrimMemoryClearsCachesAndPreservesDirtyEntries(t *testing.T) {
	base := t.TempDir()
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "alpha_report_2026.txt"), []byte("low memory trim verification"), 0o600)

	eng, err := Open(Options{
		StateDir:        filepath.Join(base, "state"),
		IndexDir:        filepath.Join(base, "index"),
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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

	// Populate filename query cache and snippet cache.
	ast, _ := query.Parse("alpha_report")
	b1 := eng.Search(ctx, model.SearchRequest{RequestID: "q1", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(b1.Items) != 1 {
		t.Fatalf("expected 1 search result before trim, got %d", len(b1.Items))
	}
	eng.snippetCache.Put("snip:1", []model.Snippet{{Text: "cached snippet"}}, 64)
	if eng.nameQueryCache.Len() == 0 && eng.snippetCache.Len() == 0 {
		t.Fatalf("expected non-empty caches prior to TrimMemory")
	}

	res, err := eng.TrimMemory(ctx)
	if err != nil {
		t.Fatalf("TrimMemory: %v", err)
	}
	if res.CachesCleared < 1 {
		t.Fatalf("expected CachesCleared >= 1, got %+v", res)
	}
	if !res.WorkingSetTrimmed {
		t.Fatalf("expected WorkingSetTrimmed == true, got %+v", res)
	}
	if res.Before.GoHeapBytes == 0 || res.After.GoHeapBytes == 0 {
		t.Fatalf("expected non-zero GoHeapBytes before/after, got %+v", res)
	}
	if eng.nameQueryCache.Len() != 0 || eng.snippetCache.Len() != 0 {
		t.Fatalf("expected caches cleared after TrimMemory, got name=%d snippet=%d", eng.nameQueryCache.Len(), eng.snippetCache.Len())
	}

	// Search must continue working cleanly after cache clear + GC + working-set trim.
	b2 := eng.Search(ctx, model.SearchRequest{RequestID: "q2", Scope: model.ScopeFiles, Query: ast, Limit: 10})
	if len(b2.Items) != 1 {
		t.Fatalf("expected 1 search result after trim, got %d", len(b2.Items))
	}

	// Ensure TrimMemory NEVER drops uncommitted dirty entries when entriesDirtySeq != publishedEntriesSeq.
	eng.mu.Lock()
	eng.entries = map[string]*IndexedEntry{"dirty-test-id": {Name: "dirty.txt"}}
	eng.entriesDirtySeq++
	eng.mu.Unlock()

	if _, err := eng.TrimMemory(ctx); err != nil {
		t.Fatalf("TrimMemory with dirty entries: %v", err)
	}
	eng.mu.Lock()
	_, stillPresent := eng.entries["dirty-test-id"]
	eng.entries = nil
	eng.publishedEntriesSeq = eng.entriesDirtySeq
	eng.mu.Unlock()
	if !stillPresent {
		t.Fatalf("TrimMemory dropped uncommitted dirty entries!")
	}
}

func TestRankAndFilterAcrossPages(t *testing.T) {
	e, _, _ := openTestEngine(t)
	root := t.TempDir()
	searchcheck.Seed(t, root)
	if _, err := e.AddSource(protocol.SourcesAddParams{NativeRoot: root, Mode: model.SourceModeDirectoryWalk, NamePolicy: model.NamePolicy{Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := e.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	searchcheck.Verify(t, root, e.Search)
}
