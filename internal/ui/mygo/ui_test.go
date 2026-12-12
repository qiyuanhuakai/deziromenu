package mygoui

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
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
		BlurAvailable:             false,
		ClickOutsideHideSupported: true,
		FileRevealSupported:       true,
		HotkeyState:               model.HotkeyActive,
		HotkeyBinding:             "Alt+Space",
	}
}
func (s *stubDesktop) DiscoverApps(context.Context) ([]model.AppEntry, error) { return s.apps, nil }
func (s *stubDesktop) ValidateAppTarget(context.Context, model.AppEntry) (bool, string) {
	return true, ""
}
func (s *stubDesktop) ValidateFilePath(context.Context, string, []byte) (bool, string) {
	return true, ""
}
func (s *stubDesktop) LaunchApp(context.Context, model.AppEntry) error             { return nil }
func (s *stubDesktop) OpenPath(context.Context, string, []byte) error              { return nil }
func (s *stubDesktop) RevealPath(context.Context, string, []byte) (desktop.RevealResult, error) {
	return desktop.RevealResult{SelectedInManager: true}, nil
}
func (s *stubDesktop) CopyText(context.Context, string) error { return nil }
func (s *stubDesktop) GetIcon(context.Context, desktop.IconRequest) (desktop.IconData, error) {
	return desktop.IconData{}, nil
}
func (s *stubDesktop) IconCacheStats() desktop.IconCacheStats { return desktop.IconCacheStats{} }
func (s *stubDesktop) ReleaseHiddenCaches()                   {}
func (s *stubDesktop) RegisterHotkey(_ context.Context, acc string, _ func()) (desktop.HotkeyStatus, error) {
	return desktop.HotkeyStatus{State: model.HotkeyActive, Requested: acc, Bound: acc, CustomCommand: "deziromenu --show"}, nil
}
func (s *stubDesktop) UnregisterHotkey(context.Context) error { return nil }
func (s *stubDesktop) HotkeyStatus() desktop.HotkeyStatus {
	return desktop.HotkeyStatus{State: model.HotkeyActive, Requested: "Alt+Space", Bound: "Alt+Space", CustomCommand: "deziromenu --show"}
}
func (s *stubDesktop) CustomShortcutCommand() string             { return "deziromenu --show" }
func (s *stubDesktop) AutostartEnabled(context.Context) (bool, error) { return false, nil }
func (s *stubDesktop) SetAutostart(context.Context, bool) error  { return nil }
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

func TestLauncherUIViewsAndIMEGuard(t *testing.T) {
	core := newTestCore(t)
	hiddenCount := 0
	lui := NewLauncherUI(core, HostHooks{
		OnHidePanel: func() { hiddenCount++ },
	})
	t.Cleanup(lui.Close)

	tt := ui.NewTester(lui.Render, 780, 580)
	t.Cleanup(tt.Close)

	// 1. Initial onboarding view shows immediate app catalog & setup steps
	waitForText(t, tt, "欢迎使用 DeziroMenu")

	// Complete onboarding -> transitions to Main Launcher
	if err := core.DispatchSync(appcore.Action{
		Type:       appcore.ActionCompleteOnboarding,
		Onboarding: &appcore.OnboardingInput{},
	}); err != nil {
		t.Fatalf("CompleteOnboarding: %v", err)
	}

	// Verify ScopeAll explicitly displays "应用与文件名" (Spec §3.1)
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

	// 3. Search apps & render VirtualList
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "Code"}); err != nil {
		t.Fatalf("SetQuery: %v", err)
	}
	waitForText(t, tt, "Visual Studio Code")

	// 4. Switch to Settings View and verify exact 4 groups (Spec §3.4) + IDX-005 NTFS mode card
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings}); err != nil {
		t.Fatalf("SetView Settings: %v", err)
	}
	for _, grp := range []string{"1. 搜索位置与索引", "2. 启动与快捷键", "3. 外观与交互", "4. 历史与数据", "索引扫描模式与 NTFS 加速状态"} {
		waitForText(t, tt, grp)
	}

	// 5. Switch to Diagnostics View and verify IDX-005 helper status section
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics}); err != nil {
		t.Fatalf("SetView Diagnostics: %v", err)
	}
	waitForText(t, tt, "一键复制脱敏诊断")
	waitForText(t, tt, "NTFS 特权加速助手状态")

	// 6. Open Manual App Modal and confirm HasActiveOverlay prevents blur dismissal
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp}); err != nil {
		t.Fatalf("OpenModal AddApp: %v", err)
	}
	waitForText(t, tt, "手动添加应用")
	if !lui.HasActiveOverlay() {
		t.Fatalf("HasActiveOverlay must be true while modal is open")
	}
}
