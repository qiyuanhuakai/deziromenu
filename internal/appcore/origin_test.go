package appcore

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func TestOriginOverrideAndReset(t *testing.T) {
	const id = "win:app"
	entries := []model.AppEntry{{AppID: id, DisplayName: "Viewer", Available: true, Origin: model.AppOriginWSL, SystemCategories: []string{"WSL", "Media"}, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "viewer"}}}}
	c := NewAppCatalog(persistence.AppsState{})
	c.MergeDiscovered(entries)
	if err := c.SetOrigin(id, model.AppOriginWindows); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		c = NewAppCatalog(c.ExportState())
		c.MergeDiscovered(entries)
		ent, ov, ok := c.Get(id)
		_, apps, _ := c.Views("")
		if !ok || ov.Origin != model.AppOriginWindows || ent.Origin != ov.Origin || !slices.Equal(ent.SystemCategories, []string{"Windows", "Media"}) || len(apps) != 1 || apps[0].Entry.Origin != ent.Origin || ent.LaunchTarget.SystemApp.PlatformID != "viewer" {
			t.Fatal(ent, ov, apps)
		}
	}
	if err := c.SetOrigin(id, model.AppOriginLinux); err == nil {
		t.Fatal("unsupported override")
	}
	if err := c.SetOrigin(id, ""); err != nil {
		t.Fatal(err)
	}
	ent, ov, _ := c.Get(id)
	if ov.Origin != "" || ent.Origin != model.AppOriginWSL || ent.SystemCategories[0] != "WSL" {
		t.Fatal(ent, ov)
	}
	desk := newMockDesktop()
	desk.apps = entries
	core := newTestCore(t, desk, nil)
	waitUntil(t, 2*time.Second, func() bool { return len(core.Snapshot().CatalogApps) == 1 })
	for _, a := range []Action{{Type: ActionOpenLaunchpad}, {Type: ActionLaunchpadSetOriginFilter, OriginFilter: model.AppOriginWSL}, {Type: ActionSetAppOrigin, AppID: id, AppOrigin: model.AppOriginWindows}} {
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	if vm := core.Snapshot(); vm.Launchpad.TotalApps != 0 || vm.CatalogApps[0].Entry.Origin != model.AppOriginWindows {
		t.Fatal("stale WSL filter")
	}
	if err := core.DispatchSync(Action{Type: ActionSetAppOrigin, AppID: id}); err != nil {
		t.Fatal(err)
	}
	if vm := core.Snapshot(); vm.Launchpad.TotalApps != 1 || vm.Launchpad.PageApps[0].Entry.Origin != model.AppOriginWSL {
		t.Fatal("stale WSL filter after reset")
	}
}

func TestLegacyShortcutKeepsManualIdentity(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows links only")
	}
	const id = "manual:old"
	const path = `C:\Links\App.LNK`
	old := model.AppEntry{AppID: id, DisplayName: "App", LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{Path: path, CWD: `C:\Links`}}}
	apps := NewAppCatalog(persistence.AppsState{ManualApps: []model.AppEntry{old}, Overrides: map[string]model.AppOverride{id: {Pinned: true, Origin: model.AppOriginWSL}}})
	e, o, ok := apps.Get(id)
	if !ok || e.AppID != id || e.LaunchTarget.Kind != model.LaunchTargetShortcut || e.LaunchTarget.Shortcut.Path != path || e.LaunchTarget.Validate() != nil || !o.Pinned || e.Origin != model.AppOriginWSL {
		t.Fatal(e, o)
	}
	if old.LaunchTarget.Kind != model.LaunchTargetExecutable {
		t.Fatal("modified caller")
	}
}
