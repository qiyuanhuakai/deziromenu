package appcore

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

type recentDesktop struct {
	*mockDesktop
	root string
	docs []desktop.RecentFile
}

func (d *recentDesktop) RecentFiles(context.Context, int) []desktop.RecentFile { return d.docs }
func (d *recentDesktop) DefaultSearchRoots(context.Context) []desktop.SuggestedRoot {
	return []desktop.SuggestedRoot{{NativePath: d.root, Recommended: true}}
}

func TestRecentFilesHomeAndPrivacy(t *testing.T) {
	for _, empty := range []bool{false, true} {
		root := t.TempDir()
		desk := &recentDesktop{mockDesktop: newMockDesktop(), root: root}
		file := filepath.Join(root, "test-recent.pdf")
		used := time.Now().Add(-time.Hour)
		desk.validFiles[file] = true
		if !empty {
			desk.docs = []desktop.RecentFile{{Path: file, Used: used}, {Path: file, Used: used}}
		}
		eng := newMockEngine()
		eng.sources[0].NativeRoot = root
		eng.searchFn = func(_ context.Context, p protocol.SearchParams) (*model.SearchBatch, error) {
			f := p.Query.Filters
			if p.Scope != model.ScopeFiles || p.Sort != model.SortModifiedDesc || len(f.InPaths) != 1 || f.InPaths[0] != root || p.Limit > 12 {
				t.Errorf("unexpected homepage request: %+v", p)
			}
			return &model.SearchBatch{Items: []model.SearchItem{{ResultID: "file:test", Kind: model.ItemKindFile, NativePath: file, ModTime: &used, DisplayName: filepath.Base(file)}}}, nil
		}
		paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		if err := paths.EnsureAllDirs(); err != nil {
			t.Fatal(err)
		}
		c, err := New(CoreOptions{Desktop: desk, Engine: eng, Paths: paths, DisableReconnectLoop: true})
		if err != nil {
			t.Fatal(err)
		}
		c.Start(context.Background())
		t.Cleanup(c.Close)
		c.DispatchSync(Action{Type: ActionOpenSearch})
		waitUntil(t, 3*time.Second, func() bool { return len(c.Snapshot().FlatResults) == 1 })
		vm := c.Snapshot()
		if !vm.IsEmptyInput || vm.FlatResults[0].NativePath != file || vm.ShowingModified != empty {
			t.Fatal("incorrect home result")
		}
		if !empty && eng.searchCalls.Load() != 0 {
			t.Fatal("unnecessary fallback search")
		}
		c.DispatchSync(Action{Type: ActionMoveSelection, MoveDelta: 1})
		if c.Snapshot().SelectedResultID != vm.FlatResults[0].ResultID {
			t.Fatal("recent files not keyboard accessible")
		}
		if !empty {
			if vm.FlatResults[0].LastUsedAt == nil || !vm.FlatResults[0].LastUsedAt.Equal(used) || vm.FlatResults[0].ModTime != nil {
				t.Fatal("open history lost its timestamp or confused it with a modification")
			}
			for _, act := range []model.ActionKind{model.ActionReveal, model.ActionCopyPath} {
				if err := c.DispatchSync(Action{Type: ActionExecuteSelected, ItemAction: act}); err != nil {
					t.Fatal(err)
				}
			}
			waitUntil(t, 2*time.Second, func() bool {
				desk.mu.Lock()
				defer desk.mu.Unlock()
				return len(desk.openedPaths) == 0 && len(desk.revealedPaths) == 1 && desk.revealedPaths[0] == file && len(desk.copiedTexts) == 1 && desk.copiedTexts[0] == file
			})
			c.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeApps})
			c.DispatchSync(Action{Type: ActionSetQuery, Query: "temporary"})
			c.DispatchSync(Action{Type: ActionSetQuery, Query: ""})
			c.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeAll})
			if snap := c.Snapshot(); !snap.IsEmptyInput || len(snap.FlatResults) != 1 || snap.SelectedResultID != "" {
				t.Fatal("clearing search did not restore the home list")
			}
		}
		c.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeApps})
		if len(c.Snapshot().FlatResults) > 0 {
			t.Fatal("file visible in apps tab")
		}
		c.DispatchSync(Action{Type: ActionSetScope, Scope: model.ScopeFiles})
		c.DispatchSync(Action{Type: ActionSetIncognito, Enabled: true})
		if len(c.Snapshot().FlatResults) > 0 {
			t.Fatal("incognito did not hide recent files")
		}
		c.DispatchSync(Action{Type: ActionSetIncognito, Enabled: false})
		c.DispatchSync(Action{Type: ActionClearHistory})
		c.DispatchSync(Action{Type: ActionPanelHidden})
		c.DispatchSync(Action{Type: ActionPanelShown})
		time.Sleep(100 * time.Millisecond)
		if len(c.Snapshot().FlatResults) > 0 {
			t.Fatal("old results repopulated cleared history")
		}
		if raw, err := os.ReadFile(paths.HistoryStateFile); err != nil || len(raw) == 0 {
			t.Fatalf("history not persisted after clear: %v", err)
		}
		c.Close()
	}
}
func TestStopPrivilegedServiceOptIn(t *testing.T) {
	c := newTestCore(t, newMockDesktop(), nil)
	if c.Snapshot().Config.Indexing.StopPrivilegedServiceOnExit {
		t.Fatal("must keep elevated session by default")
	}
	for _, enabled := range []bool{true, false} {
		if err := c.DispatchSync(Action{Type: ActionSetStopPrivilegedServiceOnExit, Enabled: enabled}); err != nil {
			t.Fatal(err)
		}
		cfg, err := persistence.LoadConfig(c.opts.Paths.ConfigFile)
		if err != nil || cfg.Indexing.StopPrivilegedServiceOnExit != enabled {
			t.Errorf("stop-on-exit=%v not saved: %v", enabled, err)
		}
	}
}

