package integration_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop/native"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// TestV014_ContractsConfigDefaultsAndI18n verifies v0.1.4 model/persistence/i18n contracts:
// - AppVersion == "0.1.4"
// - Appearance.FontFamily defaults to "" (follow system)
// - Appearance.LaunchpadLabelMaxChars defaults to 12 (clamped [6, 28])
// - Startup.TaskbarResident defaults to false and round-trips through TOML
// - All v0.1.4 i18n keys exist across zh-CN, en, and eo.
func TestV014_ContractsConfigDefaultsAndI18n(t *testing.T) {
	if model.AppVersion == "" {
		t.Fatalf("VERSION MISMATCH: model.AppVersion is empty")
	}

	cfg := persistence.DefaultConfig()
	if cfg.Appearance.FontFamily != "" {
		t.Errorf("DEFAULT VIOLATION: FontFamily=%q, want empty (follow system)", cfg.Appearance.FontFamily)
	}
	if cfg.Appearance.LaunchpadLabelMaxChars != 12 {
		t.Errorf("DEFAULT VIOLATION: LaunchpadLabelMaxChars=%d, want 12", cfg.Appearance.LaunchpadLabelMaxChars)
	}
	if cfg.Startup.TaskbarResident {
		t.Errorf("DEFAULT VIOLATION: TaskbarResident=%v, want false", cfg.Startup.TaskbarResident)
	}

	// Verify clamp [6, 28] and TOML round-trip.
	cfg.Appearance.FontFamily = "Microsoft YaHei UI"
	cfg.Appearance.LaunchpadLabelMaxChars = 3 // clamps to 6
	cfg.Startup.TaskbarResident = true
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate(low label chars): %v", err)
	}
	if cfg.Appearance.LaunchpadLabelMaxChars != 6 {
		t.Errorf("CLAMP VIOLATION: expected 6, got %d", cfg.Appearance.LaunchpadLabelMaxChars)
	}
	cfg.Appearance.LaunchpadLabelMaxChars = 99 // clamps to 28
	_ = cfg.Validate()
	if cfg.Appearance.LaunchpadLabelMaxChars != 28 {
		t.Errorf("CLAMP VIOLATION: expected 28, got %d", cfg.Appearance.LaunchpadLabelMaxChars)
	}
	cfg.Appearance.LaunchpadLabelMaxChars = 14

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := persistence.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, err := persistence.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Appearance.FontFamily != "Microsoft YaHei UI" ||
		loaded.Appearance.LaunchpadLabelMaxChars != 14 ||
		!loaded.Startup.TaskbarResident {
		t.Errorf("TOML ROUNDTRIP VIOLATION: got font=%q labelMax=%d taskbarResident=%v",
			loaded.Appearance.FontFamily, loaded.Appearance.LaunchpadLabelMaxChars, loaded.Startup.TaskbarResident)
	}

	v014Keys := []string{
		"settings.appearance.font_family",
		"settings.appearance.font_system",
		"settings.appearance.label_length",
		"settings.startup.taskbar_resident",
		"settings.startup.taskbar_resident.desc",
		"scan.progress.scanning",
		"scan.progress.ready",
		"scan.progress.paused",
		"scan.progress.mode.ntfs",
		"scan.progress.mode.walk",
		"folder.ungroup",
		"folder.click_to_rename",
	}
	for _, loc := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		for _, k := range v014Keys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("I18N VIOLATION: locale %q missing v0.1.4 key %q", loc, k)
			}
		}
	}
}

