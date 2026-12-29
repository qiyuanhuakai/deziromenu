package mygoui

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

type stubDesktop struct {
	elevations atomic.Int32
	launches   atomic.Int32
	apps       []model.AppEntry
}

func (s *stubDesktop) Capabilities(context.Context) model.DesktopCapabilities {
	return model.DesktopCapabilities{
		SessionType:               model.SessionWindows,
		WindowMode:                model.WindowModePanel,
		TrayAvailable:             true,
		BlurAvailable:             true,
		ClickOutsideHideSupported: true,
		FileRevealSupported:       true,
		HotkeyState:               model.HotkeyActive,
		HotkeyBinding:             "Double Ctrl",
	}
}
func (s *stubDesktop) DiscoverApps(context.Context) ([]model.AppEntry, error) { return s.apps, nil }
func (s *stubDesktop) ValidateAppTarget(context.Context, model.AppEntry) (bool, string) {
	return true, ""
}
func (s *stubDesktop) ValidateFilePath(context.Context, string, []byte) (bool, string) {
	return true, ""
}
func (s *stubDesktop) LaunchApp(context.Context, model.AppEntry) error { s.launches.Add(1); return nil }
func (s *stubDesktop) OpenPath(context.Context, string, []byte) error  { return nil }
func (s *stubDesktop) RevealPath(context.Context, string, []byte) (desktop.RevealResult, error) {
	return desktop.RevealResult{SelectedInManager: true}, nil
}
func (s *stubDesktop) CopyText(context.Context, string) error { return nil }
func (s *stubDesktop) GetIcon(context.Context, desktop.IconRequest) (desktop.IconData, error) {
	return desktop.IconData{}, nil
}
func (s *stubDesktop) IconCached(req desktop.IconRequest) (desktop.IconData, bool) {
	if req.Key == "prefetch-fixture" {
		return desktop.IconData{Bytes: AppIconPNG()}, true
	}
	return desktop.IconData{}, false
}
func (s *stubDesktop) StartHotkeyCapture(model.HotkeyTrigger, int, func(model.HotkeyBinding), func()) error {
	return nil
}
func (s *stubDesktop) StopHotkeyCapture()                        {}
func (s *stubDesktop) PickFile(string, []string) (string, error) { return "", nil }
func (s *stubDesktop) SaveFile(string, string) (string, error)   { return "", nil }
func (s *stubDesktop) LaunchNTFSHelperElevated(string) error     { s.elevations.Add(1); return nil }
func (s *stubDesktop) TrimWorkingSet() error                     { return nil }
func (s *stubDesktop) ListSystemFonts() []string {
	return []string{"Segoe UI", "Microsoft YaHei UI", "Inter", "JetBrains Mono"}
}
func (s *stubDesktop) TaskbarBounds() desktop.TaskbarInfo {
	return desktop.TaskbarInfo{
		Edge:    "bottom",
		WorkX:   0,
		WorkY:   0,
		WorkW:   1920,
		WorkH:   1032,
		ScreenW: 1920,
		ScreenH: 1080,
		Scale:   1.0,
	}
}
func (s *stubDesktop) IconCacheStats() desktop.IconCacheStats { return desktop.IconCacheStats{} }
func (s *stubDesktop) ReleaseHiddenCaches()                   {}
func (s *stubDesktop) RegisterHotkey(_ context.Context, acc string, _ func()) (desktop.HotkeyStatus, error) {
	return desktop.HotkeyStatus{State: model.HotkeyActive, Requested: acc, Bound: acc, CustomCommand: "deziromenu --search", GestureSupported: true}, nil
}
func (s *stubDesktop) UnregisterHotkey(context.Context) error { return nil }
func (s *stubDesktop) HotkeyStatus() desktop.HotkeyStatus {
	return desktop.HotkeyStatus{State: model.HotkeyActive, Requested: "Double Ctrl", Bound: "Double Ctrl", CustomCommand: "deziromenu --search", GestureSupported: true}
}
func (s *stubDesktop) RegisterSurfaceHotkey(_ context.Context, surface model.SurfaceMode, binding model.HotkeyBinding, _ func()) (desktop.HotkeyStatus, error) {
	lbl := FormatHotkeyBindingLoc(i18n.New(model.LangEn, ""), binding)
	return desktop.HotkeyStatus{
		State:            model.HotkeyActive,
		Trigger:          binding.Trigger,
		Requested:        lbl,
		Bound:            lbl,
		CustomCommand:    s.CustomShortcutCommandFor(surface),
		GestureSupported: true,
	}, nil
}
func (s *stubDesktop) UnregisterSurfaceHotkey(context.Context, model.SurfaceMode) error { return nil }
func (s *stubDesktop) SurfaceHotkeyStatus(surface model.SurfaceMode) desktop.HotkeyStatus {
	if surface == model.SurfaceLaunchpad {
		return desktop.HotkeyStatus{
			State:            model.HotkeyActive,
			Trigger:          model.HotkeyTriggerDoubleTap,
			Requested:        "Double Alt",
			Bound:            "Double Alt",
			CustomCommand:    "deziromenu --launchpad",
			GestureSupported: true,
		}
	}
	return desktop.HotkeyStatus{
		State:            model.HotkeyActive,
		Trigger:          model.HotkeyTriggerDoubleTap,
		Requested:        "Double Ctrl",
		Bound:            "Double Ctrl",
		CustomCommand:    "deziromenu --search",
		GestureSupported: true,
	}
}
func (s *stubDesktop) CustomShortcutCommand() string { return "deziromenu --search" }
func (s *stubDesktop) CustomShortcutCommandFor(surface model.SurfaceMode) string {
	if surface == model.SurfaceLaunchpad {
		return "deziromenu --launchpad"
	}
	return "deziromenu --search"
}
func (s *stubDesktop) Close() error                                   { return nil }
func (s *stubDesktop) AutostartEnabled(context.Context) (bool, error) { return false, nil }
func (s *stubDesktop) SetAutostart(context.Context, bool) error       { return nil }
func (s *stubDesktop) DefaultSearchRoots(context.Context) []desktop.SuggestedRoot {
	return []desktop.SuggestedRoot{{Label: "Documents", NativePath: `C:\Users\demo\Documents`, Recommended: true}}
}
func (s *stubDesktop) SystemTheme(context.Context) string   { return "light" }
func (s *stubDesktop) BringWindowToFront(_ uintptr, _ bool) {}
func (s *stubDesktop) DispatchMain(fn func())               { fn() }

func newTestCore(t *testing.T) *appcore.Core { t.Helper(); return newCoreWithWorker(t, "") }
func newCoreWithWorker(t *testing.T, workerPath string) *appcore.Core {
	t.Helper()
	dir := t.TempDir()
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: dir})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureAllDirs(); err != nil {
		t.Fatalf("EnsureAllDirs: %v", err)
	}
	desk := &stubDesktop{
		apps: []model.AppEntry{
			{
				AppID:       "app-vscode",
				SourceKind:  model.AppSourceSystem,
				DisplayName: "Visual Studio Code",
				LaunchTarget: model.LaunchTarget{
					Kind:      model.LaunchTargetSystemApp,
					SystemApp: &model.SystemAppRef{PlatformID: "Microsoft.VisualStudioCode"},
				},
				Available: true,
			},
			{
				AppID:       "app-notepad",
				SourceKind:  model.AppSourceSystem,
				DisplayName: "记事本 Notepad",
				LaunchTarget: model.LaunchTarget{
					Kind:       model.LaunchTargetExecutable,
					Executable: &model.ExecutableRef{Path: filepath.Join(dir, "notepad.exe")},
				},
				Available: true,
			},
		},
	}
	core, err := appcore.New(appcore.CoreOptions{WorkerPath: workerPath,
		Paths:                paths,
		Desktop:              desk,
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		core.Close()
	})
	core.Start(ctx)
	return core
}

