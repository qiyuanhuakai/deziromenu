package appcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

func awaitFolder(t *testing.T, c *Core) *FolderSheet {
	t.Helper()
	waitUntil(t, 2*time.Second, func() bool { f := c.Snapshot().FolderSheet; return f != nil && !f.Busy })
	return c.Snapshot().FolderSheet
}

func TestBrowseExplicitNonrecursiveAndStale(t *testing.T) {
	path := t.TempDir()
	sub := filepath.Join(path, "000")
	if os.Mkdir(sub, 0700) != nil || os.WriteFile(filepath.Join(sub, "secret"), []byte("ignored"), 0600) != nil {
		t.Fatal("fixture")
	}
	for i := range 62 {
		if err := os.WriteFile(filepath.Join(path, fmt.Sprintf("report%d.txt", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	e := newMockEngine()
	e.sources = []model.Source{{SourceID: "indexed", NativeRoot: t.TempDir(), NamePolicy: model.NamePolicy{Enabled: true}}}
	desk := newMockDesktop()
	c := newTestCore(t, desk, e)
	waitUntil(t, 2*time.Second, func() bool { return len(c.Snapshot().Sources) == 1 })
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionSearchDirectory, NativeRoot: path, Query: "unrelated"})
	waitUntil(t, 2*time.Second, func() bool { return c.Snapshot().DirectoryState == LocationOutside })
	if c.Snapshot().FolderSheet != nil {
		t.Fatal("implicit browsing")
	}
	do(Action{Type: ActionFolderTools, FolderOp: "browse", NativeRoot: path})
	s := awaitFolder(t, c)
	if s.Failed || !s.Truncated || len(s.Entries) > 50 || len(s.Entries) == 0 {
		t.Fatalf("failed or unbounded listing: %d", len(s.Entries))
	}
	if c.DispatchSync(Action{Type: ActionFolderTools, FolderOp: "open", NativeRoot: filepath.Join(sub, "secret"), FolderFrom: s}) == nil {
		t.Fatal("not a listed item")
	}
	var file string
	for _, it := range s.Entries {
		if it.Name == "secret" || filepath.Dir(it.Path) != path {
			t.Fatal("recursive")
		}
		if !it.Directory {
			file = it.Path
		}
	}
	if err := os.Rename(file, file+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("different"), 0600); err != nil {
		t.Fatal(err)
	}
	do(Action{Type: ActionFolderTools, FolderOp: "open", NativeRoot: file, FolderFrom: s})
	if !awaitFolder(t, c).Failed {
		t.Fatal("changed object accepted")
	}
	do(Action{Type: ActionPanelHidden})
	if c.Snapshot().FolderSheet != nil || len(c.Snapshot().Sources) != 1 {
		t.Fatal("retained browsing state or added an index")
	}
	desk.mu.Lock()
	defer desk.mu.Unlock()
	if len(desk.openedPaths) != 0 {
		t.Fatal("replacement opened")
	}
}

// Small DLG-01 compatibility probe: no system-dialog control is assumed.
// Both explicit fallbacks only receive the validated directory, never
// a filename, filter, keystroke or implicit open/save confirmation.
func TestJumpFallbackFileAndDirectory(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "工作 # & 100%")
	path := filepath.Join(dir, "report.txt")
	if os.Mkdir(dir, 0700) != nil || os.WriteFile(path, []byte("a"), 0600) != nil {
		t.Fatal("fixture")
	}
	items := []model.SearchItem{transferItem(path, false), transferItem(dir, true)}
	e := newMockEngine()
	e.searchFn = func(ctx context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
		return &model.SearchBatch{QuerySequence: p.QuerySequence, Items: items, Completion: model.CompletionComplete, Coverage: model.Coverage{Complete: true, State: model.CoverageComplete}}, nil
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
	do(Action{Type: ActionSetQuery, Query: "test"})
	waitUntil(t, 2*time.Second, func() bool { return len(c.Snapshot().FlatResults) == 2 })
	for i, it := range items {
		do(Action{Type: ActionFolderTools, FolderOp: "jump", ResultID: it.ResultID})
		s := awaitFolder(t, c)
		if s.Failed || !s.Jump || s.Path != dir || len(s.Entries) != 0 {
			t.Fatalf("untrusted folder %+v", s)
		}
		if c.DispatchSync(Action{Type: ActionFolderTools, FolderOp: "open", FolderFrom: s, NativeRoot: path}) == nil {
			t.Fatal("jump allowed opening selected document")
		}
		desk.mu.Lock()
		unexpected := len(desk.openedPaths) > 0 || len(desk.copiedTexts) != i
		desk.mu.Unlock()
		if unexpected {
			t.Fatal("implicit side effect")
		}
		do(Action{Type: ActionFolderTools, FolderOp: []string{"copy", "open"}[i], FolderFrom: s, NativeRoot: dir})
		waitUntil(t, 2*time.Second, func() bool { return c.Snapshot().FolderSheet == nil })
	}
	desk.mu.Lock()
	defer desk.mu.Unlock()
	if len(desk.copiedTexts) != 1 || desk.copiedTexts[0] != dir || len(desk.openedPaths) != 1 || desk.openedPaths[0] != dir {
		t.Fatal("wrong folder")
	}
}
