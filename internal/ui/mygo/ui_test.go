package mygoui

import (
	"context"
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
func (s *stubDesktop) LaunchNTFSHelperElevated(string) error                    { return nil }
func (s *stubDesktop) TrimWorkingSet() error                                    { return nil }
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
		lui.OpenContextMenuFor("res:" + snap.FlatResults[0].ResultID)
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
	waitForText(t, tt, "v0.1.2")
	if tt.HasText("vv0.1.2") {
		t.Fatalf("UpdateVersionRow must NEVER render double-v vv0.1.2")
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