func waitForCond(t *testing.T, tt *ui.Tester, desc string, pred func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if pred() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for condition: %s", desc)
}

func waitForText(t *testing.T, tt *ui.Tester, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if tt.HasText(want) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for text %q, got texts: %v", want, tt.Texts())
}

func TestLauncherUIViewsSeparatedSurfacesI18nAndIMEGuard(t *testing.T) {
	core := newTestCore(t)
	hiddenCount := 0
	var lastMaterial model.ThemeMaterial
	var lastSurface model.SurfaceMode
	var lastLocale model.Language
	lui := NewLauncherUI(core, HostHooks{
		OnHidePanel:       func() { hiddenCount++ },
		OnMaterialChanged: func(m model.ThemeMaterial, _ bool) { lastMaterial = m },
		OnSurfaceChanged:  func(s model.SurfaceMode) { lastSurface = s },
		OnLanguageChanged: func(l model.Language) { lastLocale = l },
	})
	t.Cleanup(lui.Close)

	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	// Ensure deterministic zh-CN locale first
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN}); err != nil {
		t.Fatalf("SetLanguage zh-CN: %v", err)
	}
	waitForCond(t, tt, "OnLanguageChanged(zh-CN)", func() bool {
		return lastLocale == model.LangZhCN
	})

	// 1. Launch straight into search. The setup view is still accessible explicitly.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewOnboarding})
	waitForText(t, tt, "欢迎使用 DeziroMenu")

	// Complete onboarding -> transitions to unified Search tab
	if err := core.DispatchSync(appcore.Action{
		Type:       appcore.ActionCompleteOnboarding,
		Onboarding: &appcore.OnboardingInput{},
	}); err != nil {
		t.Fatalf("CompleteOnboarding: %v", err)
	}

	// Verify Card-List Search ScopeAll explicitly displays "应用与文件名" (Spec §3.1)
	waitForText(t, tt, "应用与文件名")
	// Verify accessibility tree is populated
	if len(tt.AccessAll()) == 0 {
		t.Fatalf("expected non-empty accessibility tree")
	}

	group, item := surfaceSwitchRoles()
	if runtime.GOOS == "linux" && (group != ui.RoleRadioGroup || item != ui.RoleRadio) {
		t.Fatal("GTK needs a radio group for the custom surface switcher")
	}
	var groupFound, searchFound, filesFound bool
	for _, n := range tt.AccessAll() {
		groupFound = groupFound || n.Role == group
		searchFound = searchFound || n.Role == item && n.Name == "搜索"
		filesFound = filesFound || n.Role == ui.RoleToggleButton && n.Name == "文件"
	}
	if !groupFound || !searchFound || !filesFound || !tt.Checked("搜索") || tt.Checked("文件") {
		t.Fatalf("wrong surface or scope accessibility group=%t search=%t files=%t", groupFound, searchFound, filesFound)
	}

	// 2. IME composition guard: while composing, Enter/Down/Escape must NOT hijack composition (Spec QRY-006 / AC-UX-01)
	lui.composing.Store(true)
	if !lui.HasActiveOverlay() {
		t.Fatalf("HasActiveOverlay must be true while IME is composing")
	}
	hiddenBefore := hiddenCount
	if lui.handleSearchTextKey(ui.TextKey{Key: ui.KeyEnter}) {
		t.Fatalf("handleSearchTextKey must NOT hijack Enter while IME is composing")
	}
	if lui.handleSearchTextKey(ui.TextKey{Key: ui.KeyDown}) {
		t.Fatalf("handleSearchTextKey must NOT hijack Down while IME is composing")
	}
	if lui.handleSearchTextKey(ui.TextKey{Key: ui.KeyEscape}) {
		t.Fatalf("handleSearchTextKey must NOT hijack Escape while IME is composing")
	}
	if hiddenCount != hiddenBefore {
		t.Fatalf("panel should not hide during IME composition")
	}
	lui.composing.Store(false)

	// 3. Search renders matched app in VirtualList & right-click native context menu works
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "Code"}); err != nil {
		t.Fatalf("SetQuery: %v", err)
	}
	waitForText(t, tt, "Visual Studio Code")
	if snap := core.Snapshot(); len(snap.FlatResults) > 0 {
		lui.OpenContextMenuFor("rc:" + snap.FlatResults[0].ResultID)
		waitForText(t, tt, "启动")
		lui.CloseAllContextMenus()
	}

	// 4. Switch to Launchpad tab inside unified window -> verify non-scrolling 6x4 grid + callback
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad}); err != nil {
		t.Fatalf("OpenLaunchpad: %v", err)
	}
	waitForText(t, tt, "启动台")
	waitForText(t, tt, "Visual Studio Code")
	waitForCond(t, tt, "OnSurfaceChanged(SurfaceLaunchpad)", func() bool {
		return lastSurface == model.SurfaceLaunchpad
	})

	// 5. Switch materials & verify OnMaterialChanged fires across all materials
	for _, mat := range []model.ThemeMaterial{model.MaterialLiquidGlass, model.MaterialSciFi, model.MaterialCove, model.MaterialFolio, model.MaterialFlat} {
		if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: mat}); err != nil {
			t.Fatalf("SetMaterial %s: %v", mat, err)
		}
		target := mat
		waitForCond(t, tt, "OnMaterialChanged("+string(target)+")", func() bool {
			return lastMaterial == target
		})
	}

	// 6. Settings View with native settings rail + Select + HotkeyRecorder (clean labels, NO 已生效, NO vv0.1.2) + live i18n
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings}); err != nil {
		t.Fatalf("SetView Settings: %v", err)
	}
	lui.SetSettingsTab("appearance")
	waitForText(t, tt, "材质主题")

	lui.SetSettingsTab("startup")
	waitForText(t, tt, "搜索窗口快捷键")
	waitForText(t, tt, "启动台快捷键")
	if tt.HasText("已生效") {
		t.Fatalf("Settings Hotkeys must NOT render meaningless 已生效 badge")
	}

	lui.SetSettingsTab("updates")
	waitForText(t, tt, "v"+model.AppVersion)
	if tt.HasText("vv0.1.4") {
		t.Fatalf("UpdateVersionRow must NEVER render double-v vv0.1.4")
	}

	lui.SetSettingsTab("performance")
	waitForText(t, tt, "平衡")
	waitForText(t, tt, "低性能")
	if tt.HasText("后台裁剪时间（秒）") {
		t.Fatal("custom controls leaked into balanced mode")
	}
	if err := tt.Click("低性能"); err != nil {
		t.Fatal(err)
	}
	waitForCond(t, tt, "lower texture budget", func() bool { return lui.textures.BudgetBytes() == 3<<20 })
	if err := tt.Click("高级"); err != nil {
		t.Fatal(err)
	}

	waitForText(t, tt, "后台裁剪时间（秒）")
	lui.setIdleSeconds.Set("27")
	waitForCond(t, tt, "idle seconds saved without a button", func() bool { return core.Snapshot().LowMemory.IdleSeconds == 27 })
	for _, bad := range []string{"", "-1", "0", "1.5", "86401", "abc"} {
		lui.setIdleSeconds.Set(bad)
		tt.Frame()
		if core.Snapshot().LowMemory.IdleSeconds != 27 {
			t.Fatal("invalid draft saved", bad)
		}
	}
	lui.setIdleSeconds.Set("27")

	lui.SetSettingsTab("sources")
	waitForText(t, tt, "已配置搜索位置")
	if runtime.GOOS == "windows" {
		waitForText(t, tt, "Windows 索引服务")
		waitForText(t, tt, "退出时停止本应用启动的特权服务")
	} else if tt.HasText("请求管理员权限") {
		t.Fatal("Windows UAC settings exposed outside Windows")
	}

	// Live i18n switch to English (also verifies OnLanguageChanged tray rebuild trigger)
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangEn}); err != nil {
		t.Fatalf("SetLanguage en: %v", err)
	}
	waitForCond(t, tt, "OnLanguageChanged(en)", func() bool {
		return lastLocale == model.LangEn
	})
	lui.SetSettingsTab("appearance")
	waitForText(t, tt, "Surface Material")

	// Live i18n switch to Esperanto (eo)
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangEo}); err != nil {
		t.Fatalf("SetLanguage eo: %v", err)
	}
	lui.SetSettingsTab("updates")
	waitForText(t, tt, "Kontroli Ĝisdatigojn")

	// 7. Manual App Modal (Portable-first) prevents blur dismissal
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN}); err != nil {
		t.Fatalf("SetLanguage zh-CN: %v", err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp}); err != nil {
		t.Fatalf("OpenModal AddApp: %v", err)
	}
	waitForText(t, tt, "添加便携/手动应用")
	waitForText(t, tt, "选择程序")
	if !lui.HasActiveOverlay() {
		t.Fatalf("HasActiveOverlay must be true while modal is open")
	}
}

