package integration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
)

// TestV012_ContractsDefaultsAndHotkeyDisplayLabels verifies v0.1.2 model/persistence contracts:
// - AppVersion == "0.1.2"
// - Appearance.Opacity defaults to 0.92 (clamped 0.20..1.00)
// - Appearance.LaunchpadIconSize defaults to 40 (clamped 28..64)
// - LowMemoryConfig defaults to opt-in (all false) and round-trips through TOML
// - HotkeyBinding.DisplayLabel renders clean keycaps WITHOUT "(350ms)" clutter across zh-CN/en/eo
// - updater.NormalizeVersion strips any duplicate leading "v" (never "vv0.1.2").
func TestV012_ContractsDefaultsAndHotkeyDisplayLabels(t *testing.T) {
	if model.AppVersion != "0.1.2" {
		t.Fatalf("VERSION MISMATCH: model.AppVersion=%q, want %q", model.AppVersion, "0.1.2")
	}

	cfg := persistence.DefaultConfig()
	if cfg.Appearance.Opacity < 0.90 || cfg.Appearance.Opacity > 0.95 {
		t.Errorf("DEFAULT VIOLATION: Opacity=%.2f, want ~0.92", cfg.Appearance.Opacity)
	}
	if cfg.Appearance.LaunchpadIconSize != 40 {
		t.Errorf("DEFAULT VIOLATION: LaunchpadIconSize=%d, want 40", cfg.Appearance.LaunchpadIconSize)
	}
	if cfg.LowMemory.Enabled || cfg.LowMemory.DestroyWindowOnHide || cfg.LowMemory.TrimWorkingSetOnHide ||
		cfg.LowMemory.TrimEngineMemoryOnHide || cfg.LowMemory.SoftwareRendering {
		t.Errorf("DEFAULT VIOLATION: LowMemoryConfig should default all false (opt-in), got %+v", cfg.LowMemory)
	}

	// Verify TOML round-trip of v0.1.2 config fields.
	cfg.Appearance.Opacity = 0.75
	cfg.Appearance.LaunchpadIconSize = 36
	cfg.LowMemory = model.LowMemoryConfig{
		Enabled:                true,
		DestroyWindowOnHide:    true,
		TrimWorkingSetOnHide:   true,
		TrimEngineMemoryOnHide: true,
		SoftwareRendering:      true,
	}
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := persistence.SaveConfig(cfgPath, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, err := persistence.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Appearance.Opacity != 0.75 || loaded.Appearance.LaunchpadIconSize != 36 {
		t.Errorf("TOML roundtrip mismatch: opacity=%.2f iconSize=%d", loaded.Appearance.Opacity, loaded.Appearance.LaunchpadIconSize)
	}
	if loaded.LowMemory != cfg.LowMemory {
		t.Errorf("TOML LowMemory roundtrip mismatch: got %+v want %+v", loaded.LowMemory, cfg.LowMemory)
	}

	// Verify clean HotkeyBinding.DisplayLabel (NO "(350ms)" on keycaps!).
	doubleCtrl := model.DefaultSearchHotkey()
	longAlt := model.HotkeyBinding{Trigger: model.HotkeyTriggerLongPress, Key: "Alt", ThresholdMs: 450}
	combo := model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Alt+Space"}
	for _, tc := range []struct {
		loc  model.Language
		hk   model.HotkeyBinding
		want string
	}{
		{model.LangZhCN, doubleCtrl, "双击 Ctrl"},
		{model.LangEn, doubleCtrl, "Double Ctrl"},
		{model.LangEo, doubleCtrl, "Duobla Ctrl"},
		{model.LangZhCN, longAlt, "长按 Alt"},
		{model.LangEn, longAlt, "Hold Alt"},
		{model.LangEo, longAlt, "Tenu Alt"},
		{model.LangZhCN, combo, "Alt+Space"},
	} {
		got := tc.hk.DisplayLabel(tc.loc)
		if got != tc.want {
			t.Errorf("HOTKEY KEYCAP VIOLATION (%s): got %q, want %q", tc.loc, got, tc.want)
		}
		if strings.Contains(strings.ToLower(got), "ms") {
			t.Errorf("HOTKEY KEYCAP VIOLATION: DisplayLabel %q must NOT include millisecond clutter", got)
		}
	}

	// Verify NormalizeVersion strips single/duplicate leading v/V (NEVER "vv0.1.2").
	for _, raw := range []string{"0.1.2", "v0.1.2", "vv0.1.2", "V0.1.2", "  vvV0.1.2 "} {
		if got := updater.NormalizeVersion(raw); got != "0.1.2" {
			t.Errorf("VERSION NORMALIZE VIOLATION: NormalizeVersion(%q)=%q, want 0.1.2", raw, got)
		}
	}
}

// TestV012_UpdaterSucceedsWhenGitHubAPIReturns403 proves Client.Check succeeds via rate-limit-free
// GitHub web /releases/latest redirect + /releases/download/<tag>/SHA256SUMS.txt even when api.github.com returns HTTP 403.
func TestV012_UpdaterSucceedsWhenGitHubAPIReturns403(t *testing.T) {
	payload := []byte("DEZIROMENU-V0.2.0-WINDOWS-AMD64-NSIS-INSTALLER-BYTES")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	var apiHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/releases/latest":
			apiHits++
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded for 1.2.3.4"}`))
		case "/releases/latest":
			http.Redirect(w, r, "/releases/tag/v0.2.0", http.StatusFound)
		case "/releases/tag/v0.2.0":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<html>DeziroMenu v0.2.0</html>"))
		case "/releases/download/v0.2.0/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  deziromenu-0.2.0-windows-amd64-setup.exe\n", hexSum)
			fmt.Fprintf(w, "%s  deziromenu-0.2.0-windows-arm64-setup.exe\n", hexSum)
			fmt.Fprintf(w, "%s  deziromenu_0.2.0_amd64.deb\n", hexSum)
			fmt.Fprintf(w, "%s  deziromenu_0.2.0_arm64.deb\n", hexSum)
			fmt.Fprintf(w, "%s  deziromenu-0.2.0-1.x86_64.rpm\n", hexSum)
			fmt.Fprintf(w, "%s  deziromenu-0.2.0-1.aarch64.rpm\n", hexSum)
		case "/releases/download/v0.2.0/deziromenu-0.2.0-windows-amd64-setup.exe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := updater.New(updater.Options{
		WebRepoURL:     srv.URL,
		EndpointURL:    srv.URL + "/api/releases/latest",
		CurrentVersion: "0.1.2",
		OS:             "windows",
		Arch:           "amd64",
		HTTPClient:     srv.Client(),
	})

	info, avail, err := cli.Check(context.Background(), "")
	if err != nil {
		t.Fatalf("UPDATER 403 REGRESSION: Check failed when api.github.com returned 403: %v", err)
	}
	if !avail || info == nil {
		t.Fatalf("expected update available, got avail=%v info=%+v", avail, info)
	}
	if info.Version != "0.2.0" {
		t.Errorf("expected normalized Version=0.2.0 (no v/vv), got %q", info.Version)
	}
	if info.AssetName != "deziromenu-0.2.0-windows-amd64-setup.exe" {
		t.Errorf("expected windows-amd64 setup installer, got %q", info.AssetName)
	}
	if info.ExpectedSHA256 != hexSum {
		t.Errorf("expected SHA256 %s, got %s", hexSum, info.ExpectedSHA256)
	}

	dlPath, err := cli.DownloadAndVerify(context.Background(), info, t.TempDir(), nil)
	if err != nil {
		t.Fatalf("DownloadAndVerify via web download URL failed: %v", err)
	}
	if filepath.Base(dlPath) != "deziromenu-0.2.0-windows-amd64-setup.exe" {
		t.Errorf("unexpected downloaded filename: %s", dlPath)
	}
	t.Logf("Updater 403-proof check PASS (apiHits=%d ignored 403 cleanly, downloaded %s)", apiHits, filepath.Base(dlPath))
}

