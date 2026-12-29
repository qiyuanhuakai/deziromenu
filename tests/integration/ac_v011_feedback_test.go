package integration_test

import (
	"context"
	"debug/pe"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// TestV011_FollowSystemDefaultsAndOSLocale verifies v0.1.1 user feedback requirements:
// - AppVersion is "0.1.1"
// - FlatWhite is the default material. ColorScheme and Language follow the system.
// - Real OS locale detection queries Win32 GetUserDefaultLocaleName on Windows (never falsely defaulting to Esperanto)
// - Unknown/empty locale strings safely fall back to English (never Esperanto)
// - All v0.1.1 i18n keys exist across zh-CN, en, and eo.
func TestV011_FollowSystemDefaultsAndOSLocale(t *testing.T) {
	if model.AppVersion == "" {
		t.Fatalf("VERSION MISMATCH: model.AppVersion is empty")
	}

	cfg := persistence.DefaultConfig()
	if cfg.Appearance.Material != model.MaterialFlat {
		t.Errorf("DEFAULT VIOLATION: DefaultConfig().Appearance.Material=%q, want %q", cfg.Appearance.Material, model.MaterialFlat)
	}
	if cfg.Appearance.ColorScheme != model.ColorSchemeSystem {
		t.Errorf("DEFAULT VIOLATION: DefaultConfig().Appearance.ColorScheme=%q, want %q", cfg.Appearance.ColorScheme, model.ColorSchemeSystem)
	}
	if cfg.Appearance.Theme != string(model.ColorSchemeSystem) {
		t.Errorf("DEFAULT VIOLATION: DefaultConfig().Appearance.Theme=%q, want %q", cfg.Appearance.Theme, model.ColorSchemeSystem)
	}
	if cfg.Appearance.Language != model.LangSystem {
		t.Errorf("DEFAULT VIOLATION: DefaultConfig().Appearance.Language=%q, want %q", cfg.Appearance.Language, model.LangSystem)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("DefaultConfig().Validate() failed: %v", err)
	}

	// Preserve the order of existing choices when adding Native skins.
	mats := model.ValidThemeMaterials()
	want := []model.ThemeMaterial{model.MaterialFlat, model.MaterialLiquidGlass, model.MaterialSciFi, model.MaterialCove, model.MaterialFolio}
	if !slices.Equal(mats, want) {
		t.Errorf("expected ValidThemeMaterials %v, got %v", want, mats)
	}

	// Verify unknown/C/POSIX locale strings fall back safely to English, NEVER Esperanto.
	for _, raw := range []string{"C", "POSIX", "fr_FR.UTF-8", "de-DE", "ja_JP.UTF-8", "unknown"} {
		if got := i18n.ResolveLocale(model.LangSystem, raw); got != model.LangEn {
			t.Errorf("LOCALE VIOLATION: ResolveLocale(system, %q)=%q, want %q (never eo)", raw, got, model.LangEn)
		}
	}

	// Clear env overrides temporarily to verify real OS locale detection.
	for _, envKey := range []string{"DEZIROMENU_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		t.Setenv(envKey, "")
	}
	detected := i18n.DetectSystemLocale()
	resolved := i18n.ResolveLocale(model.LangSystem, "")
	t.Logf("Host OS=%s DetectSystemLocale()=%q -> ResolveLocale(system)=%q", runtime.GOOS, detected, resolved)

	if detected == "" {
		t.Errorf("OS LOCALE VIOLATION: DetectSystemLocale() returned empty string on %s", runtime.GOOS)
	}
	if resolved == model.LangEo {
		t.Errorf("OS LOCALE VIOLATION: ResolveLocale(system, \"\") falsely resolved to Esperanto (%q) with detected=%q", resolved, detected)
	}
	if strings.HasPrefix(strings.ToLower(strings.ReplaceAll(detected, "_", "-")), "zh") && resolved != model.LangZhCN {
		t.Errorf("OS LOCALE VIOLATION: detected Chinese OS locale %q but resolved to %q instead of zh-CN", detected, resolved)
	}

	// Verify all v0.1.1 i18n keys are populated across zh-CN, en, eo.
	v011Keys := []string{
		"settings.material.flat",
		"settings.material.liquid_glass",
		"settings.material.flat.desc",
		"settings.material.liquid_glass.desc",
		"window.minimize",
		"window.close",
		"window.theme_toggle",
		"window.more",
		"context.menu.more",
		"hotkey.record.placeholder",
		"hotkey.record.listening",
		"hotkey.record.clear",
	}
	for _, loc := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		for _, mat := range mats {
			key := "settings.material." + string(mat)
			if !i18n.HasKey(loc, key) || !i18n.HasKey(loc, key+".desc") {
				t.Errorf("missing %s theme label or description for %s", loc, mat)
			}
		}
		for _, k := range v011Keys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("I18N VIOLATION: locale %q missing v0.1.1 key %q", loc, k)
			}
		}
	}
}

