package integration_test

import (
	"context"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/client"
	enginecore "github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// TestV013_ContractsZeroOpacityAndFoldersPersistence verifies v0.1.3 contracts:
// - AppVersion == "0.1.3"
// - Appearance.Opacity accepts and preserves explicit 0.00 (0%) through SaveConfig -> LoadConfig
// - AppsState.Folders (LaunchpadFolder with 1x1/2x1/2x2 sizes) persists cleanly across reload
// - All v0.1.3 i18n keys exist across zh-CN, en, and eo.
func TestV013_ContractsZeroOpacityAndFoldersPersistence(t *testing.T) {
	if model.AppVersion != "0.1.3" {
		t.Fatalf("VERSION MISMATCH: model.AppVersion=%q, want %q", model.AppVersion, "0.1.3")
	}

	// Verify explicit 0.00 opacity persists without reverting to 0.20 or 0.92.
	cfg := persistence.DefaultConfig()
	cfg.Appearance.Opacity = 0.0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Config.Validate rejected Opacity=0.0: %v", err)
	}
	if cfg.Appearance.Opacity != 0.0 {
		t.Fatalf("OPACITY CLAMP VIOLATION: Validate altered 0.0 to %.2f", cfg.Appearance.Opacity)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := persistence.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig(opacity=0.0): %v", err)
	}
	loadedCfg, err := persistence.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(opacity=0.0): %v", err)
	}
	if loadedCfg.Appearance.Opacity != 0.0 {
		t.Errorf("OPACITY PERSISTENCE VIOLATION: loaded Opacity=%.2f, want 0.00", loadedCfg.Appearance.Opacity)
	}

	// Verify LaunchpadFolder persistence across SaveAppsState -> LoadAppsState.
	for _, sz := range []model.FolderSize{model.FolderSize1x1, model.FolderSize2x1, model.FolderSize2x2} {
		if !sz.IsValid() {
			t.Errorf("expected FolderSize %q to be valid", sz)
		}
	}
	appsStatePath := filepath.Join(t.TempDir(), "apps_state.json")
	state := persistence.AppsState{
		SchemaVersion: model.ConfigSchemaVersion,
		Folders: []model.LaunchpadFolder{
			{ID: "fld-1", Name: "办公", AppIDs: []string{"win:a", "win:b"}, Size: model.FolderSize1x1, Order: 0},
			{ID: "fld-2", Name: "WSL Tools", AppIDs: []string{"wsl:c", "wsl:d", "wsl:e"}, Size: model.FolderSize2x2, Order: 1},
		},
	}
	if err := persistence.SaveAppsState(appsStatePath, state); err != nil {
		t.Fatalf("SaveAppsState: %v", err)
	}
	loadedState, err := persistence.LoadAppsState(appsStatePath)
	if err != nil {
		t.Fatalf("LoadAppsState: %v", err)
	}
	if len(loadedState.Folders) != 2 || loadedState.Folders[0].Name != "办公" || loadedState.Folders[1].Size != model.FolderSize2x2 {
		t.Errorf("FOLDER PERSISTENCE VIOLATION: loaded %+v", loadedState.Folders)
	}

	// Verify all v0.1.3 i18n keys across zh-CN, en, eo.
	v013Keys := []string{
		"folder.default_name",
		"folder.rename",
		"folder.size",
		"folder.size.1x1",
		"folder.size.2x1",
		"folder.size.2x2",
		"folder.create",
		"folder.add_to",
		"folder.remove_app",
		"folder.delete",
		"folder.drop_hint",
		"search.status.searching",
		"search.status.done",
		"search.status.indexing",
		"category.windows",
		"category.wsl",
		"toast.ntfs_switched",
	}
	for _, loc := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		for _, k := range v013Keys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("I18N VIOLATION: locale %q missing v0.1.3 key %q", loc, k)
			}
		}
	}
}