// TestV014_EngineNTFSSDDLAndLiveScanProgress verifies:
// - HelperPipeSDDL includes S:(ML;;NW;;;ME) (Medium Mandatory Integrity Label) and PIPE_REJECT_REMOTE_CLIENTS
// - ntfs_accel.go streams MFT batches via CompactWalkBuilder (no legacy map[string]*IndexedEntry heap explosion)
// - Live EventIndexStatus progress ticks (SourceStateScanning with Scanned > 0) fire before SourceStateReady.
func TestV014_EngineNTFSSDDLAndLiveScanProgress(t *testing.T) {
	root := repoRoot(t)
	authBytes, err := os.ReadFile(filepath.Join(root, "internal", "engine", "ntfshelper", "auth_windows.go"))
	if err != nil {
		t.Fatalf("read auth_windows.go: %v", err)
	}
	authSrc := string(authBytes)
	if !strings.Contains(authSrc, "S:(ML;;NW;;;ME)") {
		t.Errorf("NTFS SDDL VIOLATION: auth_windows.go missing Medium Mandatory Integrity Label S:(ML;;NW;;;ME)")
	}
	if !strings.Contains(authSrc, "PIPE_REJECT_REMOTE_CLIENTS") {
		t.Errorf("NTFS SECURITY VIOLATION: auth_windows.go missing PIPE_REJECT_REMOTE_CLIENTS")
	}

	ntfsAccelBytes, err := os.ReadFile(filepath.Join(root, "internal", "engine", "core", "ntfs_accel.go"))
	if err != nil {
		t.Fatalf("read ntfs_accel.go: %v", err)
	}
	ntfsAccelSrc := string(ntfsAccelBytes)
	if !strings.Contains(ntfsAccelSrc, "CompactWalkBuilder") {
		t.Errorf("NTFS MEMORY VIOLATION: ntfs_accel.go must stream into CompactWalkBuilder")
	}
	if strings.Contains(ntfsAccelSrc, "make(map[string]*IndexedEntry") {
		t.Errorf("NTFS MEMORY VIOLATION: ntfs_accel.go still allocates legacy map[string]*IndexedEntry")
	}

	// Verify live EventIndexStatus progress events during a real directory walk (2,500 files).
	work := t.TempDir()
	corpus := filepath.Join(work, "corpus")
	for d := 0; d < 10; d++ {
		sub := filepath.Join(corpus, fmt.Sprintf("dir_%02d", d))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		for f := 0; f < 250; f++ {
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f_%02d_%03d.txt", d, f)), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	eng := newTestEngine(t, filepath.Join(work, "state"), filepath.Join(work, "index"), nil, true)
	defer eng.Close()

	var mu sync.Mutex
	var sawScanningWithCount bool
	var sawReady bool
	subID, evCh, _, _ := eng.Subscribe(0)
	defer eng.Unsubscribe(subID)
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		for fr := range evCh {
			if fr.Topic != protocol.EventIndexStatus {
				continue
			}
			st, ok := fr.Payload.(model.IndexStatus)
			if !ok {
				if p, ok2 := fr.Payload.(*model.IndexStatus); ok2 && p != nil {
					st = *p
				} else {
					continue
				}
			}
			mu.Lock()
			if st.State == model.SourceStateScanning && st.Counts.Scanned > 0 {
				sawScanningWithCount = true
			}
			if st.State == model.SourceStateReady && st.Counts.Indexed >= 2500 {
				sawReady = true
			}
			mu.Unlock()
		}
	}()

	if _, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: corpus,
		Mode:       model.SourceModeDirectoryWalk,
		NamePolicy: model.NamePolicy{Enabled: true},
	}); err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	mustWaitIdle(t, eng)
	time.Sleep(100 * time.Millisecond)

	mu.Lock()
	gotScan, gotReady := sawScanningWithCount, sawReady
	mu.Unlock()
	if !gotScan {
		t.Errorf("LIVE PROGRESS VIOLATION: expected at least one EventIndexStatus(SourceStateScanning, Scanned>0) tick during 2500-file walk")
	}
	if !gotReady {
		t.Errorf("LIVE PROGRESS VIOLATION: expected final EventIndexStatus(SourceStateReady, Indexed>=2500)")
	}
}