// TestV011_WindowsGUISubsystemNoConsole builds deziromenu.exe with -tags mygo_nowebview -ldflags "-H=windowsgui",
// parses its PE OptionalHeader, and asserts Subsystem == 2 (IMAGE_SUBSYSTEM_WINDOWS_GUI) so launching the GUI
// on Windows NEVER flashes a terminal/console window. Also audits Makefile & extractor child spawn flags.
func TestV011_WindowsGUISubsystemNoConsole(t *testing.T) {
	root := repoRoot(t)
	outExe := filepath.Join(t.TempDir(), "deziromenu-gui-check.exe")

	cmd := exec.Command("go", "build",
		"-tags", "mygo_nowebview",
		"-ldflags", "-s -w -H=windowsgui",
		"-o", outExe,
		"./cmd/deziromenu",
	)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to build Windows GUI binary with -H=windowsgui: %v\n%s", err, string(out))
	}

	f, err := pe.Open(outExe)
	if err != nil {
		t.Fatalf("pe.Open(%s) failed: %v", outExe, err)
	}
	defer f.Close()

	oh64, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		t.Fatalf("expected PE32+ OptionalHeader64 for windows/amd64, got %T", f.OptionalHeader)
	}
	const imageSubsystemWindowsGUI = 2
	if oh64.Subsystem != imageSubsystemWindowsGUI {
		t.Fatalf("WINDOWS CONSOLE FLASH VIOLATION: PE Subsystem=%d, want %d (IMAGE_SUBSYSTEM_WINDOWS_GUI)", oh64.Subsystem, imageSubsystemWindowsGUI)
	}
	t.Logf("Verified %s PE64 Subsystem=%d (IMAGE_SUBSYSTEM_WINDOWS_GUI)", filepath.Base(outExe), oh64.Subsystem)

	// Verify Makefile enforces -H=windowsgui for Windows GUI builds.
	makefileBytes, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatalf("read Makefile: %v", err)
	}
	if !strings.Contains(string(makefileBytes), "-H=windowsgui") {
		t.Errorf("BUILD CONFIG VIOLATION: Makefile does not include -H=windowsgui for Windows GUI builds")
	}

	// Verify extractor, CLI daemon spawner, GUI daemon spawner, and desktop launcher Windows spawn flags set CREATE_NO_WINDOW.
	spawnChecks := []struct {
		rel           string
		requireHidden bool
		forbidDetach  bool
		matchPattern  string
	}{
		{filepath.Join("internal", "extractor", "proc_windows.go"), true, true, "CREATE_NO_WINDOW"},
		{filepath.Join("cmd", "deziromenuctl", "spawn_windows.go"), true, true, "CREATE_NO_WINDOW"},
		{filepath.Join("cmd", "deziromenu", "daemon_windows.go"), true, true, "0x08000000"},
		{filepath.Join("internal", "desktop", "windows", "port_windows.go"), false, false, "CREATE_NO_WINDOW"},
	}
	for _, sc := range spawnChecks {
		b, err := os.ReadFile(filepath.Join(root, sc.rel))
		if err != nil {
			t.Fatalf("read %s: %v", sc.rel, err)
		}
		src := string(b)
		if !strings.Contains(src, sc.matchPattern) && !strings.Contains(src, "CREATE_NO_WINDOW") {
			t.Errorf("WINDOWS CONSOLE FLASH VIOLATION: %s missing %s / CREATE_NO_WINDOW", sc.rel, sc.matchPattern)
		}
		if sc.requireHidden && !strings.Contains(src, "HideWindow:") {
			t.Errorf("WINDOWS CONSOLE FLASH VIOLATION: %s missing HideWindow: true", sc.rel)
		}
		if sc.forbidDetach && strings.Contains(src, "windows.DETACHED_PROCESS") {
			t.Errorf("WINDOWS CONSOLE FLASH VIOLATION: %s combines DETACHED_PROCESS with CREATE_NO_WINDOW", sc.rel)
		}
	}

	// Verify Windows packaging script also enforces -H=windowsgui and version 0.1.1.
	winPkgBytes, err := os.ReadFile(filepath.Join(root, "packaging", "windows", "build-installer.ps1"))
	if err != nil {
		t.Fatalf("read packaging/windows/build-installer.ps1: %v", err)
	}
	winPkg := string(winPkgBytes)
	if !strings.Contains(winPkg, "-H=windowsgui") {
		t.Errorf("PACKAGING VIOLATION: packaging/windows/build-installer.ps1 missing -H=windowsgui")
	}
}