func TestSettingsScrollPreservedOnToggleClick(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)

	// Narrow height so Settings pane has real vertical scroll overflow
	tt := ui.NewTester(lui.Render, 920, 420)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	lui.SetSettingsTab("performance")
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetPerformanceMode, PerformanceMode: model.PerformanceAdvanced})
	waitForText(t, tt, "后台裁剪时间（秒）")

	// Scroll down inside the right Settings ScrollView (x=500, y=240)
	tt.Scroll(ui.Point{X: 500, Y: 240}, 0, 180)
	tt.Frame()

	// Toggle memory cleanup via persistent signal (simulating switch click) -> ScrollView must NOT remount/jump!
	before := lui.shellKey.Peek()
	lui.setLMTrimEngSig.Set(true)
	waitForCond(t, tt, "custom cleanup propagated", func() bool {
		return core.Snapshot().LowMemory.TrimEngineMemoryOnHide
	})
	tt.Frame()

	if after := lui.shellKey.Peek(); after != before {
		t.Fatalf("toggling LowMemory switch unexpectedly changed shellKey (%q -> %q), which would reset ScrollView!", before, after)
	}
}

func TestSearchSelectLowerItemPreservesScroll(t *testing.T) {
	dir := t.TempDir()
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: dir})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureAllDirs(); err != nil {
		t.Fatalf("EnsureAllDirs: %v", err)
	}
	// Populate 45 apps so Search VirtualList overflows vertically and requires scrolling
	apps := make([]model.AppEntry, 45)
	for i := range apps {
		apps[i] = model.AppEntry{
			AppID:       "app-item-" + string(rune('A'+(i/26))) + string(rune('a'+(i%26))),
			SourceKind:  model.AppSourceSystem,
			DisplayName: "AppTool " + string(rune('A'+(i/26))) + string(rune('a'+(i%26))),
			LaunchTarget: model.LaunchTarget{
				Kind:       model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{Path: filepath.Join(dir, "tool.exe")},
			},
			Available: true,
		}
	}
	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              &stubDesktop{apps: apps},
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		core.Close()
	})
	core.Start(ctx)

	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 560)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})

	// Verify Image 1 useless hero bar is GONE on empty search!
	tt.Frame()
	if tt.HasText("随时开始搜索") {
		t.Fatalf("empty Search must NOT render the removed hero bar '随时开始搜索'")
	}

	// Query matching all 45 apps -> ALL 45 must show directly (NO "展开全部" / "显示所有应用" / "加载更多结果"!)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "AppTool"})
	waitForCond(t, tt, "45 results loaded", func() bool {
		// The controller receives snapshots asynchronously. The core can
		// finish before the virtual list has rendered its first result.
		vm := lui.vm.Peek()
		return vm != nil && len(vm.FlatResults) == 45 && lui.listState.List != nil
	})
	tt.Frame()
	if tt.HasText("加载更多结果") || tt.HasText("展开全部") || tt.HasText("显示所有应用") {
		t.Fatalf("Search must NOT render removed Load More / Show All Apps buttons, got texts: %v", tt.Texts())
	}

	// Scroll down into the VirtualList
	if lui.listState.List == nil {
		t.Fatalf("expected VirtualList to be mounted")
	}
	lui.listState.List.ScrollTo(25, 0)
	tt.Frame()
	firstBefore, _ := lui.listState.List.Visible()
	if firstBefore <= 0 {
		t.Fatalf("expected VirtualList scrolled past top (firstBefore > 0), got %d", firstBefore)
	}

	// Click / select item #30 -> scroll offset MUST stay pinned (ZERO jump to top!)
	targetID := core.Snapshot().FlatResults[30].ResultID
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSelectResult, ResultID: targetID})
	tt.Frame()
	tt.Frame()

	firstAfter, _ := lui.listState.List.Visible()
	if firstAfter != firstBefore {
		t.Fatalf("selecting lower item #30 jumped VirtualList scroll from %d to %d!", firstBefore, firstAfter)
	}
	for range 3 {
		if err := core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad}); err != nil {
			t.Fatal(err)
		}
		waitForCond(t, tt, "opened launchpad", func() bool { return lui.vm.Peek().Surface == model.SurfaceLaunchpad })
		if err := core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch}); err != nil {
			t.Fatal(err)
		}
		waitForCond(t, tt, "restored virtual list", func() bool {
			vm := lui.vm.Peek()
			if vm.Surface != model.SurfaceSearch || lui.listState.List == nil || vm.SelectedResultID != targetID {
				return false
			}
			first, _ := lui.listState.List.Visible()
			return first == firstBefore
		})
	}
}

