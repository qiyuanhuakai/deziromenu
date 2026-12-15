package appcore

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func TestLibraryFavoriteAndRelocation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "我的报告.txt")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	e := newMockEngine()
	item := transferItem(path, false)
	e.searchFn = func(ctx context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		return &model.SearchBatch{QuerySequence: p.QuerySequence, Items: []model.SearchItem{item}, Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, State: model.CoverageComplete}}, nil
	}
	desk := newMockDesktop()
	c := newTestCore(t, desk, e)
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionOpenSearch})
	do(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	do(Action{Type: ActionSetQuery, Query: "报告"})
	waitUntil(t, 2*time.Second, func() bool { return len(c.Snapshot().FlatResults) == 1 })
	do(Action{Type: ActionLibrary, LibraryOp: "favorite", ResultID: item.ResultID})
	draft := c.Snapshot().LibrarySheet.Entry
	draft.Aliases = []string{"baogao"}
	draft.Pinned = true
	do(Action{Type: ActionLibrary, LibraryOp: "save", Entry: draft})
	waitUntil(t, time.Second, func() bool { return len(c.Snapshot().Library.Entries) == 1 })
	saved := c.Snapshot().Library.Entries[0]
	if !saved.Pinned || saved.Target != path || saved.Identity == "" {
		t.Fatal(saved)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	do(Action{Type: ActionLibrary, LibraryOp: "run", Entry: saved})
	waitUntil(t, time.Second, func() bool { s := c.Snapshot().LibrarySheet; return s != nil && s.Error == "lib.relocate" })
	do(Action{Type: ActionLibrary, LibraryOp: "save", Entry: saved, NativeRoot: path + ".old"})
	waitUntil(t, time.Second, func() bool { return c.Snapshot().Library.Entries[0].Target == path+".old" })
	next := c.Snapshot().Library.Entries[0]
	if next.ID != saved.ID || next.Revision == saved.Revision {
		t.Fatal(next)
	}
	do(Action{Type: ActionLibrary, LibraryOp: "run", Entry: next})
	waitUntil(t, time.Second, func() bool { return !c.Snapshot().CommandBusy })
	desk.mu.Lock()
	defer desk.mu.Unlock()
	if len(desk.openedPaths) != 1 || desk.openedPaths[0] != path+".old" {
		t.Fatal(desk.openedPaths)
	}
}
func TestSavedSearchScopeAndOptions(t *testing.T) {
	eng := newMockEngine()
	eng.sources = []model.Source{{SourceID: "first", NativeRoot: t.TempDir(), NamePolicy: model.NamePolicy{Enabled: true}}}
	c := newTestCore(t, newMockDesktop(), eng)
	waitUntil(t, time.Second, func() bool { return len(c.Snapshot().Sources) > 0 })
	dispatch := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	dispatch(Action{Type: ActionOpenSearch})
	dispatch(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
	dispatch(Action{Type: ActionSetQuery, Query: "readme ext:md"})
	dispatch(Action{Type: ActionSetFilterChips, FilterChips: model.QueryFilters{Modified: []model.TimeRangeFilter{{RawExpr: "7d"}}}})
	dispatch(Action{Type: ActionSetSort, Sort: model.SortNameAsc})
	dispatch(Action{Type: ActionLibrary, LibraryOp: "save_query"})
	draft := c.Snapshot().LibrarySheet.Entry
	dispatch(Action{Type: ActionLibrary, LibraryOp: "save", Entry: draft})
	waitUntil(t, time.Second, func() bool { return len(c.Snapshot().Library.Entries) == 1 })
	entry := c.Snapshot().Library.Entries[0]
	dispatch(Action{Type: ActionCloseModal})
	dispatch(Action{Type: ActionSetQuery, Query: "other"})
	dispatch(Action{Type: ActionLibrary, LibraryOp: "run", Entry: entry})
	snap := c.Snapshot()
	if snap.RawQuery != "readme ext:md" || snap.Scope != model.ScopeFiles || snap.Sort != model.SortNameAsc || snap.ParsedQuery.Filters.Modified[0].After == nil {
		t.Fatal(snap.ParsedQuery)
	}
	local := &Core{vm: snap, opts: CoreOptions{Now: time.Now}}
	local.vm.Sources = nil
	if err := local.restorePresetLocked(library.Entry{Preset: entry.Preset}); err == nil {
		t.Fatal("scope widened")
	}
}
func TestRapidPreviewCancellationAndClose(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "deziromenu-worker")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if b, err := exec.Command("go", "build", "-tags", "moeluanojit", "-o", exe, "../../cmd/deziromenu-worker").CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	dir := t.TempDir()
	var items []model.SearchItem
	for i := range 9 {
		path := filepath.Join(dir, fmt.Sprintf("%d.txt", i))
		if err := os.WriteFile(path, []byte(fmt.Sprintf("row%d", i)), 0600); err != nil {
			t.Fatal(err)
		}
		items = append(items, transferItem(path, false))
	}
	e := newMockEngine()
	e.searchFn = func(ctx context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		return &model.SearchBatch{QuerySequence: p.QuerySequence, Items: items, Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, State: model.CoverageComplete}}, nil
	}
	c := newTestCore(t, newMockDesktop(), e)
	c.workers.Path = exe
	for _, a := range []Action{{Type: ActionOpenSearch}, {Type: ActionSetScope, Scope: model.ScopeFiles}, {Type: ActionSetQuery, Query: "txt"}} {
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, time.Second, func() bool { return len(c.Snapshot().FlatResults) == len(items) })
	if c.Snapshot().Preview != nil || c.workers.Stats().PreviewPID != 0 {
		t.Fatal("implicit preview")
	}
	if err := c.DispatchSync(Action{Type: ActionPreview, Enabled: true, ResultID: items[0].ResultID}); err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		_ = c.DispatchSync(Action{Type: ActionSelectResult, ResultID: it.ResultID})
	}
	waitUntil(t, 5*time.Second, func() bool { s := c.Snapshot().Preview; return s != nil && s.Data != nil && s.Data.Text == "row8" })
	_ = c.DispatchSync(Action{Type: ActionPanelHidden})
	if c.Snapshot().Preview != nil || c.workers.Stats().PreviewPID != 0 {
		t.Fatal("stale preview")
	}
}

