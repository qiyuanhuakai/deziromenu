package mygoui

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func organizeFixture(t *testing.T) (*appcore.Core, *LauncherUI, *ui.Tester) {
	t.Helper()
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	waitForText(t, tt, "Visual Studio Code")
	return core, l, tt
}

func TestLaunchpadDirectFolder(t *testing.T) {
	for _, size := range []model.FolderSize{model.FolderSize2x1, model.FolderSize2x2} {
		t.Run(string(size), func(t *testing.T) {
			core, l, tt := organizeFixture(t)
			l.SetWindowSize(760, 540)
			tt.Resize(760, 540)
			core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
			core.DispatchSync(appcore.Action{Type: appcore.ActionCreateLaunchpadFolder, TargetAppID: "app-vscode", DraggedAppID: "app-notepad", Name: "Tools"})
			id := core.Snapshot().Launchpad.OpenFolderID
			waitForText(t, tt, "拖到此处移出文件夹")
			a, ok := tt.Find("Visual Stud…")
			b, ok2 := tt.Find("记事本 Notepad")
			if !ok || !ok2 || a.X == b.X || a.X+a.W > 760 || b.X+b.W > 760 || a.Y+a.H > 540 || b.Y+b.H > 540 {
				t.Fatalf("not a grid %v %v", a, b)
			}
			core.DispatchSync(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: id, FolderSize: size})
			core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder})
			waitForCond(t, tt, "close folder", func() bool { return !tt.HasText("拖到此处移出文件夹") && tt.HasText("Visual Studio Code") })
			if err := tt.Click("Visual Studio Code"); err != nil {
				t.Fatal(err)
			}
			waitForCond(t, tt, "launch child", func() bool { return core.Desktop().(*stubDesktop).launches.Load() == 1 })
			if core.Snapshot().Launchpad.OpenFolderID != "" {
				t.Fatal("child click opened the folder")
			}
		})
	}
}

func TestLaunchpadHiddenGrid(t *testing.T) {
	core, _, tt := organizeFixture(t)
	core.DispatchSync(appcore.Action{Type: appcore.ActionBatchHideApps, AppIDs: []string{"app-vscode", "app-notepad"}})
	core.DispatchSync(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalHiddenApps})
	waitForText(t, tt, "全部恢复")
	a, ok := tt.Find("Visual Studio Code")
	b, ok2 := tt.Find("记事本 Notepad")
	if !ok || !ok2 || a.X == b.X || a.Y != b.Y {
		t.Fatalf("hidden grid %v %v", a, b)
	}
	if err := tt.Click("Visual Studio Code"); err != nil {
		t.Fatal(err)
	}
	waitForText(t, tt, "恢复选中 (1)")
	if err := tt.Click("恢复选中 (1)"); err != nil {
		t.Fatal(err)
	}
	waitForCond(t, tt, "restore selected", func() bool { return len(core.Snapshot().HiddenApps) == 1 })
	if core.Snapshot().HiddenApps[0].Entry.AppID != "app-notepad" {
		t.Fatal("wrong app restored")
	}
}

func TestLaunchpadManualRemoval(t *testing.T) {
	core, l, tt := organizeFixture(t)
	path := filepath.Join(t.TempDir(), "tool.exe")
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionAddManualApp, ManualApp: &appcore.ManualAppInput{DisplayName: "Portable", LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{Path: path}}}}); err != nil {
		t.Fatal(err)
	}
	waitForText(t, tt, "Portable")
	for _, app := range core.Snapshot().CatalogApps {
		found := false
		for _, action := range l.buildAppTileContextActions(i18n.New(model.LangZhCN, ""), app) {
			if action.Label != "从启动台移除" {
				continue
			}
			found = true
			if app.Entry.SourceKind != model.AppSourceManual {
				t.Fatal("system app can be removed")
			}
			action.Run()
			waitForText(t, tt, "移除")
			if err := tt.Click("取消"); err != nil {
				t.Fatal(err)
			}
			waitForCond(t, tt, "cancel removal", func() bool { return core.Snapshot().Modal == appcore.ModalNone })
			if len(core.Snapshot().CatalogApps) != 3 {
				t.Fatal("removed on cancel")
			}
			action.Run()
			waitForText(t, tt, "从启动台移除")
			if err := tt.Click("移除"); err != nil {
				t.Fatal(err)
			}
			waitForCond(t, tt, "remove", func() bool { return len(core.Snapshot().CatalogApps) == 2 })
		}
		if found != (app.Entry.SourceKind == model.AppSourceManual) {
			t.Fatal("wrong removal availability")
		}
	}
}

func TestLaunchpadDragGroupAndRemove(t *testing.T) {
	core, _, tt := organizeFixture(t)
	drag := func(from, to string, x float32) {
		a, ok := tt.Find(from)
		b, ok2 := tt.Find(to)
		if !ok || !ok2 {
			t.Fatalf("cannot drag %q to %q", from, to)
		}
		start := ui.Point{X: a.X + a.W/2, Y: a.Y + a.H/2}
		tt.Press(start, 0)
		tt.MoveTo(ui.Point{X: start.X + 8, Y: start.Y + 8})
		tt.MoveTo(ui.Point{X: b.X + b.W*x, Y: b.Y + b.H/2})
		tt.Release(ui.Point{X: b.X + b.W*x, Y: b.Y + b.H/2})
	}
	first := core.Snapshot().Launchpad.GridItems
	start, end := first[1].App.Entry.DisplayName, first[0].App.Entry.DisplayName
	drag(start, end, 0.1)
	waitForCond(t, tt, "edge drop", func() bool {
		lp := core.Snapshot().Launchpad
		// The core can publish the new order before its frame arrives. Start
		// the second gesture on the tiles actually drawn in the new positions.
		a, ok := tt.Find(start)
		b, ok2 := tt.Find(end)
		return ok && ok2 && a.X < b.X && len(lp.GridItems) == 2 && lp.GridItems[0].App.Entry.DisplayName == start
	})
	drag(start, end, 0.5)
	waitForText(t, tt, "拖到此处移出文件夹")
	drag("Visual Stud…", "拖到此处移出文件夹", 0.5)
	waitForCond(t, tt, "drag out", func() bool { return len(core.Snapshot().Launchpad.GridItems) == 2 })
}