func TestSettingsContentIndexingAllControlsInteractive(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	lui.SetSettingsTab("sources")
	waitForText(t, tt, "启用正文索引")
	waitForText(t, tt, "HTML / HTM")
	waitForText(t, tt, "PDF")

	// With no selected folders a cancelled picker must not enable indexing
	// on every source. Add an explicit selection before toggling.
	lui.setContentEnabledSig.Set(true)
	tt.Frame()
	if lui.currentContentPolicyFromSignals().Enabled {
		t.Fatal("enabled indexing with no folder")
	}
	vm := core.Snapshot()
	root := t.TempDir()
	vm.Sources = []model.Source{{SourceID: "docs", NativeRoot: root, ContentPolicy: model.ContentPolicy{IncludePaths: []string{root}}}}
	lui.vm.Set(&vm)
	// Toggle "启用正文索引" ON and uncheck PDF & HTML -> verify live signal state & policy builder
	lui.setContentEnabledSig.Set(true)
	lui.setContentFmtSigs["pdf"].Set(false)
	lui.setContentFmtSigs["html"].Set(false)
	tt.Frame()

	cp := lui.currentContentPolicyFromSignals()
	if !cp.Enabled {
		t.Fatalf("expected ContentPolicy.Enabled=true after toggling switch")
	}
	for _, g := range cp.FormatGroups {
		if g == "pdf" || g == "html" {
			t.Fatalf("expected pdf & html unchecked, got FormatGroups=%v", cp.FormatGroups)
		}
	}
	if len(cp.FormatGroups) != 2 {
		t.Fatalf("expected 2 remaining FormatGroups (text, ooxml), got %v", cp.FormatGroups)
	}
}

func TestZeroPercentOpacityAlphaAndNoMinimizeButton(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	lui.SetSettingsTab("appearance")
	waitForText(t, tt, "窗口不透明度")

	// Verify Minimize button is REMOVED from top bar
	for _, n := range tt.AccessAll() {
		if n.Name == "最小化" || n.Name == "Minimize" {
			t.Fatalf("top bar must NOT contain Minimize button, found accessible node %+v", n)
		}
	}

	// Verify dragging Opacity slider to 0% does NOT change shellKey (ZERO remount/freeze!) and paints alpha == 0!
	beforeKey := lui.shellKey.Peek()
	slider := func() (uint64, float64) {
		t.Helper()
		for _, n := range tt.AccessAll() {
			if n.Name == "窗口不透明度" && n.Role == ui.RoleSlider {
				return n.ID, n.Now
			}
		}
		t.Fatal("opacity slider missing from accessibility tree")
		return 0, 0
	}
	id, _ := slider()
	for _, v := range []float64{80, 50, 3, 0} {
		lui.setOpacityPctSig.Set(v)
		tt.Frame()
		if after, now := slider(); id != after || now != v {
			t.Fatalf("opacity slider remounted or stale: id %d -> %d, value %.0f want %.0f", id, after, now, v)
		}
	}
	if afterKey := lui.shellKey.Peek(); afterKey != beforeKey {
		t.Fatalf("dragging Opacity slider must NOT change shellKey (%q -> %q)", beforeKey, afterKey)
	}

	_, _, spec := BuildDeziroKit(AppearancePrefs{
		Material:   model.MaterialLiquidGlass,
		ThemeMode:  ThemeLight,
		Opacity:    0.0,
		OpacitySet: true,
	}, false)
	if spec.CanvasBgForOpacity(0).A != 0 {
		t.Fatalf("glass at 0%% opacity should be transparent, got alpha %d", spec.CanvasBgForOpacity(0).A)
	}

	// Wait for 150ms debounced async persistence to commit 0.00 to AppCore!
	waitForCond(t, tt, "debounced Opacity=0.00 persisted to AppCore", func() bool {
		return core.Snapshot().Opacity == 0.0
	})
	// Switch through the real setting. FlatWhite hides the slider without
	// discarding a 0% preference for the next switch back to Liquid Glass.
	lui.setMatSig.Set(string(model.MaterialFlat))
	waitForCond(t, tt, "switch to FlatWhite", func() bool { return lui.lastAppliedMaterial == model.MaterialFlat })
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleSlider && n.Name == "窗口不透明度" {
			t.Fatal("opacity shown for an opaque theme")
		}
	}
	lui.setMatSig.Set(string(model.MaterialLiquidGlass))
	waitForCond(t, tt, "switch to glass", func() bool { return lui.lastAppliedMaterial == model.MaterialLiquidGlass })
	if _, v := slider(); v != 0 || core.Snapshot().Opacity != 0 {
		t.Fatalf("opacity changed on material switch: %v", v)
	}
}

func TestLaunchpadFoldersAndSingleRowToolbar(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	waitForText(t, tt, "Visual Studio Code")

	// Create a Launchpad folder merging our 2 test apps
	_ = core.DispatchSync(appcore.Action{
		Type:         appcore.ActionCreateLaunchpadFolder,
		TargetAppID:  "app-vscode",
		DraggedAppID: "app-notepad",
		Name:         "开发工具",
	})
	waitForText(t, tt, "开发工具")

	snap := core.Snapshot()
	if len(snap.Launchpad.Folders) != 1 {
		t.Fatalf("expected 1 Launchpad folder, got %d", len(snap.Launchpad.Folders))
	}
	folderID := snap.Launchpad.Folders[0].Folder.ID

	// Resize 1x1 -> 2x1 -> 2x2 and open Tablet-style Folder Overlay
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: folderID, FolderSize: model.FolderSize2x1})
	tt.Frame()
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: folderID, FolderSize: model.FolderSize2x2})
	tt.Frame()
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: folderID})
	waitForText(t, tt, "2×2")
	waitForText(t, tt, "Visual Stud…")

	// Verify Tablet Folder Overlay has top-right Dissolve/Ungroup icon button and single Close button (NO duplicate bottom Close!)
	closeCount := 0
	foundUngroup := false
	for _, n := range tt.AccessAll() {
		if n.Name == "解散文件夹" {
			foundUngroup = true
		}
		if n.Name == "关闭" {
			closeCount++
		}
	}
	if !foundUngroup {
		t.Fatalf("expected top-right Dissolve/Ungroup icon button (解散文件夹) in Tablet Folder Overlay")
	}
	if closeCount != 1 {
		t.Fatalf("expected exactly 1 top-right Close button in Tablet Folder Overlay, got %d", closeCount)
	}
}

func TestLaunchpadDropdownNoPingPong(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	tt.Frame()

	seq := []string{"origin:windows", "origin:wsl", "pinned", "all"}
	for _, want := range seq {
		lui.lpFilterModeSig.Set(want)
		waitForCond(t, tt, "UnifiedFilter=="+want, func() bool {
			return core.Snapshot().Launchpad.UnifiedFilter == want && lui.lpFilterModeSig.Peek() == want
		})
		// Pump extra frames to confirm ZERO ping-pong bounce back to "all"!
		for i := 0; i < 4; i++ {
			tt.Frame()
			if got := lui.lpFilterModeSig.Peek(); got != want {
				t.Fatalf("Launchpad dropdown ping-ponged from %q to %q!", want, got)
			}
		}
	}
}

