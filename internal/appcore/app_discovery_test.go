package appcore

import (
	"context"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

type changingDesktop struct {
	*mockDesktop
	changed                func()
	watches, reads, active atomic.Int32
	entered, release       chan struct{}
}

func (d *changingDesktop) WatchAppChanges(_ context.Context, changed func()) {
	d.changed = changed
	d.watches.Add(1)
}

func (d *changingDesktop) DiscoverApps(ctx context.Context) ([]model.AppEntry, error) {
	d.active.Add(1)
	defer d.active.Add(-1)
	apps, err := d.mockDesktop.DiscoverApps(ctx)
	if d.reads.Add(1) == 1 && d.entered != nil {
		close(d.entered)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-d.release:
		}
	}
	return apps, err
}

func (d *changingDesktop) setApps(names ...string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.apps = nil
	for _, name := range names {
		d.apps = append(d.apps, model.AppEntry{
			AppID: "app:" + name, DisplayName: name, Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: name}},
		})
	}
}

func startChangingCore(t *testing.T, d desktop.DesktopPort, hidden bool) *Core {
	t.Helper()
	dir := t.TempDir()
	paths := persistence.Paths{StateDir: dir, ConfigFile: filepath.Join(dir, "config.toml"), AppsStateFile: filepath.Join(dir, "apps.json"), HistoryStateFile: filepath.Join(dir, "history.json")}
	c, err := New(CoreOptions{Desktop: d, Paths: paths, StartHidden: hidden, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(t.Context())
	t.Cleanup(c.Close)
	return c
}

func TestAppChangeBurstAndHiddenRefresh(t *testing.T) {
	d := &changingDesktop{mockDesktop: newMockDesktop()}
	d.setApps("Initial")
	c := startChangingCore(t, d, true)
	do := func(action ActionType) {
		t.Helper()
		if err := c.DispatchSync(Action{Type: action}); err != nil {
			t.Fatal(err)
		}
	}
	apps := func(count int) {
		t.Helper()
		waitUntil(t, 3*time.Second, func() bool { return c.Snapshot().Launchpad.TotalApps == count })
	}
	if d.watches.Load() != 0 || d.reads.Load() != 0 {
		t.Fatal("login launch should be lazy")
	}
	do(ActionPanelShown)
	do(ActionOpenLaunchpad)
	apps(1)
	d.setApps("Initial", "New")
	for range 200 {
		d.changed()
	}
	apps(2)
	if d.reads.Load() != 2 {
		t.Fatalf("unexpected number of enumerations: %d", d.reads.Load())
	}

	// Hide before the pending debounce expires. No scans while dormant.
	d.setApps("New")
	d.changed()
	do(ActionPanelHidden)
	for range 20 {
		d.changed()
	}
	time.Sleep(appChangeDelay + 100*time.Millisecond)
	if d.reads.Load() != 2 {
		t.Fatal("enumerated in background")
	}
	do(ActionPanelShown)
	apps(1)
	do(ActionPanelHidden)
	d.setApps("New", "Installed")
	d.changed()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	res, err := c.HandleMenu(ctx, menuapi.Request{Method: "apps.search", Caller: command.CLI, Query: "Installed", Limit: 10})
	if err != nil || len(res.Apps) != 1 || res.Apps[0].Title != "Installed" {
		t.Fatalf("CLI saw stale catalog: %v %v", res.Apps, err)
	}
	do(ActionOpenLaunchpad)
	apps(2)
	if d.watches.Load() != 1 || d.reads.Load() != 4 {
		t.Fatalf("watches=%d reads=%d", d.watches.Load(), d.reads.Load())
	}
}

func TestAppChangeDuringDiscoveryIsNotLost(t *testing.T) {
	d := &changingDesktop{mockDesktop: newMockDesktop(), entered: make(chan struct{}), release: make(chan struct{})}
	d.setApps("First")
	c := startChangingCore(t, d, false)
	select {
	case <-d.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("no initial discovery")
	}
	d.setApps("Latest")
	d.changed()
	for range 5 {
		if err := c.DispatchSync(Action{Type: ActionRefreshApps}); err != nil {
			t.Fatal(err)
		}
	}
	if d.reads.Load() != 1 || d.active.Load() != 1 {
		t.Fatal("overlapping enumerations")
	}
	close(d.release)
	waitUntil(t, 3*time.Second, func() bool {
		v := c.Snapshot()
		return len(v.CatalogApps) == 1 && v.CatalogApps[0].Entry.DisplayName == "Latest"
	})
	if d.watches.Load() != 1 || d.reads.Load() != 2 {
		t.Fatalf("watches=%d reads=%d", d.watches.Load(), d.reads.Load())
	}
}

func TestHideDuringAppDiscoveryDefersAutomaticRescan(t *testing.T) {
	d := &changingDesktop{mockDesktop: newMockDesktop(), entered: make(chan struct{}), release: make(chan struct{})}
	d.setApps("Original")
	c := startChangingCore(t, d, false)
	select {
	case <-d.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("missing initial enumeration")
	}
	d.setApps("Changed")
	d.changed()
	// Let the automatic request mature while the initial read is still blocked.
	waitUntil(t, 3*time.Second, func() bool {
		var ready bool
		if err := c.withOwner(t.Context(), func() {
			ready = c.deferredDiscovery && c.appRefreshAfter == nil
		}); err != nil {
			t.Fatal(err)
		}
		return ready
	})
	if err := c.DispatchSync(Action{Type: ActionPanelHidden}); err != nil {
		t.Fatal(err)
	}
	close(d.release)
	waitUntil(t, 3*time.Second, func() bool {
		var done bool
		if err := c.withOwner(t.Context(), func() { done = c.catalogReady == nil }); err != nil {
			t.Fatal(err)
		}
		return done
	})
	if d.reads.Load() != 1 {
		t.Fatal("automatic rescan ran while hidden")
	}
	if err := c.DispatchSync(Action{Type: ActionPanelShown}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		v := c.Snapshot()
		return len(v.CatalogApps) == 1 && v.CatalogApps[0].Entry.DisplayName == "Changed"
	})
}

type interactiveDesktop struct {
	*changingDesktop
	attempts atomic.Int32
}

func (d *interactiveDesktop) LaunchAppInteractive(_ context.Context, entry model.AppEntry) error {
	d.attempts.Add(1)
	return model.NewError(model.ErrCancelled, "user declined")
}

func TestDeclinedInteractiveLaunchPreservesSelection(t *testing.T) {
	d := &interactiveDesktop{changingDesktop: &changingDesktop{mockDesktop: newMockDesktop()}}
	d.setApps("Fixture")
	c := startChangingCore(t, d, false)
	for _, a := range []Action{{Type: ActionOpenSearch}, {Type: ActionSetScope, Scope: model.ScopeApps}, {Type: ActionSetQuery, Query: "Fixture"}} {
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	waitUntil(t, 3*time.Second, func() bool { return len(c.Snapshot().AppResults) == 1 })
	before := c.Snapshot()
	if err := c.DispatchSync(Action{Type: ActionInvokeItem, ResultID: before.AppResults[0].ResultID, ItemAction: model.ActionLaunch}); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 3*time.Second, func() bool { return d.attempts.Load() == 1 && c.Snapshot().Revision >= before.Revision+2 })
	after := c.Snapshot()
	if before.ToastSeq != after.ToastSeq || before.RawQuery != after.RawQuery || before.SelectedResultID != after.SelectedResultID || before.PanelVisible != after.PanelVisible || len(after.RecentItems) != 0 {
		t.Fatal("declined launch changed panel state or history")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.launchedApps) > 0 {
		t.Fatal("declined prompt triggered another launch")
	}
}