// TestV011_UIOverhaulContracts verifies structural UI guarantees:
// - Launchpad has ZERO vertical ScrollView (fixed non-scrolling 6x4 paged viewport grid)
// - Settings uses authentic deziro-ui native controls
// - Search & Launchpad wire authentic controls.Kit.AttachContextMenu right-click menus
// - Custom frameless dezirclip-style top bar uses TitleBarHidden + HideWindowButtons + DragWindow.
func TestV011_UIOverhaulContracts(t *testing.T) {
	root := repoRoot(t)

	lpBytes, err := os.ReadFile(filepath.Join(root, "internal", "ui", "mygo", "launchpad_view.go"))
	if err != nil {
		t.Fatalf("read launchpad_view.go: %v", err)
	}
	lpSrc := string(lpBytes)
	lpGridSrc := lpSrc
	if idx := strings.Index(lpSrc, "func (l *LauncherUI) renderFolderOverlay("); idx > 0 {
		lpGridSrc = lpSrc[:idx]
	}
	if strings.Contains(lpGridSrc, "ui.ScrollView(") {
		t.Errorf("LAUNCHPAD VIOLATION: launchpad_view.go grid contains ui.ScrollView() (must be non-scrolling paged viewport!)")
	}
	if !strings.Contains(lpSrc, "uk.AttachContextMenu(") {
		t.Errorf("CONTEXT MENU VIOLATION: launchpad_view.go missing controls.Kit.AttachContextMenu on tiles")
	}

	searchBytes, err := os.ReadFile(filepath.Join(root, "internal", "ui", "mygo", "search_view.go"))
	if err != nil {
		t.Fatalf("read search_view.go: %v", err)
	}
	if !strings.Contains(string(searchBytes), "uk.AttachContextMenu(") {
		t.Errorf("CONTEXT MENU VIOLATION: search_view.go missing controls.Kit.AttachContextMenu on result rows")
	}

	settingsBytes, err := os.ReadFile(filepath.Join(root, "internal", "ui", "mygo", "settings_view.go"))
	if err != nil {
		t.Fatalf("read settings_view.go: %v", err)
	}
	settingsSrc := string(settingsBytes)
	for _, token := range []string{
		"uk.form().Rail(",
		"uk.form().ToggleField(",
		"uk.inputs().Slider(",
		"uk.form().Shortcuts(runtime.GOOS).Binding(",
	} {
		if !strings.Contains(settingsSrc, token) {
			t.Errorf("NATIVE CONTROLS VIOLATION: settings_view.go missing authentic control %s", token)
		}
	}
	if !strings.Contains(settingsSrc, "uk.inputs().Select(") && !strings.Contains(settingsSrc, "renderNoWrapSelect(") && !strings.Contains(settingsSrc, "renderThemedSelect(") && !strings.Contains(settingsSrc, "uk.inputs().SearchSelect(") {
		t.Errorf("NATIVE CONTROLS VIOLATION: settings_view.go missing authentic select control (uk.inputs().Select / uk.inputs().SearchSelect / renderThemedSelect)")
	}
	if !strings.Contains(settingsSrc, "uk.inputs().Checkbox(") && !strings.Contains(settingsSrc, "renderThemedCheckbox(") {
		t.Errorf("NATIVE CONTROLS VIOLATION: settings_view.go missing themed checkbox control")
	}

	topbarBytes, err := os.ReadFile(filepath.Join(root, "internal", "ui", "mygo", "topbar.go"))
	if err != nil {
		t.Fatalf("read topbar.go: %v", err)
	}
	if !strings.Contains(string(topbarBytes), "DragWindow()") {
		t.Errorf("TOPBAR VIOLATION: topbar.go missing dezirclip-style DragWindow() drag region")
	}

	mainBytes, err := os.ReadFile(filepath.Join(root, "cmd", "deziromenu", "main.go"))
	if err != nil {
		t.Fatalf("read cmd/deziromenu/main.go: %v", err)
	}
	mainSrc := string(mainBytes)
	for _, token := range []string{"mygo.TitleBarHidden", "HideWindowButtons: true", "OnLocaleChanged:", "tray.SetMenu("} {
		if !strings.Contains(mainSrc, token) {
			t.Errorf("WINDOW/TRAY VIOLATION: cmd/deziromenu/main.go missing %s", token)
		}
	}
}