func TestSliderSavesFinalValueAndStopsOnClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &LauncherUI{
			textures: NewTextureCache(1024), iconCancel: func() {},
			sliderTimers: make(map[string]*sliderDelay), sliderGuardUntil: make(map[string]time.Time),
		}
		calls := make(chan int, 4)
		slide := func(key string, n int) { l.debounceSlider(key, 200*time.Millisecond, func() { calls <- n }) }
		iconTimer := func() *time.Timer {
			l.sliderTimersMu.Lock()
			defer l.sliderTimersMu.Unlock()
			if job := l.sliderTimers["icon"]; job != nil {
				return job.timer
			}
			return nil
		}
		slide("icon", 1)
		slide("font", 2)
		first := iconTimer()
		time.Sleep(170 * time.Millisecond)
		slide("icon", 3)
		if first == nil || iconTimer() != first {
			t.Fatal("timer recreated during gesture")
		}
		time.Sleep(35 * time.Millisecond)
		synctest.Wait()
		if len(calls) != 1 || <-calls != 2 {
			t.Fatal("independent slider or stale commit")
		}
		time.Sleep(170 * time.Millisecond)
		synctest.Wait()
		if len(calls) != 1 || <-calls != 3 || len(l.sliderTimers) != 0 {
			t.Fatal("missing final commit or retained timer")
		}
		slide("icon", 4)
		slide("icon", 5)
		l.Close()
		if len(calls) != 1 || <-calls != 5 {
			t.Fatal("lost final edit on close")
		}
		slide("icon", 6)
		time.Sleep(time.Second)
		synctest.Wait()
		if len(calls) != 0 || len(l.sliderTimers) != 0 {
			t.Fatal("commit after close")
		}
	})
}

func TestSettingsWatchSeparatesModelChangesAndEdits(t *testing.T) {
	var numbers settingBindings[float64]
	var flags settingBindings[bool]
	var texts settingBindings[string]
	opacity, enabled, font := ui.NewSignal(65.0), ui.NewSignal(false), ui.NewSignal("system")
	var edits []float64
	var post func(func())
	tt := ui.NewTester(func() {
		post = ui.Current().Post
		numbers.watch(opacity, func(v float64) { edits = append(edits, v) })
		flags.watch(enabled, func(bool) { t.Error("programmatic toggle saved as a user edit") })
		texts.watch(font, func(string) { t.Error("programmatic font saved as a user edit") })
	}, 320, 200)
	defer tt.Close()
	post(func() {
		numbers.sync(opacity, 0)
		flags.sync(enabled, true)
		texts.sync(font, "")
	})
	tt.Frame()
	if len(edits) != 0 || opacity.Peek() != 0 || !enabled.Peek() || font.Peek() != "" {
		t.Fatalf("model sync did not settle cleanly: %v", edits)
	}
	post(func() {
		numbers.sync(opacity, 50)
		opacity.Set(70) // Real edit in the same batch as a model change.
	})
	tt.Frame()
	post(func() { opacity.Set(50) }) // The user can still return to a previous value.
	tt.Frame()
	if len(edits) != 2 || edits[0] != 70 || edits[1] != 50 {
		t.Fatalf("expected just the two user edits, got %v", edits)
	}
}

func TestSlidersRapidDragNoFreeze(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	lui.SetSettingsTab("appearance")
	waitForText(t, tt, "启动台图标大小")

	beforeKey := lui.shellKey.Peek()
	start := time.Now()
	for i := 0; i < 100; i++ {
		lui.setIconSizeSig.Set(float64(28 + (i % 37)))
		lui.setFontSizeSig.Set(11 + float64(i%12))
		lui.setLabelMaxCharsSig.Set(float64(6 + (i % 23)))
		lui.setOpacityPctSig.Set(float64(i))
	}
	elapsed := time.Since(start)
	if elapsed > 50*time.Millisecond {
		t.Fatalf("100 rapid slider drags took %v (want < 50ms, ZERO freeze!)", elapsed)
	}
	// Mid-drag before debounce expires: shellKey MUST NOT have changed (ZERO kit/atlas/grid rebuilds!)
	if after := lui.shellKey.Peek(); after != beforeKey {
		t.Fatalf("rapid slider drags unexpectedly changed shellKey mid-drag (%q -> %q)", beforeKey, after)
	}

	// Wait for 220ms trailing debounce -> final values commit cleanly to AppCore!
	waitForCond(t, tt, "debounced slider values committed", func() bool {
		snap := core.Snapshot()
		return snap.LaunchpadIconSize == 28+(99%37) && snap.LaunchpadLabelMaxChars == 6+(99%23) &&
			snap.Config.Appearance.FontSize == 11+(99%12) && snap.Opacity == 0.99
	})
}

func TestLaunchpadFocusesSearchInputOnOpen(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	tt.Frame()

	// Switch to Launchpad -> Launchpad's search TextInput MUST receive real keyboard focus (#169)!
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	waitForCond(t, tt, "Launchpad search input focused in accessibility tree", func() bool {
		input, ok := tt.AccessNamed("筛选应用…")
		return ok && input.Focused
	})
}

func TestAliasLabelTruncationAndLiquidGlassDistinctFromFlatWhite(t *testing.T) {
	// Verify label truncation respects LaunchpadLabelMaxChars (default 12)
	if got := truncateLabelRunes("Administrative Tools", 12); got != "Administrat…" {
		t.Fatalf("truncateLabelRunes(12) = %q, want Administrat…", got)
	}
	if got := truncateLabelRunes("微信", 12); got != "微信" {
		t.Fatalf("short label should not truncate, got %q", got)
	}

	// Compare the composited window and the card paint from the two recipes.
	_, _, glassSpec := BuildDeziroKit(AppearancePrefs{
		Material:   model.MaterialLiquidGlass,
		ThemeMode:  ThemeLight,
		Opacity:    0.80,
		OpacitySet: true,
		FontFamily: "Inter",
	}, false)
	_, _, flatSpec := BuildDeziroKit(AppearancePrefs{
		Material:   model.MaterialFlat,
		ThemeMode:  ThemeLight,
		Opacity:    0.80,
		OpacitySet: true,
	}, false)
	if !glassSpec.UseGlass {
		t.Fatalf("Liquid Glass must retain the transparent surface")
	}
	if flatSpec.CanvasBgForOpacity(.8).A != 255 || flatSpec.UseGlass {
		t.Fatalf("FlatWhite must be opaque without glass effects")
	}
	if WantsSystemBlur(glassSpec.Material, .8, false) || WantsSystemBlur(flatSpec.Material, .8, false) {
		t.Fatal("unexpected system blur")
	}
	if glassSpec.CanvasBgForOpacity(.8).A >= flatSpec.CanvasBgForOpacity(.8).A {
		t.Fatalf("expected lower glass alpha at 80%%, got glass=%d flat=%d", glassSpec.CanvasBgForOpacity(.8).A, flatSpec.CanvasBgForOpacity(.8).A)
	}
	if glassSpec.FontStack[:5] != "Inter" {
		t.Fatalf("expected custom FontFamily prepended to FontStack, got %q", glassSpec.FontStack)
	}

	// Verify ApplyMaterialPalette overrides opaque #ffffff Surface to translucent Liquid Glass (REG-026)
	pal := ui.LightTheme()
	ApplyMaterialPalette(pal, glassSpec)
	if pal.Surface.A >= 200 {
		t.Fatalf("Liquid Glass light Surface.A = %d, want translucent (<200, NOT opaque white!)", pal.Surface.A)
	}
}