// parsePEResourceTypes reads top-level IMAGE_RESOURCE_DIRECTORY numeric type IDs from a PE .rsrc section.
func parsePEResourceTypes(t *testing.T, pePath string) (map[uint32]bool, uint16) {
	t.Helper()
	f, err := pe.Open(pePath)
	if err != nil {
		t.Fatalf("pe.Open(%s): %v", pePath, err)
	}
	defer f.Close()

	oh64, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		t.Fatalf("%s: expected PE32+ OptionalHeader64, got %T", pePath, f.OptionalHeader)
	}

	rsrc := f.Section(".rsrc")
	if rsrc == nil {
		t.Fatalf("PE ICON VIOLATION: %s has no .rsrc section!", pePath)
	}
	data, err := rsrc.Data()
	if err != nil {
		t.Fatalf("%s: read .rsrc data: %v", pePath, err)
	}
	if len(data) < 16 {
		t.Fatalf("%s: .rsrc section truncated (%d bytes)", pePath, len(data))
	}
	numNamed := int(binary.LittleEndian.Uint16(data[12:14]))
	numIDs := int(binary.LittleEndian.Uint16(data[14:16]))
	types := make(map[uint32]bool, numIDs)
	off := 16 + numNamed*8
	for i := 0; i < numIDs; i++ {
		if off+8 > len(data) {
			break
		}
		typeID := binary.LittleEndian.Uint32(data[off : off+4])
		types[typeID] = true
		off += 8
	}
	return types, oh64.Subsystem
}

// TestV013_WindowsPEIconsAll5BinariesBothArches builds all 5 Windows binaries for BOTH amd64 and arm64
// and independently parses every PE .rsrc directory to assert RT_ICON(3), RT_GROUP_ICON(14), RT_VERSION(16),
// plus IMAGE_SUBSYSTEM_WINDOWS_GUI(2) on deziromenu.exe.
func TestV013_WindowsPEIconsAll5BinariesBothArches(t *testing.T) {
	const (
		rtIcon      = 3
		rtGroupIcon = 14
		rtVersion   = 16
		subsysGUI   = 2
	)
	root := repoRoot(t)
	outDir := t.TempDir()

	targets := []struct {
		pkg   string
		name  string
		isGUI bool
	}{
		{"./cmd/deziromenu", "deziromenu.exe", true},
		{"./cmd/deziromenud", "deziromenud.exe", false},
		{"./cmd/deziromenuctl", "deziromenuctl.exe", false},
		{"./cmd/deziromenu-extractor", "deziromenu-extractor.exe", false},
		{"./cmd/deziromenu-ntfs-helper", "deziromenu-ntfs-helper.exe", false},
	}

	for _, arch := range []string{"amd64", "arm64"} {
		for _, tgt := range targets {
			outPath := filepath.Join(outDir, arch+"-"+tgt.name)
			args := []string{"build", "-trimpath"}
			if tgt.isGUI {
				args = append(args, "-tags", "mygo_nowebview", "-ldflags", "-s -w -H=windowsgui")
			} else {
				args = append(args, "-ldflags", "-s -w")
			}
			args = append(args, "-o", outPath, tgt.pkg)

			cmd := exec.Command("go", args...)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH="+arch, "CGO_ENABLED=0")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("build %s (%s): %v\n%s", tgt.pkg, arch, err, string(out))
			}

			resTypes, subsys := parsePEResourceTypes(t, outPath)
			if !resTypes[rtIcon] || !resTypes[rtGroupIcon] || !resTypes[rtVersion] {
				t.Errorf("PE RESOURCE VIOLATION (%s/%s): got types=%v, want RT_ICON(3), RT_GROUP_ICON(14), RT_VERSION(16)",
					arch, tgt.name, resTypes)
			}
			if tgt.isGUI && subsys != subsysGUI {
				t.Errorf("WINDOWS GUI SUBSYSTEM VIOLATION (%s/%s): Subsystem=%d, want %d", arch, tgt.name, subsys, subsysGUI)
			}
			t.Logf("Verified %s/%s: Subsystem=%d .rsrc={RT_ICON:%v, RT_GROUP_ICON:%v, RT_VERSION:%v}",
				arch, tgt.name, subsys, resTypes[rtIcon], resTypes[rtGroupIcon], resTypes[rtVersion])
		}
	}
}

