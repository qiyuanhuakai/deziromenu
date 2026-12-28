package appcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func transferItem(path string, folder bool) model.SearchItem {
	k := model.ItemKindFile
	if folder {
		k = model.ItemKindFolder
	}
	return model.SearchItem{ResultID: "id:" + path, Kind: k, DisplayName: filepath.Base(path), NativePath: path, TargetRef: model.TargetRef{Kind: k, FileRef: &model.FileRef{CurrentNativePath: path, IsDir: folder}}}
}
func TestTransferInvalidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "中文 # 100% &.txt")
	if err := os.WriteFile(path, []byte("small"), 0600); err != nil {
		t.Fatal(err)
	}
	file := transferItem(path, false)
	folder := transferItem(dir, true)
	id, err := platform.StatFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ref := file.TargetRef.FileRef
	ref.IdentityStable = id.IdentityStable
	ref.OpaqueObjectID = platform.ComputeOpaqueObjectID("", id, []byte(path), runtime.GOOS != "windows")
	app := file
	app.Kind = model.ItemKindApp
	offline := file
	offline.Offline = true
	v := PrepareTransfer(t.Context(), []model.SearchItem{file, folder, app, offline})
	if len(v.Paths) != 2 || v.Paths[0] != path || v.Paths[1] != dir || len(v.Skipped) != 2 {
		t.Fatal(v)
	}
	if err = os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if v = PrepareTransfer(t.Context(), []model.SearchItem{file, folder}); len(v.Paths) != 1 || v.Paths[0] != dir || len(v.Skipped) != 1 {
		t.Fatal(v)
	}
	if err = os.WriteFile(path, []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	if v = PrepareTransfer(t.Context(), []model.SearchItem{file}); id.IdentityStable && len(v.Paths) != 0 {
		t.Fatal("replaced identity")
	}
}
func TestSelectionBoundedAndStable(t *testing.T) {
	c := &Core{opts: CoreOptions{Now: time.Now}, stopCh: make(chan struct{}), eventCh: make(chan *internalEvent, 1)}
	defer func() {
		close(c.stopCh)
		if c.toastTimer != nil {
			c.toastTimer.Stop()
		}
	}()
	for i := 0; i < 205; i++ {
		c.vm.FlatResults = append(c.vm.FlatResults, model.SearchItem{Kind: model.ItemKindFile, ResultID: fmt.Sprint(i)})
	}
	if err := c.selectFilesLocked(Action{ResultID: "1"}); err != nil {
		t.Fatal(err)
	}
	_ = c.selectFilesLocked(Action{ResultID: "204", Range: true})
	if len(c.vm.SelectedFiles) != 200 || c.vm.SelectedFiles[0] != "1" {
		t.Fatal(len(c.vm.SelectedFiles))
	}
	c.vm.FlatResults = c.vm.FlatResults[100:]
	c.pruneSelectionLocked()
	if len(c.vm.SelectedFiles) != 101 || c.vm.SelectedFiles[0] != "100" {
		t.Fatal(c.vm.SelectedFiles)
	}
	_ = c.selectFilesLocked(Action{ResultID: "105"})
	if len(c.vm.SelectedFiles) != 100 {
		t.Fatal("control click")
	}
	if err := c.transferLocked(Action{ItemAction: model.ActionOpen}); err != nil || c.vm.Modal != ModalOpenFiles || len(c.pendingOpen) != 100 {
		t.Fatal("missing batch confirmation")
	}
	c.clearFileSelectionLocked()
	if c.pendingOpen != nil || c.transferLocked(Action{Type: ActionConfirmOpenFiles}) == nil {
		t.Fatal("stale confirmation")
	}
}
func TestDirectoryDispatch(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "work # 100%")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	e := newMockEngine()
	e.sources = []model.Source{{SourceID: "a", NativeRoot: root, NamePolicy: model.NamePolicy{Enabled: true}}}
	calls := make(chan protocol.SearchParams, 8)
	e.searchFn = func(ctx context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		calls <- p
		return &model.SearchBatch{QuerySequence: p.QuerySequence, Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, State: model.CoverageComplete}}, nil
	}
	c := newTestCore(t, newMockDesktop(), e)
	waitUntil(t, 2*time.Second, func() bool { return len(c.Snapshot().Sources) == 1 })
	set := func(path, state string) {
		t.Helper()
		if err := c.DispatchSync(Action{Type: ActionSearchDirectory, NativeRoot: path, Query: "report ext:pdf"}); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 2*time.Second, func() bool { return c.Snapshot().DirectoryState == state })
	}
	set(t.TempDir(), LocationOutside)
	set(filepath.Join(root, "gone"), LocationMissing)
	if len(calls) != 0 {
		t.Fatal("uncovered source searched")
	}
	set(dir, LocationReady)
	select {
	case p := <-calls:
		if p.RawQuery != "report ext:pdf" || p.Scope != model.ScopeFiles || len(p.Query.Filters.InPaths) != 1 || p.Query.Filters.InPaths[0] != dir || len(p.Query.Filters.Extensions) != 1 {
			t.Fatal(p)
		}
	case <-time.After(time.Second):
		t.Fatal("missing directory search")
	}
	if err := c.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeContent}); err != nil || c.Snapshot().DirectoryState != LocationOutside {
		t.Fatal("unconfigured content silently included", err)
	}
}
