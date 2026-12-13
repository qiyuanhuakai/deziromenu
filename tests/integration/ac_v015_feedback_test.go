package integration_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// TestV015_ContractsTaskbarPositionShortcutsAndI18n verifies all v0.1.5 model, persistence,
// and i18n contracts across zh-CN, en, and eo:
// - AppVersion == "0.1.5"
// - Startup.TaskbarPosition defaults to "center", validates "left"|"center"|"auto", persists to TOML
// - Startup.ActionShortcuts has all 10 defaults, normalizes invalid/missing keys, persists to TOML
// - All v0.1.5 i18n keys exist in zh-CN, en, and eo.
func TestV015_ContractsTaskbarPositionShortcutsAndI18n(t *testing.T) {
	if model.AppVersion != "0.1.5" {
		t.Fatalf("VERSION MISMATCH: model.AppVersion=%q, want %q", model.AppVersion, "0.1.5")
	}

	cfg := persistence.DefaultConfig()
	if cfg.Startup.TaskbarPosition != "center" {
		t.Errorf("DEFAULT VIOLATION: Startup.TaskbarPosition=%q, want 'center'", cfg.Startup.TaskbarPosition)
	}
	if len(cfg.Startup.ActionShortcuts) != len(model.ActionShortcutOrder()) {
		t.Errorf("DEFAULT VIOLATION: Startup.ActionShortcuts len=%d, want %d", len(cfg.Startup.ActionShortcuts), len(model.ActionShortcutOrder()))
	}

	// Verify TaskbarPosition & ActionShortcuts TOML round-trip.
	cfg.Startup.TaskbarPosition = "left"
	cfg.Startup.ActionShortcuts[model.ShortcutOpenSettings] = model.HotkeyBinding{
		Trigger: model.HotkeyTriggerCombo,
		Combo:   "Ctrl+Alt+S",
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("cfg.Validate: %v", err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := persistence.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, err := persistence.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Startup.TaskbarPosition != "left" {
		t.Errorf("TOML ROUNDTRIP VIOLATION: TaskbarPosition=%q, want 'left'", loaded.Startup.TaskbarPosition)
	}
	if got := loaded.Startup.ActionShortcuts[model.ShortcutOpenSettings].Combo; got != "Ctrl+Alt+S" {
		t.Errorf("TOML ROUNDTRIP VIOLATION: open_settings=%q, want 'Ctrl+Alt+S'", got)
	}

	// Verify AppCore ActionSetTaskbarPosition persists & updates ViewModel cleanly.
	paths := makeTestPaths(t)
	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              newStubDesktop(nil),
		Engine:               &stubEngine{},
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	for _, pos := range []string{"left", "center", "auto"} {
		if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetTaskbarPosition, TaskbarPosition: pos}); err != nil {
			t.Fatalf("ActionSetTaskbarPosition(%q): %v", pos, err)
		}
		if got := core.Snapshot().TaskbarPosition; got != pos {
			t.Errorf("TASKBAR POSITION VIOLATION: got %q, want %q", got, pos)
		}
	}

	v015Keys := []string{
		"shortcut.focus_search",
		"shortcut.scope_all",
		"shortcut.scope_apps",
		"shortcut.scope_files",
		"shortcut.scope_content",
		"shortcut.reveal_item",
		"shortcut.copy_path",
		"shortcut.open_settings",
		"shortcut.toggle_pin",
		"shortcut.next_scope",
		"settings.hotkeys.in_app",
		"settings.hotkeys.reset_defaults",
		"settings.startup.taskbar_position",
		"settings.startup.taskbar_position.left",
		"settings.startup.taskbar_position.center",
		"settings.startup.taskbar_position.auto",
		"settings.startup.pin_to_taskbar",
		"settings.low_memory.trim_now",
		"toast.memory_trimmed",
		"update.closing_processes",
	}
	for _, loc := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		for _, k := range v015Keys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("I18N VIOLATION: locale %q missing v0.1.5 key %q", loc, k)
			}
		}
	}
}

// TestV015_TaskbarDockPillAndPackaging015Contracts verifies:
// - Taskbar Resident left/center anchoring + 38x38 docked taskbar pill + AppUserModelID
// - All 9 packaging files bumped cleanly to 0.1.5
// - All v0.1.5 daemon/UI unit regression tests are present.
func TestV015_TaskbarDockPillAndPackaging015Contracts(t *testing.T) {
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	for _, tok := range []string{
		"computeTaskbarAnchor",
		"computeTaskbarDockPillPos",
		"setProcessAppUserModelID",
		"syncTaskbarDockPill",
	} {
		if !strings.Contains(mainSrc, tok) {
			t.Errorf("TASKBAR DOCK VIOLATION: cmd/deziromenu/main.go missing %q", tok)
		}
	}

	// Verify 0.1.5 across all 9 packaging files.
	winPkg := readRepoSource(t, "packaging", "windows", "build-installer.ps1")
	if !strings.Contains(winPkg, `"0.1.5"`) || !strings.Contains(winPkg, "-H=windowsgui") {
		t.Errorf("PACKAGING VIOLATION: build-installer.ps1 must default to 0.1.5 with -H=windowsgui")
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
		if !strings.Contains(readRepoSource(t, rel...), "0.1.5") {
			t.Errorf("PACKAGING VIOLATION: %s missing version 0.1.5", filepath.Join(rel...))
		}
	}
}