func TestBookmarksRequireLivePreview(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "网站.html")
	if err := os.WriteFile(path, []byte(`<DL><DT><A HREF="https://example.org/?token=secret">Site</A><DT><A HREF="javascript:alert()">Ignore</A></DL>`), 0600); err != nil {
		t.Fatal(err)
	}
	c := newTestCore(t, newMockDesktop(), newMockEngine())
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionOpenSearch})
	review := func() *LibrarySheet {
		t.Helper()
		do(Action{Type: ActionLibrary, LibraryOp: "list"})
		do(Action{Type: ActionLibrary, LibraryOp: "review_bookmarks", LibraryFrom: c.Snapshot().LibrarySheet, ImportPath: path})
		waitUntil(t, 2*time.Second, func() bool { return !c.Snapshot().LibraryBusy })
		s := c.Snapshot().LibrarySheet
		if s == nil || s.Page != "bookmarks" || s.Bookmarks == nil || s.Bookmarks.Added != 1 || s.Bookmarks.Rejected != 1 || len(c.Snapshot().Library.Entries) != 0 {
			t.Fatalf("review %+v", s)
		}
		return s
	}
	stale := review()
	valid := review()
	if c.DispatchSync(Action{Type: ActionLibrary, LibraryOp: "import_bookmarks", LibraryFrom: stale}) == nil {
		t.Fatal("stale confirmation accepted")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	do(Action{Type: ActionLibrary, LibraryOp: "import_bookmarks", LibraryFrom: valid})
	waitUntil(t, 2*time.Second, func() bool { return !c.Snapshot().LibraryBusy })
	s := c.Snapshot()
	if len(s.Library.Entries) != 1 || !s.Library.Entries[0].Private() || s.LibrarySheet.Page != "list" {
		t.Fatal("did not publish reviewed private entry")
	}
}

func TestPreviewTracksRevisionAndRejectsReplacedObject(t *testing.T) {
	item := transferItem(filepath.Join(t.TempDir(), "preview.txt"), false)
	item.TargetRef.FileRef.OpaqueObjectID = "object-A"
	c := &Core{loopCtx: t.Context(), vm: ViewModel{ActiveView: ViewLauncher, Surface: model.SurfaceSearch, Preview: &PreviewPanel{}, SelectedResultID: item.ResultID, FlatResults: []model.SearchItem{item}}}
	defer c.cancelPreviewLocked()
	c.syncPreviewLocked()
	before := c.preview.seq
	c.preview.timer.Stop()
	c.syncPreviewLocked()
	if c.preview.seq != before {
		t.Fatal("unchanged metadata restarted preview")
	}
	item.TargetRef.FileRef.FileVersion.ModTimeUnixNano = 99
	c.syncPreviewLocked()
	c.preview.timer.Stop()
	if c.preview.seq == before || c.finishPreviewLocked(internalEvent{previewSeq: before}) {
		t.Fatal("previous revision accepted")
	}
	c.vm.FlatResults[0].Offline = true
	c.syncPreviewLocked()
	if c.vm.Preview == nil || c.vm.Preview.Error == "" || c.preview.timer != nil {
		t.Fatal("retained offline contents")
	}
	c.vm.FlatResults[0].Offline = false
	item.TargetRef.FileRef.OpaqueObjectID = "object-B"
	c.syncPreviewLocked()
	if c.vm.Preview != nil || c.preview.timer != nil {
		t.Fatal("opened new object without explicit selection")
	}
}