func TestLaunchpadDropOnPage(t *testing.T) {
	core, _, tt := organizeFixture(t)
	dir := t.TempDir()
	for i := range 26 {
		name := fmt.Sprintf("XTool%02d", i)
		if err := core.DispatchSync(appcore.Action{Type: appcore.ActionAddManualApp, ManualApp: &appcore.ManualAppInput{DisplayName: name, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{Path: filepath.Join(dir, name+".exe")}}}}); err != nil {
			t.Fatal(err)
		}
	}
	waitForText(t, tt, "第 1 / 2 页")
	a, ok := tt.Find("XTool00")
	b, ok2 := tt.Find("下一页")
	if !ok || !ok2 {
		t.Fatal("missing drag endpoints")
	}
	tt.Drag(ui.Point{X: a.X + a.W/2, Y: a.Y + a.H/2}, ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
	waitForCond(t, tt, "page move", func() bool { return core.Snapshot().Launchpad.Page == 1 })
	waitForText(t, tt, "XTool00")
}
func TestResultKindLabels(t *testing.T) {
	l := &LauncherUI{}
	tt := ui.NewTester(func() {
		c := ui.Current()
		pal := c.Theme()
		sem := DeriveSemanticColors(false, pal)
		for _, kind := range []model.SearchItemKind{model.ItemKindApp, model.ItemKindFile, model.ItemKindFolder, model.ItemKindContentHit} {
			l.renderResultKind(kind, i18n.New(model.LangZhCN, ""), pal, sem)
		}
	}, 500, 200)
	defer tt.Close()
	tt.Frame()
	for _, kind := range []string{"应用", "文件", "目录", "正文"} {
		if !tt.HasExactText(kind) {
			t.Errorf("missing %s", kind)
		}
	}
}

// Verify focus and selection after the first cold page change, then after
// re-entering each surface. All app references are synthetic.
func TestLaunchpadColdPageAndFloatingCycles(t *testing.T) {
	c, l, tt := organizeFixture(t)
	l.NotifyShown()
	act := func(a appcore.Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	for n := range 26 {
		name := fmt.Sprintf("ZZTool%02d", n)
		act(appcore.Action{Type: appcore.ActionAddManualApp, ManualApp: &appcore.ManualAppInput{DisplayName: name, LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{Path: filepath.Join(dir, name+".exe")}}}})
	}
	waitForText(t, tt, "第 1 / 2 页")
	press := func(key ui.Key) {
		tt.KeyPress(0, key)
		tt.KeyRelease(0, key)
		tt.Frame()
	}
	vm := l.vm.Peek
	launch := i18n.T(model.LangZhCN, "launchpad.search")
	search := i18n.T(model.LangZhCN, "search.placeholder")
	for i := range 3 {
		waitForCond(t, tt, "launchpad input", func() bool { return vm().Surface == model.SurfaceLaunchpad && tt.Focused(launch) })
		start := time.Now()
		if err := tt.Click("下一页"); err != nil {
			t.Fatal(err)
		}
		waitForText(t, tt, "ZZTool25")
		if vm().Launchpad.Page != 1 {
			t.Fatal("wrong page", vm().Launchpad.Page)
		}
		t.Logf("round %d until second page visible: %s", i+1, time.Since(start))
		if err := tt.Click("上一页"); err != nil {
			t.Fatal(err)
		}
		waitForText(t, tt, "Visual Studio Code")
		press(ui.KeyTab)
		waitForCond(t, tt, "search input", func() bool { return vm().Surface == model.SurfaceSearch && tt.Focused(search) })
		if i == 0 {
			act(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
			tt.Type("ZZTool")
		}
		waitForCond(t, tt, "matching apps", func() bool { return vm().RawQuery == "ZZTool" && len(vm().FlatResults) > 3 })
		press(ui.KeyDown)
		waitForCond(t, tt, "search selection", func() bool { return vm().SelectedResultID != "" })
		press(ui.KeySpace)
		waitForCond(t, tt, "app viewer", func() bool { return vm().Preview != nil && viewerShowing(tt) })
		id := vm().Preview.Target
		press(ui.KeySpace)
		waitForCond(t, tt, "selection after preview", func() bool { return vm().Preview == nil && vm().SelectedResultID == id && tt.Focused(search) })
		act(appcore.Action{Type: appcore.ActionOpenFloatingSearch})
		waitForCond(t, tt, "floating and focused", func() bool {
			return vm().FloatingSearch && vm().CompactCollapsed() && vm().RawQuery == "" && tt.Focused(search)
		})
		press(ui.KeyTab)
		waitForCond(t, tt, "leave floating search", func() bool { return !vm().FloatingSearch && vm().Surface == model.SurfaceLaunchpad })
		if vm().RawQuery != "ZZTool" || vm().SelectedResultID != id {
			t.Fatalf("lost selection on return to launchpad: %q, %q => %q", vm().RawQuery, id, vm().SelectedResultID)
		}
	}
	if c.Desktop().(*stubDesktop).launches.Load() != 0 {
		t.Fatal("an application launched while browsing")
	}
}