// TestV013_AppCoreAutoToastFoldersWSLFiltersNTFSAutoSwitchAndContent verifies v0.1.3 AppCore fixes:
// - Auto-dismissing Toast with ToastSeq fencing (~2.8s)
// - Windows vs WSL auto-categorization (SystemCategories)
// - Launchpad Folders lifecycle (merge 2 apps, add 3rd, rename, resize 1x1->2x1->2x2, persist/reload, auto-dissolve at <=1)
// - Show all apps by default (AppsExpanded=true) & strictly conflict-free filters
// - ActionSetDefaultIndexMode auto-switching existing sources to ntfs_accelerated
// - Full 0.00 opacity support.
func TestV013_AppCoreAutoToastFoldersWSLFiltersNTFSAutoSwitchAndContent(t *testing.T) {
	paths := makeTestPaths(t)
	tmp := t.TempDir()

	apps := make([]model.AppEntry, 0, 10)
	for i := 0; i < 8; i++ {
		apps = append(apps, model.AppEntry{
			AppID: fmt.Sprintf("win:app-%d", i), SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows,
			DisplayName: fmt.Sprintf("WinTool %d", i), Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: fmt.Sprintf("w-%d", i)}},
		})
	}
	apps = append(apps,
		model.AppEntry{
			AppID: "wsl:gimp", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWSL,
			DisplayName: "GIMP (Ubuntu)", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "wsl-gimp"}},
		},
		model.AppEntry{
			AppID: "wsl:vlc", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWSL,
			DisplayName: "VLC (Ubuntu)", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "wsl-vlc"}},
		},
	)

	desk := newStubDesktop(apps)
	eng := &stubEngine{}

	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              desk,
		Engine:               eng,
		DisableReconnectLoop: true,
	})
	if err != nil {
		t.Fatalf("appcore.New: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	waitUntil(t, 5*time.Second, "10 apps discovered & default source seeded", func() bool {
		eng.mu.Lock()
		nSrc := len(eng.addedSources)
		eng.mu.Unlock()
		return core.Snapshot().Launchpad.TotalApps == 10 && nSrc >= 1
	})

	// 1. Verify Windows vs WSL auto-categorization and AppsExpanded == true (all 8 WinTools shown without 5-item cap).
	vm := core.Snapshot()
	if !vm.AppsExpanded {
		t.Errorf("SHOW-ALL-APPS VIOLATION: AppsExpanded=%v, want true by default", vm.AppsExpanded)
	}
	var wslCatFound, winCatFound bool
	for _, a := range vm.CatalogApps {
		if a.Entry.AppID == "wsl:gimp" {
			for _, sc := range a.Entry.SystemCategories {
				if sc == "WSL" {
					wslCatFound = true
				}
			}
		}
		if a.Entry.AppID == "win:app-0" {
			for _, sc := range a.Entry.SystemCategories {
				if sc == "Windows" {
					winCatFound = true
				}
			}
		}
	}
	if !wslCatFound || !winCatFound {
		t.Errorf("WSL AUTO-CAT VIOLATION: winCatFound=%v wslCatFound=%v", winCatFound, wslCatFound)
	}

	// 2. Conflict-free filters: kind:folder clears Types, ScopeContent strips kind:folder & image, ScopeApps clears file chips.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeFiles})
	_ = core.DispatchSync(appcore.Action{
		Type: appcore.ActionSetFilterChips,
		FilterChips: model.QueryFilters{
			Kinds:    []model.EntryKindFilter{model.EntryKindFolder},
			Types:    []model.TypeGroup{model.TypeGroupImage},
			Modified: []model.TimeRangeFilter{{RawExpr: "today"}},
		},
	})
	chips := core.Snapshot().FilterChips
	if len(chips.Kinds) == 1 && chips.Kinds[0] == model.EntryKindFolder && len(chips.Types) > 0 {
		t.Errorf("FILTER CONFLICT VIOLATION: kind:folder retained incompatible Types=%v", chips.Types)
	}
	_ = core.DispatchSync(appcore.Action{
		Type: appcore.ActionSetFilterChips,
		FilterChips: model.QueryFilters{
			Kinds: []model.EntryKindFilter{model.EntryKindFolder},
			Types: []model.TypeGroup{model.TypeGroupImage, model.TypeGroupDocument},
		},
	})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeContent})
	cChips := core.Snapshot().FilterChips
	for _, k := range cChips.Kinds {
		if k == model.EntryKindFolder {
			t.Errorf("FILTER CONFLICT VIOLATION: ScopeContent kept kind:folder")
		}
	}
	for _, tp := range cChips.Types {
		if tp == model.TypeGroupImage {
			t.Errorf("FILTER CONFLICT VIOLATION: ScopeContent kept incompatible TypeGroupImage")
		}
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	if len(core.Snapshot().FilterChips.Types) > 0 {
		t.Errorf("FILTER CONFLICT VIOLATION: ScopeApps retained file filter types")
	}

	// 3. Launchpad Folders: create by merging 2 apps, add 3rd, rename, resize 1x1 -> 2x1 -> 2x2, persist/reload, auto-dissolve.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	if err := core.DispatchSync(appcore.Action{
		Type:         appcore.ActionCreateLaunchpadFolder,
		TargetAppID:  "win:app-0",
		DraggedAppID: "win:app-1",
		Name:         "效率工具",
	}); err != nil {
		t.Fatalf("ActionCreateLaunchpadFolder: %v", err)
	}
	lp := core.Snapshot().Launchpad
	if len(lp.Folders) != 1 || len(lp.Folders[0].Apps) != 2 {
		t.Fatalf("FOLDER VIOLATION: expected 1 folder with 2 apps, got %+v", lp.Folders)
	}
	folderID := lp.Folders[0].Folder.ID
	if len(lp.AllGridItems) != 9 { // 10 apps - 2 merged + 1 folder = 9 top-level items!
		t.Errorf("FOLDER DUPLICATION VIOLATION: expected 9 top-level GridItems, got %d", len(lp.AllGridItems))
	}

	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionAddAppToFolder, FolderID: folderID, AppID: "win:app-2"}); err != nil {
		t.Fatalf("ActionAddAppToFolder: %v", err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionRenameLaunchpadFolder, FolderID: folderID, Name: "开发套件"}); err != nil {
		t.Fatalf("ActionRenameLaunchpadFolder: %v", err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: folderID, FolderSize: model.FolderSize2x1}); err != nil {
		t.Fatalf("ActionResizeLaunchpadFolder(2x1): %v", err)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: folderID, FolderSize: model.FolderSize2x2}); err != nil {
		t.Fatalf("ActionResizeLaunchpadFolder(2x2): %v", err)
	}
	if f := core.Snapshot().Launchpad.Folders[0]; f.Folder.Name != "开发套件" || f.Folder.Size != model.FolderSize2x2 || len(f.Apps) != 3 {
		t.Errorf("FOLDER UPDATE VIOLATION: got name=%q size=%q apps=%d", f.Folder.Name, f.Folder.Size, len(f.Apps))
	}

	// Verify folder persistence across reload.
	loadedState, err := persistence.LoadAppsState(paths.AppsStateFile)
	if err != nil {
		t.Fatalf("LoadAppsState after folder edits: %v", err)
	}
	if len(loadedState.Folders) != 1 || loadedState.Folders[0].Name != "开发套件" || loadedState.Folders[0].Size != model.FolderSize2x2 || len(loadedState.Folders[0].AppIDs) != 3 {
		t.Errorf("FOLDER RELOAD VIOLATION: persisted=%+v", loadedState.Folders)
	}

	// Removing down to 1 app auto-dissolves folder without losing apps!
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionRemoveAppFromFolder, FolderID: folderID, AppID: "win:app-2"})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionRemoveAppFromFolder, FolderID: folderID, AppID: "win:app-1"})
	if lpAfter := core.Snapshot().Launchpad; len(lpAfter.Folders) != 0 || len(lpAfter.AllGridItems) != 10 {
		t.Errorf("FOLDER DISSOLVE VIOLATION: folders=%d gridItems=%d (want 0 / 10)", len(lpAfter.Folders), len(lpAfter.AllGridItems))
	}

	// 4. Full 0.00 opacity support.
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0.0}); err != nil {
		t.Fatalf("ActionSetOpacity(0.0): %v", err)
	}
	if got := core.Snapshot().Opacity; got != 0.0 {
		t.Errorf("ZERO OPACITY VIOLATION: ViewModel.Opacity=%.2f, want 0.00", got)
	}

	// 5. NTFS auto-switch updates existing configured sources via SourcesUpdate + triggers auto-dismissing Toast!
	ntfsMode := model.SourceModeNTFSAccelerated
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetDefaultIndexMode, SourceMode: &ntfsMode}); err != nil {
		t.Fatalf("ActionSetDefaultIndexMode: %v", err)
	}
	waitUntil(t, 3*time.Second, "SourcesUpdate called on existing source", func() bool {
		eng.mu.Lock()
		defer eng.mu.Unlock()
		return len(eng.updatedSources) >= 1 && eng.updatedSources[0].Mode != nil && *eng.updatedSources[0].Mode == model.SourceModeNTFSAccelerated
	})

	// 6. Auto-dismiss Toast: trigger a toast via Diagnostics export and verify it clears automatically within ~3.8s!
	if err := core.DispatchSync(appcore.Action{
		Type:       appcore.ActionExportDiagnosticsJSON,
		ExportPath: filepath.Join(tmp, "diag-toast.json"),
	}); err != nil {
		t.Fatalf("ActionExportDiagnosticsJSON: %v", err)
	}
	if core.Snapshot().Toast == nil || core.Snapshot().ToastSeq == 0 {
		t.Fatalf("expected active Toast + ToastSeq > 0 after export")
	}
	waitUntil(t, 4500*time.Millisecond, "Toast auto-dismissed after ~2.8s", func() bool {
		return core.Snapshot().Toast == nil
	})
}