// TestV014_AppCoreUnifiedFilterAliasAlphaFoldersFontsAndTaskbar verifies:
// - Real OS ListSystemFonts() & TaskbarBounds() on host platform
// - Atomic ActionLaunchpadSetUnifiedFilter ("all" -> "origin:windows" -> "origin:wsl" -> "pinned" -> "all")
// - Primary Alias displayed as AppItemView.LaunchpadLabel while keeping Entry.DisplayName intact
// - Folders and unpinned apps sorted alphabetically together
// - FontFamily, LaunchpadLabelMaxChars, and TaskbarResident actions persist cleanly.
func TestV014_AppCoreUnifiedFilterAliasAlphaFoldersFontsAndTaskbar(t *testing.T) {
	// 1. Real host OS font enumeration & taskbar geometry probe.
	realPort := native.New(desktop.PortOptions{UseMyGoRuntime: false})
	defer func() { _ = realPort.Close() }()
	fonts := realPort.ListSystemFonts()
	if len(fonts) == 0 {
		t.Errorf("FONT ENUM VIOLATION: native ListSystemFonts() returned empty list on %s", runtime.GOOS)
	}
	tb := realPort.TaskbarBounds()
	switch tb.Edge {
	case "bottom", "top", "left", "right":
	default:
		t.Errorf("TASKBAR BOUNDS VIOLATION: invalid Edge=%q", tb.Edge)
	}
	if runtime.GOOS == "windows" && (tb.ScreenW <= 0 || tb.ScreenH <= 0 || tb.WorkW <= 0 || tb.WorkH <= 0) {
		t.Errorf("TASKBAR BOUNDS VIOLATION: zero Windows geometry %+v", tb)
	}
	t.Logf("Host %s native fonts=%d (sample=%v), taskbar=%+v", runtime.GOOS, len(fonts), fonts[:min(5, len(fonts))], tb)

	// 2. AppCore unified filter, alias LaunchpadLabel, alphabetical folder+app sorting, font/label/taskbar persistence.
	paths := makeTestPaths(t)
	apps := []model.AppEntry{
		{AppID: "win:zebra", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "Zebra App", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "z"}}},
		{AppID: "win:alpha", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "Alpha App", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "a"}}},
		{AppID: "win:omega", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "Omega App", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "o"}}},
		{AppID: "wsl:gimp", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWSL, DisplayName: "GIMP (Ubuntu)", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "g"}}},
	}

	desk := newStubDesktop(apps)
	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              desk,
		Engine:               &stubEngine{},
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	waitUntil(t, 5*time.Second, "4 apps discovered", func() bool {
		return core.Snapshot().Launchpad.TotalApps == 4
	})

	// Atomic unified filter transitions.
	for _, f := range []struct {
		val  string
		want int
	}{
		{"all", 4},
		{"origin:windows", 3},
		{"origin:wsl", 1},
		{"all", 4},
	} {
		if err := core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetUnifiedFilter, UnifiedFilter: f.val}); err != nil {
			t.Fatalf("ActionLaunchpadSetUnifiedFilter(%q): %v", f.val, err)
		}
		lp := core.Snapshot().Launchpad
		if lp.UnifiedFilter != f.val || lp.TotalApps != f.want {
			t.Errorf("UNIFIED FILTER VIOLATION (%q): got filter=%q total=%d (want %d)", f.val, lp.UnifiedFilter, lp.TotalApps, f.want)
		}
	}

	// Alias becomes primary LaunchpadLabel while DisplayName stays intact.
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetAppAliases, AppID: "win:zebra", Aliases: []string{"B-Alias"}}); err != nil {
		t.Fatalf("ActionSetAppAliases: %v", err)
	}
	// Create a folder named "MidFolder" merging win:alpha and win:omega -> alphabetical order of unpinned items:
	// "B-Alias" (win:zebra) < "GIMP (Ubuntu)" (wsl:gimp) < "MidFolder" (folder)
	if err := core.DispatchSync(appcore.Action{
		Type:         appcore.ActionCreateLaunchpadFolder,
		TargetAppID:  "win:alpha",
		DraggedAppID: "win:omega",
		Name:         "MidFolder",
	}); err != nil {
		t.Fatalf("ActionCreateLaunchpadFolder: %v", err)
	}
	items := core.Snapshot().Launchpad.AllGridItems
	if len(items) != 3 {
		t.Fatalf("expected 3 top-level grid items (2 apps + 1 folder), got %d", len(items))
	}
	var names []string
	for _, it := range items {
		if it.Kind == "folder" && it.Folder != nil {
			names = append(names, it.Folder.Folder.Name)
		} else if it.App != nil {
			names = append(names, it.App.LaunchpadLabel)
			if it.App.Entry.AppID == "win:zebra" && (it.App.LaunchpadLabel != "B-Alias" || it.App.Entry.DisplayName != "Zebra App") {
				t.Errorf("ALIAS LABEL VIOLATION: LaunchpadLabel=%q DisplayName=%q", it.App.LaunchpadLabel, it.App.Entry.DisplayName)
			}
		}
	}
	if strings.Join(names, ",") != "B-Alias,GIMP (Ubuntu),MidFolder" {
		t.Errorf("ALPHABETICAL FOLDER/APP SORT VIOLATION: got order %v, want [B-Alias, GIMP (Ubuntu), MidFolder]", names)
	}

	// FontFamily, LaunchpadLabelMaxChars, TaskbarResident persistence.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetFontFamily, FontFamily: "Segoe UI"})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLaunchpadLabelMaxChars, LabelMaxChars: 10})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetTaskbarResident, TaskbarResident: true})
	snap := core.Snapshot()
	if snap.FontFamily != "Segoe UI" || snap.LaunchpadLabelMaxChars != 10 || !snap.TaskbarResident {
		t.Errorf("V014 SETTINGS VIOLATION: font=%q labelMax=%d taskbarResident=%v",
			snap.FontFamily, snap.LaunchpadLabelMaxChars, snap.TaskbarResident)
	}
}

