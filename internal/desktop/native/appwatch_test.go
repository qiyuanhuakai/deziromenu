//go:build windows || linux

package native_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop/native"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

type countedDesktop struct {
	desktop.DesktopPort
	desktop.AppChangeSource
	reads atomic.Int32
}

func (d *countedDesktop) DiscoverApps(ctx context.Context) ([]model.AppEntry, error) {
	apps, err := d.DesktopPort.DiscoverApps(ctx)
	d.reads.Add(1)
	return apps, err
}

// Exercise the real notification API, platform discovery and core in one
// process, without installing anything into the user's actual menu.
func TestNativeAppsChangeWithoutRestart(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "applications")
	name, data := "Fixture.desktop", []byte("[Desktop Entry]\nType=Application\nName=Fixture\nExec=/bin/true\n")
	if runtime.GOOS == "windows" {
		t.Setenv("APPDATA", dir)
		t.Setenv("ProgramData", "")
		root = filepath.Join(dir, "Microsoft", "Windows", "Start Menu", "Programs")
		name, data = "Fixture.lnk", nil
	} else {
		t.Setenv("XDG_DATA_HOME", dir)
		t.Setenv("XDG_DATA_DIRS", filepath.Join(dir, "system"))
		t.Setenv("XDG_CONFIG_HOME", dir)
	}

	base := native.New(desktop.PortOptions{})
	d := &countedDesktop{DesktopPort: base, AppChangeSource: base.(desktop.AppChangeSource)}
	paths := persistence.Paths{StateDir: dir, ConfigFile: filepath.Join(dir, "config.toml"), AppsStateFile: filepath.Join(dir, "apps.json"), HistoryStateFile: filepath.Join(dir, "history.json")}
	c, err := appcore.New(appcore.CoreOptions{Desktop: d, Paths: paths, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(t.Context())
	defer c.Close()
	do := func(a appcore.Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	wait := func(check func(appcore.ViewModel) bool) {
		t.Helper()
		deadline := time.Now().Add(6 * time.Second)
		for !check(c.Snapshot()) {
			if time.Now().After(deadline) {
				v := c.Snapshot()
				t.Fatalf("reads=%d, launchpad=%d, apps=%d, hits=%d", d.reads.Load(), v.Launchpad.TotalApps, len(v.CatalogApps), len(v.AppResults))
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	do(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	wait(func(v appcore.ViewModel) bool { return d.reads.Load() == 1 && v.Launchpad.TotalApps == 0 })
	nested := filepath.Join(root, "Vendor")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(nested, name)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	wait(func(v appcore.ViewModel) bool {
		return len(v.Launchpad.PageApps) == 1 && v.Launchpad.PageApps[0].Entry.DisplayName == "Fixture"
	})
	do(appcore.Action{Type: appcore.ActionOpenSearch})
	do(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	do(appcore.Action{Type: appcore.ActionSetQuery, Query: "Fixture"})
	wait(func(v appcore.ViewModel) bool { return len(v.AppResults) == 1 })
	if err := os.Rename(path, path+".removed"); err != nil {
		t.Fatal(err)
	}
	wait(func(v appcore.ViewModel) bool { return len(v.AppResults) == 0 && len(v.CatalogApps) == 0 })
	if err := os.Rename(path+".removed", path); err != nil {
		t.Fatal(err)
	}
	wait(func(v appcore.ViewModel) bool { return len(v.AppResults) == 1 && v.Launchpad.TotalApps == 1 })
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	wait(func(v appcore.ViewModel) bool { return len(v.AppResults) == 0 && v.Launchpad.TotalApps == 0 })
}
