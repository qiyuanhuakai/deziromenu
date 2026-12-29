package persistence_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func TestResolvePathsWindowsAndLinux(t *testing.T) {
	// Windows standard
	winPaths, err := persistence.ResolvePaths(persistence.PathOptions{
		OS:       "windows",
		HomeDir:  `C:\Users\Alice`,
		Username: "Alice",
		Env: func(k string) string {
			if k == "LOCALAPPDATA" {
				return `C:\Users\Alice\AppData\Local`
			}
			return ""
		},
	})
	if err != nil {
		t.Fatalf("ResolvePaths windows: %v", err)
	}
	if !strings.Contains(winPaths.ConfigDir, "DeziroMenu") || !strings.HasPrefix(winPaths.IPCAddress, `\\.\pipe\DeziroMenu-v1-Alice`) {
		t.Fatalf("unexpected Windows paths: %+v", winPaths)
	}

	// Linux with XDG_RUNTIME_DIR
	linPaths, err := persistence.ResolvePaths(persistence.PathOptions{
		OS:      "linux",
		HomeDir: "/home/alice",
		Env: func(k string) string {
			switch k {
			case "XDG_CONFIG_HOME":
				return "/home/alice/.cfg"
			case "XDG_STATE_HOME":
				return "/home/alice/.st"
			case "XDG_CACHE_HOME":
				return "/home/alice/.ch"
			case "XDG_RUNTIME_DIR":
				return "/run/user/1000"
			default:
				return ""
			}
		},
	})
	if err != nil {
		t.Fatalf("ResolvePaths linux: %v", err)
	}
	if !strings.Contains(linPaths.ConfigDir, "deziro-menu") || !strings.Contains(linPaths.RuntimeDir, "1000") {
		t.Fatalf("unexpected Linux XDG paths: %+v", linPaths)
	}

	// Linux WITHOUT XDG_RUNTIME_DIR must fall back to user-private state/run, NEVER /tmp
	linFallback, err := persistence.ResolvePaths(persistence.PathOptions{
		OS:      "linux",
		HomeDir: "/home/alice",
		Env:     func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("ResolvePaths linux fallback: %v", err)
	}
	if strings.HasPrefix(linFallback.RuntimeDir, "/tmp") || !strings.Contains(linFallback.RuntimeDir, "deziro-menu") {
		t.Fatalf("unsafe Linux runtime dir fallback: %q", linFallback.RuntimeDir)
	}
}

func TestAtomicWriteAndTempCleanup(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "data.json")
	if err := persistence.WriteFileAtomic(target, []byte(`{"ok":1}`), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic: %v", err)
	}
	// Replace existing atomically
	if err := persistence.WriteFileAtomic(target, []byte(`{"ok":2}`), 0o600); err != nil {
		t.Fatalf("WriteFileAtomic overwrite: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != `{"ok":2}` {
		t.Fatalf("unexpected file content: %q err=%v", got, err)
	}

	// Create one orphaned app temp file and one unrelated user file
	orphan := filepath.Join(dir, persistence.OwnTempPrefix+"orphan-123")
	unrelated := filepath.Join(dir, "keep-me.txt")
	_ = os.WriteFile(orphan, []byte("partial"), 0o600)
	_ = os.WriteFile(unrelated, []byte("important"), 0o600)

	removed, err := persistence.CleanupOwnTempFiles(dir)
	if err != nil || removed != 1 {
		t.Fatalf("CleanupOwnTempFiles removed=%d err=%v, want 1", removed, err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("orphan temp file was not removed")
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("unrelated file should not be removed: %v", err)
	}
}

func TestConfigLoadSaveMigrationAndDowngradeProtection(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.toml")

	// Missing config returns defaults
	cfg, err := persistence.LoadConfig(cfgPath)
	if err != nil || cfg.SchemaVersion != model.ConfigSchemaVersion ||
		cfg.Startup.SearchHotkey.Trigger != model.HotkeyTriggerDoubleTap ||
		cfg.Startup.SearchHotkey.Key != "Ctrl" ||
		cfg.Startup.FloatingHotkey.Combo != "Ctrl+Alt+Space" || cfg.Startup.DisableFloatingHotkey ||
		cfg.Startup.LaunchpadHotkey.Trigger != model.HotkeyTriggerDoubleTap ||
		cfg.Startup.LaunchpadHotkey.Key != "Alt" ||
		cfg.Appearance.Material != model.MaterialFlat ||
		cfg.Appearance.ColorScheme != model.ColorSchemeSystem ||
		cfg.Appearance.Language != model.LangSystem ||
		cfg.Appearance.Opacity != model.DefaultGlassOpacity ||
		cfg.Appearance.LaunchpadIconSize != 40 ||
		cfg.Appearance.LaunchpadLabelMaxChars != 12 ||
		cfg.Appearance.FontFamily != "" ||
		cfg.Startup.TaskbarResident ||
		cfg.Startup.TaskbarPosition != "center" ||
		len(cfg.Startup.ActionShortcuts) != len(model.ActionShortcutOrder()) ||
		cfg.LowMemory.Enabled ||
		!cfg.AutoUpdate.Enabled {
		t.Fatalf("unexpected default config: %+v err=%v", cfg, err)
	}

	// Save and reload (including full 0% opacity + v0.1.4 font_family/label_max_chars/taskbar_resident)
	cfg.Appearance.ColorScheme = model.ColorSchemeDark
	cfg.Appearance.Material = model.MaterialLiquidGlass
	cfg.Appearance.Language = model.LangEo
	cfg.Appearance.Opacity = 0.0
	cfg.Appearance.FontFamily = "Microsoft YaHei UI"
	cfg.Appearance.LaunchpadLabelMaxChars = 16
	cfg.Startup.TaskbarResident = true
	cfg.Startup.TaskbarPosition = "left"
	cfg.Startup.FloatingHotkey = model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+Shift+Space"}
	cfg.Startup.DisableFloatingHotkey = true
	cfg.FilterVisibility = map[string]bool{"type-image": true, "example.notes/markdown": false}
	cfg.Startup.ActionShortcuts[model.ShortcutFocusSearch] = model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+K"}
	cfg.SetupComplete = true
	if err := persistence.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	reloaded, err := persistence.LoadConfig(cfgPath)
	if err != nil || reloaded.Appearance.ColorScheme != model.ColorSchemeDark ||
		reloaded.Appearance.Theme != "dark" ||
		reloaded.Appearance.Material != model.MaterialLiquidGlass ||
		reloaded.Appearance.Language != model.LangEo ||
		reloaded.Appearance.Opacity != 0.0 ||
		reloaded.Appearance.FontFamily != "Microsoft YaHei UI" ||
		reloaded.Appearance.LaunchpadLabelMaxChars != 16 ||
		!reloaded.Startup.TaskbarResident ||
		reloaded.Startup.TaskbarPosition != "left" ||
		reloaded.Startup.FloatingHotkey.Combo != "Ctrl+Shift+Space" || !reloaded.Startup.DisableFloatingHotkey ||
		len(reloaded.FilterVisibility) != 2 || !reloaded.FilterVisibility["type-image"] || reloaded.FilterVisibility["example.notes/markdown"] ||
		reloaded.Startup.ActionShortcuts[model.ShortcutFocusSearch].Combo != "Ctrl+K" ||
		len(reloaded.Startup.ActionShortcuts) != len(model.ActionShortcutOrder()) ||
		!reloaded.SetupComplete {
		t.Fatalf("reloaded config mismatch: %+v err=%v", reloaded, err)
	}
	// Negative opacity clamps to 0.00, >1.00 clamps to 1.00; label max chars clamps [6, 28]
	clampCfg := persistence.DefaultConfig()
	clampCfg.Appearance.Opacity = -0.5
	clampCfg.Appearance.LaunchpadLabelMaxChars = 3
	if err := clampCfg.Validate(); err != nil || clampCfg.Appearance.Opacity != 0.0 || clampCfg.Appearance.LaunchpadLabelMaxChars != 6 {
		t.Fatalf("expected negative opacity->0.0 and labelMaxChars->6, got opacity=%v label=%d err=%v", clampCfg.Appearance.Opacity, clampCfg.Appearance.LaunchpadLabelMaxChars, err)
	}
	clampCfg.Appearance.Opacity = 1.75
	clampCfg.Appearance.LaunchpadLabelMaxChars = 99
	if err := clampCfg.Validate(); err != nil || clampCfg.Appearance.Opacity != 1.0 || clampCfg.Appearance.LaunchpadLabelMaxChars != 28 {
		t.Fatalf("expected >1 opacity->1.0 and labelMaxChars->28, got opacity=%v label=%d err=%v", clampCfg.Appearance.Opacity, clampCfg.Appearance.LaunchpadLabelMaxChars, err)
	}

	// Legacy v0 migration preserves backup, custom hotkey, and legacy theme -> color_scheme (AC-REL-01)
	legacyPath := filepath.Join(dir, "legacy.toml")
	_ = os.WriteFile(legacyPath, []byte("[startup]\nhotkey = \"Ctrl+Space\"\n[appearance]\ntheme = \"dark\"\n"), 0o600)
	migrated, err := persistence.LoadConfig(legacyPath)
	if err != nil || migrated.SchemaVersion != model.ConfigSchemaVersion ||
		migrated.Startup.Hotkey != "Ctrl+Space" ||
		migrated.Startup.SearchHotkey.Trigger != model.HotkeyTriggerCombo ||
		migrated.Startup.SearchHotkey.Combo != "Ctrl+Space" ||
		migrated.Appearance.Theme != "dark" ||
		migrated.Appearance.ColorScheme != model.ColorSchemeDark {
		t.Fatalf("migration failed: %+v err=%v", migrated, err)
	}
	if _, err := os.Stat(legacyPath + ".bak-v0"); err != nil {
		t.Fatalf("expected backup file before migration: %v", err)
	}

	// Future schema_version rejected (downgrade protection per Spec §17.1)
	futurePath := filepath.Join(dir, "future.toml")
	_ = os.WriteFile(futurePath, []byte("schema_version = 99\n"), 0o600)
	if _, err := persistence.LoadConfig(futurePath); err == nil {
		t.Fatalf("expected downgrade error for schema_version=99")
	}
}

func TestAppsStateRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "apps_state.json")
	st := persistence.NewAppsState()
	st.Categories = []model.AppCategory{{ID: "dev", Name: "Development", Order: 1}}
	st.Folders = []model.LaunchpadFolder{
		{ID: "fld-1", Name: "Dev Tools", AppIDs: []string{"sys.code", "manual-uuid-1"}, Size: model.FolderSize2x2, Order: 2},
		{ID: "fld-2", Name: "Default Size", AppIDs: []string{"sys.calc", "sys.term"}, Size: "", Order: 3},
	}
	st.Overrides["sys.notepad"] = model.AppOverride{AppID: "sys.notepad", Hidden: true, Pinned: false}
	st.ManualApps = []model.AppEntry{{
		AppID:       "manual-uuid-1",
		SourceKind:  model.AppSourceManual,
		DisplayName: "Custom Tool",
		LaunchTarget: model.LaunchTarget{
			Kind:       model.LaunchTargetExecutable,
			Executable: &model.ExecutableRef{Path: "/usr/local/bin/tool", Args: []string{"--flag", "a b"}},
		},
		Available: true,
	}}

	if err := persistence.SaveAppsState(path, st); err != nil {
		t.Fatalf("SaveAppsState: %v", err)
	}
	loaded, err := persistence.LoadAppsState(path)
	if err != nil {
		t.Fatalf("LoadAppsState: %v", err)
	}
	if !loaded.Overrides["sys.notepad"].Hidden || len(loaded.ManualApps) != 1 || loaded.ManualApps[0].DisplayName != "Custom Tool" {
		t.Fatalf("unexpected loaded AppsState: %+v", loaded)
	}
	if len(loaded.Folders) != 2 || loaded.Folders[0].Size != model.FolderSize2x2 || loaded.Folders[0].Name != "Dev Tools" ||
		len(loaded.Folders[0].AppIDs) != 2 || loaded.Folders[1].Size != model.FolderSize1x1 {
		t.Fatalf("unexpected loaded Folders in AppsState: %+v", loaded.Folders)
	}
}