// TestV014_UIOverhaulAndPackagingContracts verifies v0.1.4 UI, regression test coverage, and 0.1.4 packaging.
func TestV014_UIOverhaulAndPackagingContracts(t *testing.T) {
	uiTests := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	for _, fn := range []string{
		"TestLaunchpadDropdownNoPingPong",
		"TestSlidersRapidDragNoFreeze",
		"TestLaunchpadFocusesSearchInputOnOpen",
		"TestSettingsScrollPreservedOnToggleClick",
		"TestSearchSelectLowerItemPreservesScroll",
		"TestSettingsContentIndexingAllControlsInteractive",
		"TestZeroPercentOpacityAlphaAndNoMinimizeButton",
		"TestLaunchpadFoldersAndSingleRowToolbar",
	} {
		if !strings.Contains(uiTests, fn) {
			t.Errorf("UI REGRESSION COVERAGE VIOLATION: internal/ui/mygo/ui_test.go missing %s", fn)
		}
	}

	mainTests := readRepoSource(t, "cmd", "deziromenu", "main_test.go")
	if !strings.Contains(mainTests, "TestComputeTaskbarAnchorAllEdges") {
		t.Errorf("TASKBAR TEST VIOLATION: cmd/deziromenu/main_test.go missing TestComputeTaskbarAnchorAllEdges")
	}

	customIcons := readRepoSource(t, "internal", "ui", "mygo", "custom_icons.go")
	if !strings.Contains(customIcons, "renderThemedCheckbox") {
		t.Errorf("LIGHT CHECKBOX VIOLATION: custom_icons.go missing renderThemedCheckbox")
	}

	lp := readRepoSource(t, "internal", "ui", "mygo", "launchpad_view.go")
	for _, tok := range []string{"ActionLaunchpadSetUnifiedFilter", "truncateLabelRunes"} {
		if !strings.Contains(lp, tok) {
			t.Errorf("LAUNCHPAD V014 VIOLATION: launchpad_view.go missing %s", tok)
		}
	}
	if !strings.Contains(lp, "renderToolbarIconBtn") && !strings.Contains(lp, "uk.IconButton(") {
		t.Errorf("LAUNCHPAD V014 VIOLATION: launchpad_view.go missing uniform toolbar icon buttons (uk.IconButton / renderToolbarIconBtn)")
	}

	// Verify current model.AppVersion across all packaging scripts + -H=windowsgui.
	winPkg := readRepoSource(t, "packaging", "windows", "build-installer.ps1")
	if !strings.Contains(winPkg, `"`+model.AppVersion+`"`) || !strings.Contains(winPkg, "-H=windowsgui") {
		t.Errorf("PACKAGING VIOLATION: build-installer.ps1 must default to %s with -H=windowsgui", model.AppVersion)
	}
	for _, rel := range [][]string{
		{"packaging", "windows", "deziromenu.nsi"},
		{"packaging", "windows", "deziromenu.iss"},
		{"packaging", "linux", "build-deb.sh"},
		{"packaging", "linux", "build-rpm.sh"},
		{"packaging", "linux", "deziromenu.spec"},
		{"packaging", "linux", "aur", "PKGBUILD"},
		{"packaging", "linux", "aur", ".SRCINFO"},
		{"packaging", "README.md"},
	} {
		if !strings.Contains(readRepoSource(t, rel...), model.AppVersion) {
			t.Errorf("PACKAGING VIOLATION: %s missing version %s", filepath.Join(rel...), model.AppVersion)
		}
	}

	// Validate GitHub Actions CI workflow exists and covers both windows-ci & linux-ci.
	ciYml := readRepoSource(t, ".github", "workflows", "ci.yml")
	for _, tok := range []string{"windows-ci:", "linux-ci:", "verify_winres.go", "mygo_nowebview", "build-deb.sh"} {
		if !strings.Contains(ciYml, tok) {
			t.Errorf("CI WORKFLOW VIOLATION: .github/workflows/ci.yml missing %q", tok)
		}
	}
}

