package mygoui

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

type stubDesktop struct {
	apps []model.AppEntry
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
func (s *stubDesktop) LaunchApp(context.Context, model.AppEntry) error { return nil }
func (s *stubDesktop) OpenPath(context.Context, string, []byte) error  { return nil }
func (s *stubDesktop) RevealPath(context.Context, string, []byte) (desktop.RevealResult, error) {
	return desktop.RevealResult{SelectedInManager: true}, nil
}
func (s *stubDesktop) CopyText(context.Context, string) error { return nil }
func (s *stubDesktop) GetIcon(context.Context, desktop.IconRequest) (desktop.IconData, error) {
	return desktop.IconData{}, nil
}
func (s *stubDesktop) IconCached(desktop.IconRequest) (desktop.IconData, bool) {
	return desktop.IconData{}, false
}
func (s *stubDesktop) StartHotkeyCapture(model.HotkeyTrigger, int, func(model.HotkeyBinding), func()) error {
	return nil
}
func (s *stubDesktop) StopHotkeyCapture()                                       {}
func (s *stubDesktop) PickFile(string, []string) (string, error)                { return "", nil }
func (s *stubDesktop) SaveFile(string, string) (string, error)                  { return "", nil }
func (s *stubDesktop) LaunchNTFSHelperElevated(string) error { return nil }
func (s *stubDesktop) TrimWorkingSet() error                 { return nil }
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
func (s *stubDesktop) Close() error                                { return nil }
func (s *stubDesktop) AutostartEnabled(context.Context) (bool, error) { return false, nil }
func (s *stubDesktop) SetAutostart(context.Context, bool) error    { return nil }
func (s *stubDesktop) DefaultSearchRoots(context.Context) []desktop.SuggestedRoot {
	return []desktop.SuggestedRoot{{Label: "Documents", NativePath: `C:\Users\demo\Documents`, Recommended: true}}
}
func (s *stubDesktop) SystemTheme(context.Context) string { return "light" }
func (s *stubDesktop) DispatchMain(fn func())             { fn() }

func newTestCore(t *testing.T) *appcore.Core {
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
	core, err := appcore.New(appcore.CoreOptions{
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
		OnMaterialChanged: func(m model.ThemeMaterial) { lastMaterial = m },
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

	// 1. Initial onboarding view shows localized setup steps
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
	if acc := tt.Access(); acc == nil || len(acc.Nodes) == 0 {
		t.Fatalf("expected non-empty accessibility tree")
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

	// 3. Search renders matched app in VirtualList & right-click uikit context menu works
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

	// 5. Switch materials & verify OnMaterialChanged fires across all 4 materials
	for _, mat := range []model.ThemeMaterial{model.MaterialFlat, model.MaterialMica, model.MaterialAcrylic, model.MaterialLiquidGlass} {
		if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: mat}); err != nil {
			t.Fatalf("SetMaterial %s: %v", mat, err)
		}
		target := mat
		waitForCond(t, tt, "OnMaterialChanged("+string(target)+")", func() bool {
			return lastMaterial == target
		})
	}

	// 6. Settings View with uikit SettingsRail + Select + HotkeyRecorder (clean labels, NO 已生效, NO vv0.1.2) + live i18n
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
	waitForText(t, tt, "低内存模式")

	lui.SetSettingsTab("sources")
	waitForText(t, tt, "Windows NTFS 元数据加速助手")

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
	waitForText(t, tt, "低内存模式")

	// Scroll down inside the right Settings ScrollView (x=500, y=240)
	tt.Scroll(ui.Point{X: 500, Y: 240}, 0, 180)
	tt.Frame()

	// Toggle LowMemory.Enabled via persistent signal (simulating switch click) -> ScrollView must NOT remount/jump!
	before := lui.shellKey.Peek()
	lui.setLMEnabledSig.Set(true)
	waitForCond(t, tt, "LowMemory.Enabled propagated", func() bool {
		return core.Snapshot().LowMemory.Enabled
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
		return len(core.Snapshot().FlatResults) == 45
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
	waitForText(t, tt, "启用正文内容索引")
	waitForText(t, tt, "HTML / HTM")
	waitForText(t, tt, "PDF")

	// Toggle "启用正文内容索引" ON and uncheck PDF & HTML -> verify live signal state & policy builder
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
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetMaterial, Material: model.MaterialAcrylic})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
	lui.SetSettingsTab("appearance")
	waitForText(t, tt, "窗口不透明度")

	// Verify Minimize button is REMOVED from top bar
	acc := tt.Access()
	for _, n := range acc.Nodes {
		if n.Label == "最小化" || n.Label == "Minimize" {
			t.Fatalf("top bar must NOT contain Minimize button, found accessible node %+v", n)
		}
	}

	// Verify dragging Opacity slider to 0% does NOT change shellKey (ZERO remount/freeze!) and paints alpha == 0!
	beforeKey := lui.shellKey.Peek()
	lui.setOpacityPctSig.Set(0)
	tt.Frame()
	if afterKey := lui.shellKey.Peek(); afterKey != beforeKey {
		t.Fatalf("dragging Opacity slider must NOT change shellKey (%q -> %q)", beforeKey, afterKey)
	}

	_, _, spec := BuildDeziroKit(AppearancePrefs{
		Material:   model.MaterialAcrylic,
		ThemeMode:  ThemeLight,
		Opacity:    0.0,
		OpacitySet: true,
	}, false)
	if spec.CanvasBg.A != 0 {
		t.Fatalf("at 0%% opacity, translucent MaterialSpec.CanvasBg.A must be 0, got %d", spec.CanvasBg.A)
	}

	// Wait for 150ms debounced async persistence to commit 0.00 to AppCore!
	waitForCond(t, tt, "debounced Opacity=0.00 persisted to AppCore", func() bool {
		return core.Snapshot().Opacity == 0.0
	})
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
	acc := tt.Access()
	closeCount := 0
	foundUngroup := false
	for _, n := range acc.Nodes {
		if n.Label == "解散文件夹" {
			foundUngroup = true
		}
		if n.Label == "关闭" {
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
		lui.setScaleSig.Set(0.85 + float64(i%45)*0.01)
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
		return snap.LaunchpadIconSize == 28+(99%37) && snap.LaunchpadLabelMaxChars == 6+(99%23)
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
		acc := tt.Access()
		if acc == nil || acc.Focus <= 0 {
			return false
		}
		for _, n := range acc.Nodes {
			if n.ID == acc.Focus && n.Label == "筛选应用…" {
				return true
			}
		}
		return false
	})
}

func TestAliasLabelTruncationAndLiquidGlassDistinctFromAcrylic(t *testing.T) {
	// Verify label truncation respects LaunchpadLabelMaxChars (default 12)
	if got := truncateLabelRunes("Administrative Tools", 12); got != "Administrat…" {
		t.Fatalf("truncateLabelRunes(12) = %q, want Administrat…", got)
	}
	if got := truncateLabelRunes("微信", 12); got != "微信" {
		t.Fatalf("short label should not truncate, got %q", got)
	}

	// Verify Liquid Glass vs Acrylic are visually distinct (clearer opacity, specular rim, elevated shadow, UseGlass vs UseFrostBlur)
	_, _, glassSpec := BuildDeziroKit(AppearancePrefs{
		Material:   model.MaterialLiquidGlass,
		ThemeMode:  ThemeLight,
		Opacity:    0.80,
		OpacitySet: true,
		FontFamily: "Inter",
	}, false)
	_, _, acrylicSpec := BuildDeziroKit(AppearancePrefs{
		Material:   model.MaterialAcrylic,
		ThemeMode:  ThemeLight,
		Opacity:    0.80,
		OpacitySet: true,
	}, false)
	if !glassSpec.UseGlass || glassSpec.UseFrostBlur {
		t.Fatalf("Liquid Glass must use glass.Glass (UseGlass=true, UseFrostBlur=false)")
	}
	if !acrylicSpec.UseFrostBlur || acrylicSpec.UseGlass {
		t.Fatalf("Acrylic must use frosted blur (UseFrostBlur=true, UseGlass=false)")
	}
	if glassSpec.SpecularRim.A == 0 {
		t.Fatalf("Liquid Glass must have luminous SpecularRim highlight")
	}
	if acrylicSpec.SpecularRim.A != 0 {
		t.Fatalf("Acrylic should remain matte without Liquid Glass SpecularRim")
	}
	if glassSpec.CanvasBg.A >= acrylicSpec.CanvasBg.A {
		t.Fatalf("Liquid Glass CanvasBg.A (%d) should be clearer than matte Acrylic (%d) at equal opacity", glassSpec.CanvasBg.A, acrylicSpec.CanvasBg.A)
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
	shortCols, shortRows, shortW := launchpadGridDims(40, 8)
	defCols, _, defW := launchpadGridDims(40, 12)
	longCols, longRows, longW := launchpadGridDims(40, 22)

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
		return len(core.Snapshot().FlatResults) >= 35 && lui.listState.List != nil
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