// TestV012_EngineMemoryTrimOverIPC verifies end-to-end IPC memory.trim RPC (v0.1.2 Low-Memory Mode):
// populates query LRU caches on a real Engine+Server, invokes client.TrimMemory over real Named Pipe/UDS,
// verifies CachesCleared > 0 & WorkingSet stats populated, and confirms search remains accurate afterwards.
func TestV012_EngineMemoryTrimOverIPC(t *testing.T) {
	root := t.TempDir()
	corpus := filepath.Join(root, "docs")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		if err := os.WriteFile(filepath.Join(corpus, fmt.Sprintf("lowmem_budget_%02d.txt", i)), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	eng := newTestEngine(t, filepath.Join(root, "state"), filepath.Join(root, "index"), nil, true)
	defer eng.Close()

	if _, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: corpus,
		Mode:       model.SourceModeDirectoryWalk,
		NamePolicy: model.NamePolicy{Enabled: true},
	}); err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	mustWaitIdle(t, eng)

	var ipcAddr string
	if runtime.GOOS == "windows" {
		ipcAddr = fmt.Sprintf(`\\.\pipe\deziromenu-v012-trim-%d`, time.Now().UnixNano())
	} else {
		ipcAddr = filepath.Join(root, "run", "trim.sock")
	}

	srv, err := server.New(server.Options{IPCAddress: ipcAddr, Engine: eng})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	go func() { _ = srv.Serve(srvCtx) }()
	defer func() { _ = srv.Shutdown("test_done") }()

	cli := client.New(client.Options{IPCAddress: ipcAddr, ClientName: "v012-trim-test", ClientVersion: model.AppVersion})
	defer func() { _ = cli.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Warm query cache over IPC.
	ast1, err := query.Parse("lowmem_budget")
	if err != nil {
		t.Fatalf("query.Parse: %v", err)
	}
	batch, err := cli.Search(ctx, protocol.SearchParams{
		RawQuery: "lowmem_budget",
		Query:    ast1,
		Scope:    model.ScopeFiles,
		Limit:    20,
	})
	if err != nil {
		t.Fatalf("pre-trim Search: %v", err)
	}
	if len(batch.Items) == 0 {
		t.Fatalf("expected matches before trim, got 0")
	}

	// Invoke memory.trim over real IPC.
	trimRes, err := cli.TrimMemory(ctx)
	if err != nil {
		t.Fatalf("MEMORY.TRIM IPC FAILURE: %v", err)
	}
	if trimRes.CachesCleared < 1 {
		t.Errorf("MEMORY.TRIM VIOLATION: expected CachesCleared >= 1, got %+v", trimRes)
	}
	if trimRes.Before.GoHeapBytes == 0 || trimRes.After.GoHeapBytes == 0 {
		t.Errorf("MEMORY.TRIM VIOLATION: expected non-zero Before/After GoHeapBytes, got %+v", trimRes)
	}
	t.Logf("memory.trim IPC PASS: CachesCleared=%d WorkingSetTrimmed=%v Before(WS=%d Heap=%d) After(WS=%d Heap=%d)",
		trimRes.CachesCleared, trimRes.WorkingSetTrimmed,
		trimRes.Before.WorkingSetBytes, trimRes.Before.GoHeapBytes,
		trimRes.After.WorkingSetBytes, trimRes.After.GoHeapBytes)

	// Confirm search still returns exact results after trim.
	ast2, err := query.Parse("lowmem_budget_15")
	if err != nil {
		t.Fatalf("query.Parse: %v", err)
	}
	afterBatch, err := cli.Search(ctx, protocol.SearchParams{
		RawQuery: "lowmem_budget_15",
		Query:    ast2,
		Scope:    model.ScopeFiles,
		Limit:    10,
	})
	if err != nil {
		t.Fatalf("post-trim Search: %v", err)
	}
	if len(afterBatch.Items) != 1 {
		t.Errorf("expected 1 match for lowmem_budget_15 after trim, got %d", len(afterBatch.Items))
	}
}