func TestHistoryStoreBoundsEpochFencingIncognitoAndHiddenFilter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history_state.json")
	store, err := persistence.OpenHistoryStore(persistence.HistoryOptions{
		Path:           path,
		MaxQueries:     200,
		RetentionDays:  30,
		MaxRecentItems: 100,
		Recording:      true,
	})
	if err != nil {
		t.Fatalf("OpenHistoryStore: %v", err)
	}

	now := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	epoch1 := store.Epoch()

	// Insert 220 queries + 1 expired query -> bounded to 200 and expired pruned.
	_, _ = store.RecordQuery(epoch1, model.QueryHistoryEntry{
		RawQuery: "ancient", Scope: model.ScopeFiles,
	}, now.AddDate(0, 0, -45))
	for i := 0; i < 220; i++ {
		_, err := store.RecordQuery(epoch1, model.QueryHistoryEntry{
			RawQuery: fmt.Sprintf("query-%d", i),
			Scope:    model.ScopeFiles,
		}, now.Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatalf("RecordQuery %d: %v", i, err)
		}
	}
	// Deduplicate existing query
	_, _ = store.RecordQuery(epoch1, model.QueryHistoryEntry{
		RawQuery: "query-219",
		Scope:    model.ScopeFiles,
	}, now.Add(500*time.Second))

	// Insert 110 recent items -> bounded to 100
	for i := 0; i < 110; i++ {
		_, _ = store.RecordRecent(epoch1, model.RecentItem{
			ResultID:    fmt.Sprintf("app-%d", i),
			Kind:        model.ItemKindApp,
			TargetRef:   model.TargetRef{Kind: model.ItemKindApp, AppID: fmt.Sprintf("app-%d", i)},
			DisplayName: fmt.Sprintf("App %d", i),
			Available:   true,
		}, now.Add(time.Duration(i)*time.Second))
	}
	_, _ = store.RecordUsage(epoch1, "app-109", now)

	snap := store.Snapshot(map[string]bool{"app-109": true})
	if len(snap.Queries) != 200 {
		t.Fatalf("expected 200 bounded queries, got %d", len(snap.Queries))
	}
	if snap.Queries[0].RawQuery != "query-219" || snap.Queries[0].UseCount != 2 {
		t.Fatalf("expected deduplicated query-219 with UseCount=2, got %+v", snap.Queries[0])
	}
	// app-109 is hidden, so snapshot must exclude it (Spec HIS-002 / AC-HIS-03)
	if len(snap.RecentItems) != 99 {
		t.Fatalf("expected 99 visible recent items (100 cap minus 1 hidden), got %d", len(snap.RecentItems))
	}

	// Clear history without resetting ranking -> increments history_epoch!
	epoch2, err := store.ClearHistory(false)
	if err != nil || epoch2 <= epoch1 {
		t.Fatalf("ClearHistory epoch=%d err=%v", epoch2, err)
	}
	// Stale async write carrying epoch1 MUST be rejected (AC-HIS-02)
	ok, err := store.RecordQuery(epoch1, model.QueryHistoryEntry{RawQuery: "zombie", Scope: model.ScopeAll}, now)
	if err != nil || ok {
		t.Fatalf("stale epoch1 write must be fenced out, ok=%v err=%v", ok, err)
	}
	snapAfterClear := store.Snapshot(nil)
	if len(snapAfterClear.Queries) != 0 || len(snapAfterClear.RecentItems) != 0 {
		t.Fatalf("history should remain empty after fenced write")
	}
	if len(snapAfterClear.RankingStats) != 1 {
		t.Fatalf("ranking stats should be preserved when resetUsageRanking=false")
	}

	// Incognito mode does not record or backfill (AC-HIS-03)
	incEpoch := store.SetIncognito(true)
	ok, _ = store.RecordQuery(incEpoch, model.QueryHistoryEntry{RawQuery: "secret", Scope: model.ScopeFiles}, now)
	if ok {
		t.Fatalf("incognito mode must not record queries")
	}
	store.SetIncognito(false)
	if len(store.Snapshot(nil).Queries) != 0 {
		t.Fatalf("incognito queries must not backfill after exiting incognito")
	}
}