func TestSettingsKeepContentFoldersAndEncoding(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "docs")
	e := newMockEngine()
	cp := model.DefaultContentPolicy()
	cp.ExplicitEncoding = "gb18030"
	cp.ExcludePaths = []string{filepath.Join(dir, "private")}
	e.sources = []model.Source{
		{SourceID: "src-1", NamePolicy: model.NamePolicy{Enabled: true}, NativeRoot: root, ContentPolicy: cp},
		{SourceID: "src-2", NamePolicy: model.NamePolicy{Enabled: true}, NativeRoot: t.TempDir()},
	}
	c := newTestCore(t, newMockDesktop(), e)
	waitUntil(t, 2*time.Second, func() bool { return len(c.Snapshot().Sources) == 2 })
	pick := model.DefaultContentPolicy()
	pick.Enabled = true
	if err := c.DispatchSync(Action{Type: ActionConfigureContent, NativeRoot: dir, ContentPolicy: &pick}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.sources[0].ContentPolicy.Enabled })
	for _, on := range []bool{false, true} {
		policy := model.ContentPolicy{Enabled: on, FormatGroups: []string{"text"}}
		if err := c.DispatchSync(Action{Type: ActionConfigureContent, SelectedContentOnly: true, ContentPolicy: &policy}); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 2*time.Second, func() bool { e.mu.Lock(); defer e.mu.Unlock(); return e.sources[0].ContentPolicy.Enabled == on })
		e.mu.Lock()
		got := e.sources[0].ContentPolicy
		other := e.sources[1].ContentPolicy
		e.mu.Unlock()
		if other.Enabled || len(other.IncludePaths) != 0 || len(got.IncludePaths) != 1 || got.IncludePaths[0] != dir || got.ExplicitEncoding != cp.ExplicitEncoding || len(got.ExcludePaths) != 1 || got.ExcludePaths[0] != cp.ExcludePaths[0] || len(got.FormatGroups) != 1 || got.FormatGroups[0] != "text" {
			t.Fatalf("wrong content scopes %+v %+v", got, other)
		}
	}
}

type loginDesktop struct {
	*mockDesktop
	discovered chan struct{}
}

func (d *loginDesktop) DiscoverApps(ctx context.Context) ([]model.AppEntry, error) {
	select {
	case d.discovered <- struct{}{}:
	default:
	}
	return d.mockDesktop.DiscoverApps(ctx)
}

func TestHiddenStartupIdleAndDeferredDiscovery(t *testing.T) {
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := paths.EnsureAllDirs(); err != nil {
		t.Fatal(err)
	}
	desk := &loginDesktop{newMockDesktop(), make(chan struct{}, 1)}
	idle := make(chan struct{}, 1)
	c, err := New(CoreOptions{
		Paths: paths, Desktop: desk, StartHidden: true, DisableReconnectLoop: true,
		OnPanelIdle: func(context.Context, bool) { idle <- struct{}{} },
	})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(context.Background())
	t.Cleanup(c.Close)
	select {
	case <-idle:
	case <-desk.discovered:
		t.Fatal("login launch enumerated apps before first summon")
	case <-time.After(6 * time.Second):
		t.Fatal("login launch never released idle memory")
	}
	if c.Snapshot().PanelVisible || len(desk.discovered) != 0 {
		t.Fatal("hidden login launch initialized a visible panel")
	}
	if err := c.DispatchSync(Action{Type: ActionPanelShown}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-desk.discovered:
	case <-time.After(2 * time.Second):
		t.Fatal("first summon did not start app discovery")
	}
}