// TestV013_EngineContentConfigureToggleLifecycleOverIPC proves disabling and re-enabling content indexing
// over real IPC cleanly re-opens the extractor worker pool and indexes body text without daemon restart.
func TestV013_EngineContentConfigureToggleLifecycleOverIPC(t *testing.T) {
	root := t.TempDir()
	corpus := filepath.Join(root, "notes")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corpus, "alpha.txt"), []byte("unique_v013_reopen_marker_text\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	poolCfg := extractor.PoolConfig{MaxWorkers: 1}
	adapter := enginecore.NewExtractorPoolAdapterWithConfig(poolCfg)
	eng := newTestEngine(t, filepath.Join(root, "state"), filepath.Join(root, "index"), adapter, true)
	defer eng.Close()

	added, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: corpus,
		Mode:       model.SourceModeDirectoryWalk,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	mustWaitIdle(t, eng)

	var ipcAddr string
	if runtime.GOOS == "windows" {
		ipcAddr = fmt.Sprintf(`\\.\pipe\deziromenu-v013-content-%d`, time.Now().UnixNano())
	} else {
		ipcAddr = filepath.Join(root, "run", "content.sock")
	}
	srv, err := server.New(server.Options{IPCAddress: ipcAddr, Engine: eng})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	go func() { _ = srv.Serve(srvCtx) }()
	defer func() { _ = srv.Shutdown("test_done") }()

	cli := client.New(client.Options{IPCAddress: ipcAddr, ClientName: "v013-content-test", ClientVersion: model.AppVersion})
	defer func() { _ = cli.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// 1. Enable content indexing -> verify body search finds unique_v013_reopen_marker_text.
	polOn := model.DefaultContentPolicy()
	polOn.Enabled = true
	if _, err := cli.ContentConfigure(ctx, protocol.ContentConfigureParams{
		SourceID:      added.Source.SourceID,
		ContentPolicy: &polOn,
	}); err != nil {
		t.Fatalf("ContentConfigure(enable 1): %v", err)
	}
	mustWaitIdle(t, eng)

	ast, _ := query.Parse("unique_v013_reopen_marker_text")
	b1, err := cli.Search(ctx, protocol.SearchParams{RawQuery: "unique_v013_reopen_marker_text", Query: ast, Scope: model.ScopeContent, Limit: 10})
	if err != nil || len(b1.Items) != 1 {
		t.Fatalf("CONTENT ENABLE 1 FAILURE: err=%v items=%d", err, len(b1.Items))
	}

	// 2. Disable content indexing -> clears/prunes content docs & closes worker pool cleanly.
	polOff := model.DefaultContentPolicy()
	polOff.Enabled = false
	if _, err := cli.ContentConfigure(ctx, protocol.ContentConfigureParams{
		SourceID:      added.Source.SourceID,
		ContentPolicy: &polOff,
	}); err != nil {
		t.Fatalf("ContentConfigure(disable): %v", err)
	}
	mustWaitIdle(t, eng)

	// 3. Re-enable content indexing -> MUST transparently reopen extractor pool and find body text!
	if _, err := cli.ContentConfigure(ctx, protocol.ContentConfigureParams{
		SourceID:      added.Source.SourceID,
		ContentPolicy: &polOn,
	}); err != nil {
		t.Fatalf("ContentConfigure(re-enable): %v", err)
	}
	mustWaitIdle(t, eng)

	b2, err := cli.Search(ctx, protocol.SearchParams{RawQuery: "unique_v013_reopen_marker_text", Query: ast, Scope: model.ScopeContent, Limit: 10})
	if err != nil || len(b2.Items) != 1 {
		t.Fatalf("CONTENT RE-ENABLE REGRESSION: err=%v items=%d (extractor pool failed to reopen!)", err, len(b2.Items))
	}
}

// TestV013_UIOverhaulAndPackagingContracts verifies structural v0.1.3 UI & packaging requirements:
// - Topbar REMOVED Minimize button and keeps Pin/Unpin
// - Search REMOVED empty hero banner, "load more" button, and "show all apps" button; uses hover actions
// - Launchpad has drag-and-drop Folders (1x1/2x1/2x2) and ZERO ScrollView
// - Packaging bumped to 0.1.3 with NSIS Icon/UninstallIcon/MUI_ICON/MUI_UNICON and -H=windowsgui.
func TestV013_UIOverhaulAndPackagingContracts(t *testing.T) {
	root := repoRoot(t)
	read := func(parts ...string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(append([]string{root}, parts...)...))
		if err != nil {
			t.Fatalf("read %s: %v", filepath.Join(parts...), err)
		}
		return string(b)
	}

	topbar := read("internal", "ui", "mygo", "topbar.go")
	if strings.Contains(topbar, "topbar-min") || strings.Contains(topbar, "window.minimize") {
		t.Errorf("TOPBAR VIOLATION: Minimize button must be REMOVED from topbar.go")
	}
	if !strings.Contains(topbar, "topbar-pin") {
		t.Errorf("TOPBAR VIOLATION: topbar.go missing Pin/Unpin button")
	}

	search := read("internal", "ui", "mygo", "search_view.go")
	for _, forbidden := range []string{"search.load_more", "search.show_all_apps", "search.empty.title"} {
		if strings.Contains(search, forbidden) {
			t.Errorf("SEARCH UI VIOLATION: search_view.go still contains forbidden element %q", forbidden)
		}
	}
	if !strings.Contains(search, "OnHover") {
		t.Errorf("SEARCH UI VIOLATION: search_view.go missing OnHover action reveal")
	}

	lp := read("internal", "ui", "mygo", "launchpad_view.go")
	lpGrid := lp
	if idx := strings.Index(lp, "func (l *LauncherUI) renderFolderOverlay("); idx > 0 {
		lpGrid = lp[:idx]
	}
	if strings.Contains(lpGrid, "ui.ScrollView(") {
		t.Errorf("LAUNCHPAD VIOLATION: launchpad_view.go grid must NOT contain ui.ScrollView")
	}
	for _, tok := range []string{"ActionCreateLaunchpadFolder", "ActionAddAppToFolder", "ActionRenameLaunchpadFolder", "ActionResizeLaunchpadFolder"} {
		if !strings.Contains(lp, tok) {
			t.Errorf("LAUNCHPAD FOLDER VIOLATION: launchpad_view.go missing %s", tok)
		}
	}

	nsi := read("packaging", "windows", "deziromenu.nsi")
	for _, tok := range []string{"MUI_ICON", "MUI_UNICON", "Icon", "UninstallIcon", "0.1.3"} {
		if !strings.Contains(nsi, tok) {
			t.Errorf("NSIS ICON/VERSION VIOLATION: packaging/windows/deziromenu.nsi missing %q", tok)
		}
	}
	winPkg := read("packaging", "windows", "build-installer.ps1")
	if !strings.Contains(winPkg, `"0.1.3"`) || !strings.Contains(winPkg, "-H=windowsgui") {
		t.Errorf("PACKAGING VIOLATION: build-installer.ps1 must default to 0.1.3 with -H=windowsgui")
	}
	for _, rel := range [][]string{
		{"packaging", "linux", "build-deb.sh"},
		{"packaging", "linux", "build-rpm.sh"},
		{"packaging", "linux", "deziromenu.spec"},
		{"packaging", "linux", "aur", "PKGBUILD"},
		{"packaging", "linux", "aur", ".SRCINFO"},
	} {
		if !strings.Contains(read(rel...), "0.1.3") {
			t.Errorf("PACKAGING VIOLATION: %s missing version 0.1.3", filepath.Join(rel...))
		}
	}
}