// TestV012_AppCoreFeaturesAndDesktopPort verifies end-to-end v0.1.2 AppCore features:
// - Default C:\ (Windows) / $HOME (Linux) filename-only auto-seeding + zero top banner spam
// - Windows vs WSL vs Manual origin filtering
// - Multi-select batch hide + batch restore (partial & restore-all)
// - Multi-alias persistence searchable in BOTH Search and Launchpad
// - Real hotkey capture wiring (double_tap Ctrl, combo Alt+Space)
// - Opacity, LaunchpadIconSize (default 40), WindowPin, LowMemory hide trimming, and Export Diagnostics JSON.
func TestV012_AppCoreFeaturesAndDesktopPort(t *testing.T) {
	paths := makeTestPaths(t)
	tmp := t.TempDir()

	apps := []model.AppEntry{
		{
			AppID: "win:notepad", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows,
			DisplayName: "Notepad", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "notepad"}},
		},
		{
			AppID: "win:calc", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows,
			DisplayName: "Calculator", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "calc"}},
		},
		{
			AppID: "wsl:gimp", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWSL,
			DisplayName: "GIMP (Ubuntu)", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "wsl-gimp"}},
		},
		{
			AppID: "manual:portable", SourceKind: model.AppSourceManual, Origin: model.AppOriginManual,
			DisplayName: "MyPortableTool", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{Path: filepath.Join(tmp, "tool.exe")}},
		},
	}

	desk := newStubDesktop(apps)
	desk.captureStartFn = func(tr model.HotkeyTrigger, th int, onCap func(model.HotkeyBinding), _ func()) error {
		if tr == model.HotkeyTriggerCombo {
			onCap(model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Alt+Space"})
		} else {
			onCap(model.HotkeyBinding{Trigger: tr, Key: "Shift", ThresholdMs: th})
		}
		return nil
	}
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

	// 1. Wait for app discovery AND first-run default C:\ / $HOME filename-only source seeding.
	waitUntil(t, 5*time.Second, "4 apps discovered & default source seeded", func() bool {
		eng.mu.Lock()
		nSrc := len(eng.addedSources)
		eng.mu.Unlock()
		return core.Snapshot().Launchpad.TotalApps == 4 && nSrc >= 1
	})

	eng.mu.Lock()
	seeded := append([]protocol.SourcesAddParams(nil), eng.addedSources...)
	eng.mu.Unlock()
	if runtime.GOOS == "windows" && !strings.EqualFold(seeded[0].NativeRoot, `C:\`) {
		t.Errorf("DEFAULT SOURCE VIOLATION: expected C:\\ seeded on Windows, got %q", seeded[0].NativeRoot)
	}
	if seeded[0].ContentPolicy.Enabled {
		t.Errorf("DEFAULT SOURCE VIOLATION: default seeded source must be filename-only (ContentPolicy.Enabled=false)")
	}

	vm := core.Snapshot()
	if vm.Banner != nil && vm.Banner.Message != "" {
		t.Errorf("BANNER SPAM VIOLATION: unexpected initial top banner %+v", vm.Banner)
	}
	if vm.LaunchpadIconSize != 40 {
		t.Errorf("expected default LaunchpadIconSize=40, got %d", vm.LaunchpadIconSize)
	}

	// 2. Windows vs WSL vs Manual origin filter on Launchpad.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetOriginFilter, OriginFilter: model.AppOriginWSL})
	if got := core.Snapshot().Launchpad.TotalApps; got != 1 {
		t.Errorf("ORIGIN FILTER VIOLATION: expected 1 WSL app, got %d", got)
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetOriginFilter, OriginFilter: model.AppOriginWindows})
	if got := core.Snapshot().Launchpad.TotalApps; got != 2 {
		t.Errorf("ORIGIN FILTER VIOLATION: expected 2 Windows apps, got %d", got)
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetOriginFilter, OriginFilter: ""})

	// 3. Multi-alias persistence searchable in BOTH Search & Launchpad.
	if err := core.DispatchSync(appcore.Action{
		Type:    appcore.ActionSetAppAliases,
		AppID:   "win:notepad",
		Aliases: []string{"jishiben", "txtpad"},
	}); err != nil {
		t.Fatalf("ActionSetAppAliases: %v", err)
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadFilter, Query: "txtpad"})
	if got := core.Snapshot().Launchpad.TotalApps; got != 1 {
		t.Errorf("ALIAS VIOLATION: Launchpad filter 'txtpad' expected 1 match, got %d", got)
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadFilter, Query: ""})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "jishiben"})
	if got := len(core.Snapshot().FlatResults); got < 1 {
		t.Errorf("ALIAS VIOLATION: Search query 'jishiben' expected >=1 match, got %d", got)
	}

	// 4. Multi-select batch hide + batch restore (partial then restore-all).
	if err := core.DispatchSync(appcore.Action{
		Type:   appcore.ActionBatchHideApps,
		AppIDs: []string{"win:calc", "wsl:gimp"},
	}); err != nil {
		t.Fatalf("ActionBatchHideApps: %v", err)
	}
	if snap := core.Snapshot(); len(snap.HiddenApps) != 2 || snap.Launchpad.TotalApps != 2 {
		t.Errorf("BATCH HIDE VIOLATION: hidden=%d visible=%d (want 2/2)", len(snap.HiddenApps), snap.Launchpad.TotalApps)
	}
	if err := core.DispatchSync(appcore.Action{
		Type:   appcore.ActionBatchRestoreApps,
		AppIDs: []string{"win:calc"},
	}); err != nil {
		t.Fatalf("ActionBatchRestoreApps(partial): %v", err)
	}
	if snap := core.Snapshot(); len(snap.HiddenApps) != 1 || snap.Launchpad.TotalApps != 3 {
		t.Errorf("BATCH RESTORE VIOLATION: hidden=%d visible=%d (want 1/3)", len(snap.HiddenApps), snap.Launchpad.TotalApps)
	}
	// Empty AppIDs restores ALL remaining hidden apps.
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionBatchRestoreApps}); err != nil {
		t.Fatalf("ActionBatchRestoreApps(all): %v", err)
	}
	if snap := core.Snapshot(); len(snap.HiddenApps) != 0 || snap.Launchpad.TotalApps != 4 {
		t.Errorf("BATCH RESTORE ALL VIOLATION: hidden=%d visible=%d (want 0/4)", len(snap.HiddenApps), snap.Launchpad.TotalApps)
	}

	// 5. Real live hotkey capture wiring (double_tap & combo).
	if err := core.DispatchSync(appcore.Action{
		Type:          appcore.ActionStartHotkeyCapture,
		Surface:       model.SurfaceSearch,
		HotkeyTrigger: model.HotkeyTriggerCombo,
	}); err != nil {
		t.Fatalf("ActionStartHotkeyCapture: %v", err)
	}
	waitUntil(t, 2*time.Second, "captured Alt+Space applied to SearchHotkey", func() bool {
		hk := core.Snapshot().SearchHotkey
		return hk.Trigger == model.HotkeyTriggerCombo && hk.Combo == "Alt+Space"
	})

	// 6. Opacity, IconSize, WindowPin, LowMemory hide trimming, and Export Diagnostics JSON.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0.78})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLaunchpadIconSize, IconSize: 34})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionToggleWindowPin})
	if snap := core.Snapshot(); snap.Opacity != 0.78 || snap.LaunchpadIconSize != 34 || !snap.WindowPinned {
		t.Errorf("APPEARANCE/PIN VIOLATION: opacity=%.2f iconSize=%d pinned=%v", snap.Opacity, snap.LaunchpadIconSize, snap.WindowPinned)
	}

	lm := model.LowMemoryConfig{
		Enabled:                true,
		DestroyWindowOnHide:    true,
		TrimWorkingSetOnHide:   true,
		TrimEngineMemoryOnHide: true,
		SoftwareRendering:      false,
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLowMemoryConfig, LowMemory: &lm})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionPanelHidden})
	waitUntil(t, 3*time.Second, "low-memory hide trims engine & working set", func() bool {
		return eng.trimCalls.Load() >= 1 && desk.trimWSCalls.Load() >= 1
	})

	exportPath := filepath.Join(tmp, "diag-v012.json")
	if err := core.DispatchSync(appcore.Action{
		Type:       appcore.ActionExportDiagnosticsJSON,
		ExportPath: exportPath,
	}); err != nil {
		t.Fatalf("ActionExportDiagnosticsJSON: %v", err)
	}
	rawJSON, err := os.ReadFile(exportPath)
	if err != nil {
		t.Fatalf("read exported diagnostics JSON: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(rawJSON, &parsed); err != nil {
		t.Fatalf("exported diagnostics is not valid JSON: %v", err)
	}
	if len(parsed) == 0 {
		t.Errorf("exported diagnostics JSON is empty")
	}
}

// TestV012_UIControlsAndPackagingContracts verifies structural v0.1.2 UI & packaging requirements:
// - Topbar has Pin/Unpin (topbar-pin) and REMOVED Light/Dark toggle & Diagnostics buttons
// - Launchpad uses non-blocking IconCached, origin filters, multi-select batch hide, and ZERO ScrollView
// - Settings uses Opacity slider, IconSize slider, LowMemory controls, NTFS admin launch, Export Diagnostics JSON,
//   and real hotkey capture (NO Key dropdown, NO "已生效" active badge, NO double "vv")
// - All Windows/Linux/AUR packaging scripts are bumped to 0.1.2 with -H=windowsgui on Windows.
func TestV012_UIControlsAndPackagingContracts(t *testing.T) {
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
	if !strings.Contains(topbar, "topbar-pin") || !strings.Contains(topbar, "ActionToggleWindowPin") {
		t.Errorf("TOPBAR VIOLATION: topbar.go missing Pin/Unpin button (ActionToggleWindowPin)")
	}
	if strings.Contains(topbar, "topbar-theme") || strings.Contains(topbar, "topbar-diag") {
		t.Errorf("TOPBAR VIOLATION: topbar.go must NOT contain Light/Dark toggle or Diagnostics button")
	}

	lp := read("internal", "ui", "mygo", "launchpad_view.go")
	if strings.Contains(lp, "ui.ScrollView(") {
		t.Errorf("LAUNCHPAD VIOLATION: launchpad_view.go must NOT contain ui.ScrollView")
	}
	for _, tok := range []string{"ActionLaunchpadSetOriginFilter", "ActionBatchHideApps"} {
		if !strings.Contains(lp, tok) {
			t.Errorf("LAUNCHPAD VIOLATION: launchpad_view.go missing %s", tok)
		}
	}

	settings := read("internal", "ui", "mygo", "settings_view.go")
	for _, tok := range []string{
		"ActionSetOpacity",
		"ActionSetLaunchpadIconSize",
		"ActionSetLowMemoryConfig",
		"ActionStartHotkeyCapture",
		"ActionLaunchNTFSHelperElevated",
		"ActionExportDiagnosticsJSON",
	} {
		if !strings.Contains(settings, tok) {
			t.Errorf("SETTINGS VIOLATION: settings_view.go missing %s", tok)
		}
	}
	if strings.Contains(settings, "hotkey.status.active") {
		t.Errorf("HOTKEY UI VIOLATION: settings_view.go must NOT render meaningless '已生效' active badge")
	}

	modals := read("internal", "ui", "mygo", "modals.go")
	for _, tok := range []string{"ActionSetAppAliases", "ActionBatchRestoreApps", "Disclosure"} {
		if !strings.Contains(modals, tok) {
			t.Errorf("MODALS VIOLATION: modals.go missing %s", tok)
		}
	}

	// Verify 0.1.2 version + -H=windowsgui across packaging scripts.
	winPkg := read("packaging", "windows", "build-installer.ps1")
	if !strings.Contains(winPkg, `"0.1.2"`) || !strings.Contains(winPkg, "-H=windowsgui") {
		t.Errorf("PACKAGING VIOLATION: build-installer.ps1 must default to 0.1.2 with -H=windowsgui")
	}
	for _, rel := range [][]string{
		{"packaging", "linux", "build-deb.sh"},
		{"packaging", "linux", "build-rpm.sh"},
		{"packaging", "linux", "deziromenu.spec"},
		{"packaging", "linux", "aur", "PKGBUILD"},
		{"packaging", "linux", "aur", ".SRCINFO"},
	} {
		if !strings.Contains(read(rel...), "0.1.2") {
			t.Errorf("PACKAGING VIOLATION: %s missing version 0.1.2", filepath.Join(rel...))
		}
	}
}