func TestLaunchpadLabelLengthResizesTileAndGridLayout(t *testing.T) {
	shortCols, shortRows, shortW, _ := launchpadGridDims(920, 640, 40, 8)
	defCols, _, defW, _ := launchpadGridDims(920, 640, 40, 12)
	longCols, longRows, longW, _ := launchpadGridDims(920, 640, 40, 22)

	if !(shortW < defW && defW < longW) {
		t.Fatalf("expected tile width to scale strictly with label length: short=%v def=%v long=%v", shortW, defW, longW)
	}
	if !(shortCols > defCols && defCols > longCols) {
		t.Fatalf("expected column count to increase when label length shrinks: short=%d def=%d long=%d", shortCols, defCols, longCols)
	}
	if shortCols*shortRows <= longCols*longRows {
		t.Fatalf("expected PageSize to increase for shorter labels: short=%d long=%d", shortCols*shortRows, longCols*longRows)
	}
}

func TestLaunchpadDynamicRowsAndLastPageAlignment(t *testing.T) {
	// Stretching window taller from 640 -> 960 MUST grow Launchpad row count from 4 -> 6+ (REG-039)!
	cols640, rows640, tileW640, tileH640 := launchpadGridDims(920, 640, 40, 12)
	cols960, rows960, _, _ := launchpadGridDims(920, 960, 40, 12)
	if cols640 != cols960 {
		t.Fatalf("same width should keep cols identical: %d vs %d", cols640, cols960)
	}
	if rows640 != 4 || rows960 < 6 {
		t.Fatalf("expected 640px height -> 4 rows and 960px height -> >=6 rows, got %d -> %d (tile=%vx%v)", rows640, rows960, tileW640, tileH640)
	}

	// Render a Launchpad with 29 apps on 920x640 (24 on page 0, 5 on partial last page 1) ->
	// last page keeps exact 6-col top-left row alignment with fixed tileH & spacer padding!
	apps := make([]model.AppEntry, 29)
	for i := 0; i < 29; i++ {
		apps[i] = model.AppEntry{
			AppID:       fmt.Sprintf("app:win:grid-%02d", i),
			DisplayName: fmt.Sprintf("GridApp %02d", i),
			Origin:      model.AppOriginWindows,
			SourceKind:  model.AppSourceSystem,
			LaunchTarget: model.LaunchTarget{
				Kind:       model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{Path: fmt.Sprintf(`C:\Apps\grid%02d.exe`, i)},
			},
		}
	}
	desk := &stubDesktop{apps: apps}
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: desk, DisableReconnectLoop: true})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); core.Close() })
	core.Start(ctx)

	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	waitForCond(t, tt, "page size 24 synced", func() bool {
		return core.Snapshot().Launchpad.PageSize == 24 && core.Snapshot().Launchpad.TotalPages == 2
	})
	var top, bottom ui.Rect
	waitForCond(t, tt, "full launchpad rendered", func() bool {
		var first, last bool
		top, first = tt.Find("GridApp 00")
		bottom, last = tt.Find("GridApp 23")
		return first && last && bottom.Y > top.Y
	})
	// The end of the last row must meet the pager, even when the spare
	// height is just a few pixels short of fitting a further row.
	if gap := 640 - bottom.Y - bottom.H; gap < 40 || gap > 66 || bottom.H != top.H {
		t.Fatalf("unbalanced row layout: top=%v, bottom=%v, bottom margin=%v", top, bottom, gap)
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: 1})
	waitForCond(t, tt, "partial last page renders 5 items", func() bool {
		return core.Snapshot().Launchpad.Page == 1 && len(core.Snapshot().Launchpad.PageApps) == 5
	})
	tt.Frame()

	waitForCond(t, tt, "partial page retains first row position", func() bool {
		tile, ok := tt.Find("GridApp 24")
		return ok && tile.X == top.X && tile.Y == top.Y && tile.H == top.H
	})

	// Resize taller to 920x960 -> PageSize grows dynamically to cols*rows960 (>= 36)!
	lui.SetWindowSize(920, 960)
	waitForCond(t, tt, "resized tall window increases Launchpad PageSize", func() bool {
		return core.Snapshot().Launchpad.PageSize == cols960*rows960
	})
}

func TestNumericScanUpdatesNeverCloseDropdownOrRebuildShell(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	waitForCond(t, tt, "initial launcher mounted", func() bool {
		return lui.vmInitialized && lui.vm.Peek() != nil && lui.vm.Peek().ActiveView == appcore.ViewLauncher
	})

	// Only replay the synthetic progress stream below. Startup can still
	// publish the catalog or recent files after the launcher first mounts.
	// Detach, drain already posted updates, and use the mounted revision.
	lui.unsub()
	tt.Frame()
	base := *lui.vm.Peek()
	base.Revision = lui.lastRev

	// Open a context menu signal and snapshot structural rebuild count + shellKey
	menuSig := lui.contextMenuSignal("rc:test-item")
	menuSig.Set(true)
	beforeRebuilds := lui.StructuralRebuildCount()
	beforeShell := lui.shellKey.Peek()

	// Fire 30 rapid telemetry-only snapshots (Revision increments, StructuralRevision stays CONSTANT!)
	for i := 1; i <= 30; i++ {
		snap := base
		snap.Revision = base.Revision + uint64(i)
		snap.StructuralRevision = base.StructuralRevision // CONSTANT!
		snap.IndexingActive = i < 30
		snap.IndexingStage = model.IndexStageScanning
		if i == 29 {
			snap.IndexingStage = model.IndexStageCommitting
		}
		snap.IndexingScannedCount = int64(i * 4000)
		snap.IndexingSummaryText = fmt.Sprintf("正在扫描 C:\\ (%d 项 · NTFS 加速)…", i*4000)
		snap.ContentIndexingActive = i < 30
		snap.ContentExtractedCount = int64(i * 10)
		snap.ContentPendingCount = int64((30 - i) * 10)
		snap.ContentProgressText = fmt.Sprintf("正在构建正文索引 · 已提取 %d / 待提取 %d", i*10, (30-i)*10)
		lui.applySnapshotOnUI(snap)
		tt.Frame()
	}

	if got := lui.StructuralRebuildCount(); got != beforeRebuilds {
		t.Fatalf("REG-037 VIOLATION: 30 numeric telemetry ticks triggered %d structural ViewModel rebuilds (want 0)", got-beforeRebuilds)
	}
	if got := lui.shellKey.Peek(); got != beforeShell {
		t.Fatalf("REG-037 VIOLATION: shellKey changed on numeric telemetry ticks: %q -> %q", beforeShell, got)
	}
	if !menuSig.Peek() {
		t.Fatalf("REG-037 VIOLATION: open context menu was closed by numeric scan progress updates!")
	}
	if got := lui.scanStatusSig.Peek().ScannedCount; got != 120000 {
		t.Fatalf("expected leaf scanStatusSig to update live to 120000, got %d", got)
	}
	if got := lui.contentStatusSig.Peek().Extracted; got != 300 {
		t.Fatalf("expected leaf contentStatusSig to update live to 300, got %d", got)
	}

	// A real surface change on the same stream must still rebuild once.
	base.Revision += 31
	base.StructuralRevision++
	base.Surface = model.SurfaceLaunchpad
	lui.applySnapshotOnUI(base)
	tt.Frame()
	if lui.StructuralRebuildCount() != beforeRebuilds+1 || lui.shellKey.Peek() == beforeShell {
		t.Fatal("a structural update did not rebuild the launchpad shell exactly once")
	}
}