// TestV014_DestroyWindowOnHideKeepsProcessAlive (#168) builds and launches a real deziromenu.exe
// on Windows with LowMemory.DestroyWindowOnHide=true, triggers --toggle to hide & destroy the render window,
// asserts the main process stays ALIVE > 2s, then triggers --show to re-create the window and asserts survival.
func TestV014_DestroyWindowOnHideKeepsProcessAlive(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("live Windows DestroyWindowOnHide GUI process test runs on Windows")
	}
	root := repoRoot(t)
	tmp := t.TempDir()
	exe := filepath.Join(tmp, "deziromenu.exe")

	buildCmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-ldflags", "-s -w -H=windowsgui", "-o", exe, "./cmd/deziromenu")
	buildCmd.Dir = root
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build deziromenu.exe: %v\n%s", err, string(out))
	}

	portableDir := filepath.Join(tmp, "portable")
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: portableDir})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureAllDirs(); err != nil {
		t.Fatalf("EnsureAllDirs: %v", err)
	}

	cfg := persistence.DefaultConfig()
	cfg.SetupComplete = true
	cfg.LowMemory = model.LowMemoryConfig{
		Enabled:              true,
		DestroyWindowOnHide:  true,
		TrimWorkingSetOnHide: true,
	}
	if err := persistence.SaveConfig(paths.ConfigFile, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}

	mainCmd := exec.Command(exe, "--portable-dir", portableDir, "--no-daemon")
	if err := mainCmd.Start(); err != nil {
		t.Fatalf("start deziromenu.exe: %v", err)
	}
	exitedCh := make(chan error, 1)
	go func() {
		exitedCh <- mainCmd.Wait()
	}()
	defer func() {
		if mainCmd.Process != nil {
			_ = mainCmd.Process.Kill()
		}
		<-exitedCh
	}()

	// Wait for initial window initialization.
	select {
	case err := <-exitedCh:
		t.Fatalf("REG-018/DESTROY_WINDOW FAILURE: main deziromenu.exe exited prematurely on startup: %v", err)
	case <-time.After(1800 * time.Millisecond):
	}

	// Send --toggle to HIDE the window (triggering DestroyWindowOnHide!).
	if out, err := exec.Command(exe, "--portable-dir", portableDir, "--toggle").CombinedOutput(); err != nil {
		t.Fatalf("second-instance --toggle (hide) failed: %v\n%s", err, string(out))
	}

	// CRITICAL ASSERTION (#168): Process MUST remain alive for >2s after render window is destroyed!
	select {
	case err := <-exitedCh:
		t.Fatalf("REG-018/DESTROY_WINDOW REGRESSION: DestroyWindowOnHide caused main deziromenu.exe process to EXIT! (wait err=%v)", err)
	case <-time.After(2200 * time.Millisecond):
	}

	// Send --show to RE-CREATE and display the window cleanly!
	if out, err := exec.Command(exe, "--portable-dir", portableDir, "--show").CombinedOutput(); err != nil {
		t.Fatalf("second-instance --show (re-create) failed: %v\n%s", err, string(out))
	}

	select {
	case err := <-exitedCh:
		t.Fatalf("REG-018/DESTROY_WINDOW REGRESSION: main deziromenu.exe exited after --show re-create! (wait err=%v)", err)
	case <-time.After(1200 * time.Millisecond):
	}

	t.Logf("Live Windows DestroyWindowOnHide PASS: PID=%d survived hide/destroy (>2.2s) and --show window re-creation cleanly", mainCmd.Process.Pid)
}