func TestCrossOSExportImportAndSanitizeDiagnostics(t *testing.T) {
	cfg := persistence.DefaultConfig()
	apps := persistence.NewAppsState()
	apps.ManualApps = []model.AppEntry{{
		AppID:       "m1",
		SourceKind:  model.AppSourceManual,
		DisplayName: "WinTool",
		LaunchTarget: model.LaunchTarget{
			Kind:       model.LaunchTargetExecutable,
			Executable: &model.ExecutableRef{Path: `C:\Tools\tool.exe`},
		},
		Available: true,
	}}
	sources := []model.Source{{
		SourceID:   "s1",
		NativeRoot: `C:\Users\Alice\Documents`,
	}}

	bundleBytes, err := persistence.BuildExportBundle("windows", cfg, apps, sources)
	if err != nil {
		t.Fatalf("BuildExportBundle: %v", err)
	}
	// Export bundle must never include history fields
	if strings.Contains(string(bundleBytes), "history_epoch") {
		t.Fatalf("export bundle must not contain history data")
	}

	// Cross-OS import to Linux marks targets as pending-repair (Spec §14.3)
	imported, err := persistence.ImportExportBundle(bundleBytes, "linux")
	if err != nil {
		t.Fatalf("ImportExportBundle: %v", err)
	}
	if !imported.CrossOSImport || imported.PendingRepairApps != 1 || imported.PendingRepairSource != 1 {
		t.Fatalf("expected cross-OS pending repair flags, got %+v", imported)
	}
	if !imported.AppsState.ManualApps[0].PendingRepair || imported.AppsState.ManualApps[0].Available {
		t.Fatalf("expected manual app marked pending-repair and unavailable")
	}
	if !imported.Sources[0].PendingRepair {
		t.Fatalf("expected source marked pending-repair")
	}

	// Sanitize diagnostics strips personal paths
	diag := model.DiagnosticsSummary{
		Sources: []model.IndexStatus{{
			SourceID: "s1",
			Reason:   `permission denied opening C:\Users\Alice\Private\secret.txt`,
		}},
	}
	sanitized := persistence.SanitizeDiagnostics(diag, `C:\Users\Alice`, "Alice")
	if !sanitized.Sanitized || strings.Contains(sanitized.Sources[0].Reason, "Alice") {
		t.Fatalf("expected username/home redacted in sanitized diagnostics: %q", sanitized.Sources[0].Reason)
	}
}

func TestAppearanceMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("schema_version=1\n[appearance]\nfont_scale=1.25\nreduced_motion=true\nopacity=0.0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := persistence.LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	a := &cfg.Appearance
	if a.FontSize != 16 || !a.LowPerformance || a.TabFocusNavigation || a.Opacity != 0 {
		t.Fatalf("migration: %+v", a)
	}
	a.FontSize = 19
	a.LowPerformance = false
	a.TabFocusNavigation = true
	if err := persistence.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	again, err := persistence.LoadConfig(path)
	if err != nil || again.Appearance != *a {
		t.Fatalf("settings round-trip: %+v %v", again.Appearance, err)
	}
}

func TestIdleSecondsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	cfg := persistence.DefaultConfig()
	cfg.LowMemory.IdleSeconds = 27
	if err := persistence.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := persistence.LoadConfig(path)
	if err != nil || loaded.LowMemory.IdleSeconds != 27 {
		t.Fatalf("idle seconds lost: %v %v", loaded.LowMemory, err)
	}
}

func TestPerformanceModesRetainCustomPolicy(t *testing.T) {
	c := persistence.DefaultConfig()
	if c.PerformanceMode != model.PerformanceBalanced || c.ReduceEffects() || c.EffectiveLowMemory().UnloadWorkersOnHide || !c.EffectiveLowMemory().TrimEngineMemoryOnHide {
		t.Fatal("wrong balanced defaults")
	}
	c.LowMemory.IdleSeconds = 29
	c.LowMemory.UnloadWorkersOnHide = true
	c.PerformanceMode = model.PerformanceLow
	lm := c.EffectiveLowMemory()
	if !c.ReduceEffects() || lm.IdleSeconds != 3 || !lm.TrimWorkingSetOnHide || !lm.UnloadWorkersOnHide || lm.DestroyWindowOnHide {
		t.Fatal(lm)
	}
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := persistence.SaveConfig(path, c); err != nil {
		t.Fatal(err)
	}
	loaded, err := persistence.LoadConfig(path)
	if err != nil || loaded.PerformanceMode != model.PerformanceLow || loaded.LowMemory != c.LowMemory {
		t.Fatal("preset overwrote custom options", err)
	}
	loaded.PerformanceMode = model.PerformanceAdvanced
	if lm := loaded.EffectiveLowMemory(); lm.IdleSeconds != 29 || lm.UnloadWorkersOnHide {
		t.Fatal("disabled cleanup must keep workers", lm)
	}
	legacy := fmt.Sprintf("schema_version = %d\n[low_memory]\nidle_seconds = 33\n", model.ConfigSchemaVersion)
	if err := os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	loaded, err = persistence.LoadConfig(path)
	if err != nil || loaded.PerformanceMode != model.PerformanceAdvanced || loaded.EffectiveLowMemory().IdleSeconds != 33 {
		t.Fatal("lost legacy settings", err)
	}
}