func TestLaunchpadFolderSubmenuCompact(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	tt.Frame()

	// Seed 12 folders in ViewModel snapshot and inspect Launchpad tile right-click menu
	snap := core.Snapshot()
	snap.Launchpad.Folders = make([]appcore.LaunchpadFolderView, 12)
	for i := 0; i < 12; i++ {
		snap.Launchpad.Folders[i] = appcore.LaunchpadFolderView{
			Folder: model.LaunchpadFolder{ID: fmt.Sprintf("f-%d", i), Name: fmt.Sprintf("Folder %02d", i)},
		}
	}
	lui.vm.Set(&snap)
	loc := i18n.New(model.LangZhCN, "")
	actions := lui.buildAppTileContextActions(loc, snap.CatalogApps[0])

	// Top-level menu MUST stay compact (<= 8 items) with ONE "移入文件夹" submenu holding all 12 folders + "新建文件夹…"
	if len(actions) > 8 {
		t.Fatalf("REG-044 VIOLATION: top-level Launchpad context menu bloated to %d items with 12 folders", len(actions))
	}
	foundSubmenu := false
	for _, act := range actions {
		if act.Label == loc.T("folder.move_to_submenu") {
			foundSubmenu = true
			if len(act.Children) != 13 {
				t.Fatalf("expected 13 submenu items (1 New Folder + 12 folders), got %d", len(act.Children))
			}
			if act.Children[0].Label != loc.T("folder.new_from_app") {
				t.Fatalf("expected first submenu item %q, got %q", loc.T("folder.new_from_app"), act.Children[0].Label)
			}
		}
	}
	if !foundSubmenu {
		t.Fatalf("expected compact %q submenu in Launchpad right-click menu", loc.T("folder.move_to_submenu"))
	}
}

func TestSearchKeyboardArrowScrollsIntoView(t *testing.T) {
	// Seed 35 apps matching "Item" so Search VirtualList overflows the 640px viewport!
	apps := make([]model.AppEntry, 35)
	for i := 0; i < 35; i++ {
		apps[i] = model.AppEntry{
			AppID:       fmt.Sprintf("app:win:scroll-%02d", i),
			DisplayName: fmt.Sprintf("Item App %02d", i),
			Origin:      model.AppOriginWindows,
			SourceKind:  model.AppSourceSystem,
			LaunchTarget: model.LaunchTarget{
				Kind:       model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{Path: fmt.Sprintf(`C:\Apps\item%02d.exe`, i)},
			},
		}
	}
	desk := &stubDesktop{apps: apps}
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              desk,
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); core.Close() })
	core.Start(ctx)

	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "Item"})

	waitForCond(t, tt, "35 search results rendered", func() bool {
		// A queued core snapshot is not yet a rendered selection. Send
		// keys only after the list and input share the new query.
		vm := lui.vm.Peek()
		return vm.Scope == model.ScopeApps && vm.RawQuery == "Item" && len(vm.FlatResults) >= 35 && lui.listState.List != nil
	})
	tt.Frame()
	initFirst, _ := lui.listState.List.Visible()

	// Press Down arrow key 25 times -> SelectedResultID advances to index 25 AND VirtualList MUST scroll!
	for i := 0; i < 25; i++ {
		if !lui.handleSearchTextKey(ui.TextKey{Key: ui.KeyDown}) {
			t.Fatalf("Down key %d was not handled", i)
		}
		wantID := core.Snapshot().FlatResults[i+1].ResultID
		waitForCond(t, tt, fmt.Sprintf("selection moved to %d", i+1), func() bool {
			return core.Snapshot().SelectedResultID == wantID
		})
		tt.Frame()
	}

	waitForCond(t, tt, "VirtualList scrolled down to keep index 25 visible", func() bool {
		first, last := lui.listState.List.Visible()
		return first > initFirst && 25 >= first && 25 <= last
	})
}

func TestConfigurableActionShortcutsDynamicDispatch(t *testing.T) {
	core := newTestCore(t)
	lui := NewLauncherUI(core, HostHooks{})
	t.Cleanup(lui.Close)
	tt := ui.NewTester(lui.Render, 920, 640)
	t.Cleanup(tt.Close)

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	tt.Frame()

	// Rebind scope_files from Ctrl+3 -> Ctrl+K and dispatch via dynamic shortcut lookup!
	custom := model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+K"}
	_ = core.DispatchSync(appcore.Action{
		Type:          appcore.ActionSetActionShortcut,
		ShortcutID:    model.ShortcutScopeFiles,
		HotkeyBinding: &custom,
	})
	waitForCond(t, tt, "UI ViewModel synced with ActionShortcuts Ctrl+K", func() bool {
		vm := lui.vm.Peek()
		return vm != nil &&
			vm.ActiveView == appcore.ViewLauncher &&
			vm.ActionShortcuts[model.ShortcutScopeFiles].Combo == "Ctrl+K"
	})
	if !lui.tryDispatchActionShortcut(ui.Ctrl, ui.KeyK) {
		t.Fatalf("expected custom Ctrl+K shortcut to dispatch scope_files")
	}
	waitForCond(t, tt, "scope switched to files via custom shortcut", func() bool {
		vm := lui.vm.Peek()
		return core.Snapshot().Scope == model.ScopeFiles && vm != nil && vm.Scope == model.ScopeFiles
	})

	// Reset defaults -> Ctrl+3 restores scope_files
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionResetActionShortcuts})
	waitForCond(t, tt, "UI ViewModel synced with default Ctrl+3", func() bool {
		vm := lui.vm.Peek()
		return core.Snapshot().ActionShortcuts[model.ShortcutScopeFiles].Combo == "Ctrl+3" &&
			vm != nil && vm.ActionShortcuts[model.ShortcutScopeFiles].Combo == "Ctrl+3"
	})
}

func TestLiquidGlassSlider(t *testing.T) {
	for _, mode := range []ThemeMode{ThemeLight, ThemeDark} {
		_, _, spec := BuildDeziroKit(AppearancePrefs{
			ThemeMode: mode, Material: model.MaterialLiquidGlass, OpacitySet: true,
		}, mode == ThemeDark)
		if spec.CanvasBgForOpacity(0).A != 0 || spec.CanvasBgForOpacity(1).A != 255 {
			t.Fatalf("%v: endpoints should be clear and opaque", mode)
		}
		ref := spec.kit.DesktopWindow(true).Fill
		if def := spec.CanvasBgForOpacity(model.DefaultGlassOpacity); def != recipeColor(ref) {
			t.Fatalf("%v: default tint %v differs from recipe %v", mode, def, ref)
		}
		for i := 0; i <= 100; i++ {
			got := spec.CanvasBgForOpacity(float64(i) / 100)
			if int(got.A) != (255*i+50)/100 || i > 0 && (got.R != ref[0] || got.G != ref[1] || got.B != ref[2]) {
				t.Fatalf("%v: expected a single recipe tint at %d%%, got %v", mode, i, got)
			}
		}
	}
}