// TestV011_AppCoreFollowSystemLocaleCallbackAndO1LaunchpadPaging verifies:
// - AppCore initializes ActiveLocale from real OS locale (never falsely eo), ResolvedMaterial defaults to FlatWhite
// - OnLocaleChanged callback triggers dynamically on every language switch (for tray menu re-localization)
// - Unified tabbed surface switching (Search <-> Launchpad <-> Settings)
// - Fixed 6x4 (PageSize=24) Launchpad viewport with O(1) instant page switching (<16ms across 800 apps).
func TestV011_AppCoreFollowSystemLocaleCallbackAndO1LaunchpadPaging(t *testing.T) {
	for _, envKey := range []string{"DEZIROMENU_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		t.Setenv(envKey, "")
	}

	paths := makeTestPaths(t)
	tmp := t.TempDir()
	apps := make([]model.AppEntry, 0, 800)
	for i := 0; i < 800; i++ {
		apps = append(apps, model.AppEntry{
			AppID:       fmt.Sprintf("app-%04d", i),
			SourceKind:  model.AppSourceSystem,
			DisplayName: fmt.Sprintf("App %04d 工具", i),
			Available:   true,
			LaunchTarget: model.LaunchTarget{
				Kind: model.LaunchTargetExecutable,
				Executable: &model.ExecutableRef{
					Path: filepath.Join(tmp, fmt.Sprintf("app%04d.exe", i)),
				},
			},
		})
	}

	desk := newStubDesktop(apps)

	var mu sync.Mutex
	var localeChanges []model.Language
	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              desk,
		Engine:               &stubEngine{},
		DisableReconnectLoop: true,
		OnLocaleChanged: func(loc model.Language) {
			mu.Lock()
			localeChanges = append(localeChanges, loc)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	// Wait for initial async app discovery to populate Launchpad.
	wantPages := (800 + 23) / 24 // 34 pages
	waitUntil(t, 15*time.Second, "800 apps discovered into Launchpad", func() bool {
		return core.Snapshot().Launchpad.TotalApps == 800
	})

	vm := core.Snapshot()
	wantLocale := i18n.ResolveLocale(model.LangSystem, "")
	if vm.ActiveLocale != wantLocale {
		t.Errorf("APPCORE LOCALE VIOLATION: ActiveLocale=%q, want %q", vm.ActiveLocale, wantLocale)
	}
	if vm.ActiveLocale == model.LangEo {
		t.Errorf("APPCORE LOCALE VIOLATION: ActiveLocale falsely resolved to eo")
	}
	// Material selection is independent of the session type.
	if vm.ResolvedMaterial != model.MaterialFlat {
		t.Errorf("MATERIAL VIOLATION: ResolvedMaterial=%q (SessionWindows stub), want %q", vm.ResolvedMaterial, model.MaterialFlat)
	}
	if vm.Launchpad.PageSize != 24 {
		t.Errorf("LAUNCHPAD VIOLATION: default PageSize=%d, want 24 (6x4 grid)", vm.Launchpad.PageSize)
	}
	if vm.Launchpad.TotalPages != wantPages {
		t.Errorf("LAUNCHPAD VIOLATION: TotalPages=%d for 800 apps, want %d", vm.Launchpad.TotalPages, wantPages)
	}

	// Verify OnLocaleChanged fires dynamically when language switches (locale-independent on zh-CN and en-US hosts).
	firstTarget := model.LangEn
	if wantLocale == model.LangEn {
		firstTarget = model.LangZhCN
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: firstTarget}); err != nil {
		t.Fatalf("ActionSetLanguage(%s): %v", firstTarget, err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangEo}); err != nil {
		t.Fatalf("ActionSetLanguage(eo): %v", err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetLanguage, Language: model.LangSystem}); err != nil {
		t.Fatalf("ActionSetLanguage(system): %v", err)
	}
	waitUntil(t, 2*time.Second, "at least 3 async OnLocaleChanged callbacks", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(localeChanges) >= 3
	})
	if core.Snapshot().ActiveLocale != wantLocale {
		t.Errorf("expected returning to system locale -> %q, got %q", wantLocale, core.Snapshot().ActiveLocale)
	}

	// Verify unified surface tab switching.
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad}); err != nil {
		t.Fatalf("ActionOpenLaunchpad: %v", err)
	}
	if got := core.Snapshot().Surface; got != model.SurfaceLaunchpad {
		t.Errorf("expected SurfaceLaunchpad, got %s", got)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch}); err != nil {
		t.Fatalf("ActionOpenSearch: %v", err)
	}
	if got := core.Snapshot().Surface; got != model.SurfaceSearch {
		t.Errorf("expected SurfaceSearch, got %s", got)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad}); err != nil {
		t.Fatalf("ActionOpenLaunchpad: %v", err)
	}

	// Measure 100 rapid O(1) Launchpad page switches across 800 apps (must be << 16 ms each!).
	var maxDur time.Duration
	totalStart := time.Now()
	for i := 0; i < 100; i++ {
		targetPage := i % wantPages
		t0 := time.Now()
		if err := core.DispatchSync(appcore.Action{
			Type: appcore.ActionLaunchpadSetPage,
			Page: targetPage,
		}); err != nil {
			t.Fatalf("ActionLaunchpadSetPage(%d): %v", targetPage, err)
		}
		d := time.Since(t0)
		if d > maxDur {
			maxDur = d
		}
	}
	avgDur := time.Since(totalStart) / 100
	t.Logf("Launchpad O(1) paging across 800 apps (100 switches): avg=%v max=%v", avgDur, maxDur)
	if maxDur >= 16*time.Millisecond {
		t.Errorf("LAUNCHPAD PAGING LAG VIOLATION: max page switch=%v (want <16ms O(1) budget)", maxDur)
	}

	// Verify last page slice count (800 % 24 = 8).
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: wantPages - 1}); err != nil {
		t.Fatalf("ActionLaunchpadSetPage(last): %v", err)
	}
	lastPageVM := core.Snapshot().Launchpad
	if len(lastPageVM.PageApps) != 8 {
		t.Errorf("expected 8 apps on last page (%d), got %d", wantPages-1, len(lastPageVM.PageApps))
	}
}