func TestPortableIPCProfilesStayIsolated(t *testing.T) {
	a, e := persistence.ResolvePaths(persistence.PathOptions{OS: "windows", Username: "Alice", PortableDir: "profile-a"})
	if e != nil {
		t.Fatal(e)
	}
	b, _ := persistence.ResolvePaths(persistence.PathOptions{OS: "windows", Username: "Alice", PortableDir: "profile-b"})
	home, _ := persistence.ResolvePaths(persistence.PathOptions{OS: "windows", Username: "Alice", HomeDir: "local"})
	if a.IPCAddress == b.IPCAddress || a.IPCAddress == home.IPCAddress {
		t.Fatal("shared pipe across profiles")
	}
	local, e := persistence.ResolvePaths(persistence.PathOptions{PortableDir: "profile"})
	if e != nil || !filepath.IsAbs(local.StateDir) {
		t.Fatal("relative portable state")
	}
}

func TestLegacyMaterialsSurviveConfigRoundTrip(t *testing.T) {
	for old, want := range map[string]model.ThemeMaterial{
		"": model.MaterialFlat, "system": model.MaterialFlat, "mica": model.MaterialFlat,
		"flat": model.MaterialFlat, "macos": model.MaterialFlat,
		"acrylic": model.MaterialLiquidGlass, "liquid_glass": model.MaterialLiquidGlass,
		"liquid-glass": model.MaterialLiquidGlass,
		"scifi":        model.MaterialSciFi, "cove": model.MaterialCove, "folio": model.MaterialFolio,
	} {
		t.Run(old, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			raw := fmt.Sprintf(`schema_version = %d
[appearance]
material = %q
opacity = 0.0
color_scheme = "dark"
density = "compact"
font_family = "Example CJK"
font_size = 17
`, model.ConfigSchemaVersion, old)
			if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				cfg, err := persistence.LoadConfig(path)
				if err != nil {
					t.Fatal(err)
				}
				a := cfg.Appearance
				if a.Material != want || a.Opacity != 0 || a.ColorScheme != model.ColorSchemeDark ||
					a.Density != "compact" || a.FontFamily != "Example CJK" || a.FontSize != 17 {
					t.Fatalf("load %d of %q changed appearance: %+v", i, old, a)
				}
				if err := persistence.SaveConfig(path, cfg); err != nil {
					t.Fatal(err)
				}
				out, err := os.ReadFile(path)
				if err != nil || !strings.Contains(string(out), fmt.Sprintf("material = %q", want)) {
					t.Fatalf("noncanonical material after saving %q: %v", old, err)
				}
			}
		})
	}
	cfg := persistence.DefaultConfig()
	cfg.Appearance.Material = "other"
	if err := cfg.Validate(); err == nil {
		t.Fatal("unknown theme should fail validation")
	}
}