func focusedAccessID(tt *ui.Tester) uint64 {
	for _, node := range tt.AccessAll() {
		if node.Focused {
			return node.ID
		}
	}
	return 0
}

func TestTabSwitchesLauncherAndCanRestoreFocusTraversal(t *testing.T) {
	core := newTestCore(t)
	l := NewLauncherUI(core, HostHooks{})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	waitSurface := func(surface model.SurfaceMode) {
		t.Helper()
		waitForCond(t, tt, string(surface), func() bool {
			vm := l.vm.Peek()
			return vm.ActiveView == appcore.ViewLauncher && vm.Surface == surface
		})
		tt.Frame()
	}
	waitSurface(model.SurfaceSearch)
	tt.KeyPress(0, ui.KeyTab)
	waitSurface(model.SurfaceLaunchpad)
	tt.KeyPress(0, ui.KeyTab)
	waitSurface(model.SurfaceSearch)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCommandMode})
	waitForCond(t, tt, "commands", func() bool { return l.vm.Peek().CommandPage })
	tt.Frame()
	for range 2 {
		before := focusedAccessID(tt)
		tt.KeyPress(0, ui.KeyTab)
		tt.KeyRelease(0, ui.KeyTab)
		tt.Frame()
		vm := core.Snapshot()
		if !vm.CommandPage || vm.Surface != model.SurfaceSearch || focusedAccessID(tt) == before {
			t.Fatal("Tab should move focus inside Commands")
		}
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCommandMode})
	waitForCond(t, tt, "exit commands", func() bool { return !l.vm.Peek().CommandPage })
	app := core.Snapshot().Config.Appearance
	app.TabFocusNavigation = true
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &app})
	waitForCond(t, tt, "disable tab switch", func() bool { return l.vm.Peek().Config.Appearance.TabFocusNavigation })
	tt.Frame()
	before := focusedAccessID(tt)
	tt.KeyPress(0, ui.KeyTab)
	tt.Frame()
	if focusedAccessID(tt) == before || core.Snapshot().Surface != model.SurfaceSearch {
		t.Fatal("Tab did not resume focus navigation")
	}
}

func TestConfiguredFontDensityAndRendering(t *testing.T) {
	var vm appcore.ViewModel
	vm.Config.Appearance = persistence.DefaultConfig().Appearance
	vm.LaunchpadIconSize = 40
	vm.LaunchpadLabelMaxChars = 12
	cols, rows, w, h := configuredGridDims(920, 640, vm)
	vm.Config.Appearance.Density = "compact"
	cc, rr, cw, ch := configuredGridDims(920, 640, vm)
	if cc*rr <= cols*rows || cw >= w || ch >= h {
		t.Fatalf("compact layout unchanged: %dx%d -> %dx%d", cols, rows, cc, rr)
	}
	prefs := AppearancePrefs{Material: model.MaterialLiquidGlass, FontSize: 18, LowPerformance: true}
	_, mat := BuildMaterialKit(prefs, false)
	if mat.Tokens.FontSize != 18 || mat.UseGlass || mat.Tokens.TransitionMs != 0 {
		t.Fatal("low-performance material retained expensive effects or lost font size")
	}
}

func TestLiquidGlassNeverRequestsSystemBlur(t *testing.T) {
	core := newTestCore(t)
	calls := 0
	l := NewLauncherUI(core, HostHooks{OnMaterialChanged: func(m model.ThemeMaterial, blur bool) {
		if m == model.MaterialLiquidGlass && blur {
			t.Error("liquid glass requested native blur")
		}
		calls++
	}})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialLiquidGlass})
	waitForCond(t, tt, "material", func() bool { return l.lastAppliedMaterial == model.MaterialLiquidGlass })
	start := calls
	for _, opacity := range []float64{0, 0.02, 0.5, 0.7, 1, 0.7} {
		if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: opacity}); err != nil {
			t.Fatal(err)
		}
		waitForCond(t, tt, fmt.Sprintf("opacity %v", opacity), func() bool { return l.lastAppliedOpacity == opacity })
		// A snapshot may reach the view one frame before the next value.
		// Starting a slider timer here can write stale opacity back to the core.
		if got := l.setOpacityPctSig.Peek(); got != opacity*100 || l.sliderGuarded("opacity") {
			t.Fatalf("applying %v started a user edit or left slider at %v", opacity, got)
		}
		if l.lastSystemBlur {
			t.Fatalf("native backdrop for opacity %v", opacity)
		}
	}
	if calls != start {
		t.Fatalf("glass slider changed native effects %d times", calls-start)
	}
	a := core.Snapshot().Config.Appearance
	a.LowPerformance = true
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &a})
	waitForCond(t, tt, "low performance", func() bool { return l.vm.Peek().Config.ReduceEffects() && !l.lastSystemBlur })
}

func TestNextPagePrefetchDecodesOnceAcrossSizes(t *testing.T) {
	l := NewLauncherUI(newTestCore(t), HostHooks{})
	defer l.Close()
	item := model.SearchItem{Kind: model.ItemKindApp, AppID: "prefetch-fixture", IconRef: "fixture.png"}
	page := appcore.LaunchpadViewModel{TotalPages: 2, AllGridItems: []appcore.LaunchpadGridItem{
		{Page: 1, App: &appcore.AppItemView{SearchItem: item}},
	}}
	// Hold the background worker. A cached PNG must never decode on the UI path.
	l.prefetchSlot <- struct{}{}
	l.prefetchPage(page)
	if l.textures.Bytes() != 0 {
		t.Fatal("next page decoded synchronously")
	}
	<-l.prefetchSlot
	deadline := time.Now().Add(2 * time.Second)
	for l.textures.Bytes() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	small := l.resolveItemIcon(item, 18)
	if small == nil || l.resolveItemIcon(item, 48) != small {
		t.Fatal("first page switch or folder rendering missed predecoded texture")
	}
}

func TestNTFSStartupDialog(t *testing.T) {
	for _, choice := range []string{"否，普通权限", "是，启用加速", "escape", "enter"} {
		t.Run(choice, func(t *testing.T) {
			paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			desk := &stubDesktop{}
			core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: desk, NeedsNTFSConsent: func(context.Context) bool { return true }})
			if err != nil {
				t.Fatal(err)
			}
			core.Start(t.Context())
			defer core.Close()
			_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangZhCN})
			l := NewLauncherUI(core, HostHooks{})
			defer l.Close()
			tt := ui.NewTester(l.Render, 920, 640)
			defer tt.Close()
			l.NotifyShown()
			waitForText(t, tt, "要启用 NTFS 加速吗？")
			if !l.HasActiveOverlay() || desk.elevations.Load() != 0 {
				t.Fatal("prompt missing or UAC started early")
			}
			if choice == "enter" {
				tt.KeyPress(0, ui.KeyEnter)
			} else if choice == "escape" {
				tt.KeyPress(0, ui.KeyEscape)
			} else if err := tt.Click(choice); err != nil {
				t.Fatal(err)
			}
			want := int32(0)
			if choice == "是，启用加速" {
				want = 1
			}
			waitForCond(t, tt, "close NTFS consent", func() bool {
				return core.Snapshot().Modal == appcore.ModalNone && !tt.HasText("要启用 NTFS 加速吗？") && desk.elevations.Load() == want
			})
		})
	}
}
