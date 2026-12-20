package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	enginecore "github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
)

// Permanent CI Historical Regression Suite (REG-001 .. REG-064).
// Every real bug fixed from v0.0.1 through v0.1.6 (and all future releases) MUST have a
// numbered regression test here executed automatically by CI on Windows and Ubuntu Linux.

func readRepoSource(t *testing.T, parts ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(append([]string{repoRoot(t)}, parts...)...))
	if err != nil {
		t.Fatalf("read %s: %v", filepath.Join(parts...), err)
	}
	return string(b)
}

// REG-001: WaitIdle returned before popped content task & publishSnapshot completed.
func TestREG_001_WaitIdleContentPublishRace(t *testing.T) {
	root := t.TempDir()
	corpus := filepath.Join(root, "docs")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(corpus, "reg001.txt"), []byte("reg001_atomic_waitidle_token\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	adapter := enginecore.NewExtractorPoolAdapterWithConfig(extractor.PoolConfig{MaxWorkers: 1})
	eng := newTestEngine(t, filepath.Join(root, "state"), filepath.Join(root, "index"), adapter, true)
	defer eng.Close()

	pol := model.DefaultContentPolicy()
	pol.Enabled = true
	if _, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    corpus,
		Mode:          model.SourceModeDirectoryWalk,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: pol,
	}); err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	mustWaitIdle(t, eng)

	ast, _ := query.Parse("reg001_atomic_waitidle_token")
	batch := eng.Search(context.Background(), model.SearchRequest{
		Query: ast,
		Scope: model.ScopeContent,
		Limit: 10,
	})
	if len(batch.Items) != 1 {
		t.Fatalf("REG-001 REGRESSION: WaitIdle returned before content publish finished: items=%d", len(batch.Items))
	}
}

// REG-002: Windows overlapped Named Pipe disconnect / concurrent IPC stability.
func TestREG_002_IPCConcurrentReliability(t *testing.T) {
	root := t.TempDir()
	eng := newTestEngine(t, filepath.Join(root, "state"), filepath.Join(root, "index"), nil, true)
	defer eng.Close()

	var ipcAddr string
	if runtime.GOOS == "windows" {
		ipcAddr = fmt.Sprintf(`\\.\pipe\deziromenu-reg002-%d`, time.Now().UnixNano())
	} else {
		ipcAddr = filepath.Join(root, "run", "reg002.sock")
	}
	srv, err := server.New(server.Options{IPCAddress: ipcAddr, Engine: eng})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	go func() { _ = srv.Serve(srvCtx) }()
	defer func() { _ = srv.Shutdown("reg002") }()

	cli := client.New(client.Options{IPCAddress: ipcAddr, ClientName: "reg002", ClientVersion: model.AppVersion})
	defer func() { _ = cli.Close() }()

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := cli.Hello(ctx); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("REG-002 REGRESSION: IPC concurrent Hello failed: %v", err)
	}
}

// REG-003: Linux pathToFileURI percent-encoded Windows drive backslashes as %5C.
func TestREG_003_FileURIWindowsDriveBackslash(t *testing.T) {
	got, err := desktop.FormatCopyPayload(model.ActionCopyURI, `C:\Users\Alice\my doc.txt`, nil, "")
	if err != nil {
		t.Fatalf("FormatCopyPayload: %v", err)
	}
	if strings.Contains(strings.ToUpper(got), "%5C") || got != "file:///C:/Users/Alice/my%20doc.txt" {
		t.Errorf("REG-003 REGRESSION: FormatCopyPayload(ActionCopyURI)=%q, want file:///C:/Users/Alice/my%%20doc.txt", got)
	}
}

// REG-004: DZN2 concurrent publishSnapshot cleared e.entries before currentSnap swap, losing concurrent AddSource entries.
func TestREG_004_DZN2ConcurrentPublishSnapshotDataLoss(t *testing.T) {
	root := t.TempDir()
	dirA := filepath.Join(root, "srcA")
	dirB := filepath.Join(root, "srcB")
	_ = os.MkdirAll(dirA, 0o755)
	_ = os.MkdirAll(dirB, 0o755)
	for i := 0; i < 40; i++ {
		_ = os.WriteFile(filepath.Join(dirA, fmt.Sprintf("reg004_alpha_%02d.txt", i)), []byte("a"), 0o644)
		_ = os.WriteFile(filepath.Join(dirB, fmt.Sprintf("reg004_beta_%02d.txt", i)), []byte("b"), 0o644)
	}
	eng := newTestEngine(t, filepath.Join(root, "state"), filepath.Join(root, "index"), nil, true)
	defer eng.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = eng.AddSource(protocol.SourcesAddParams{NativeRoot: dirA, NamePolicy: model.NamePolicy{Enabled: true}})
	}()
	go func() {
		defer wg.Done()
		_, _ = eng.AddSource(protocol.SourcesAddParams{NativeRoot: dirB, NamePolicy: model.NamePolicy{Enabled: true}})
	}()
	wg.Wait()
	mustWaitIdle(t, eng)

	for _, needle := range []string{"reg004_alpha_20", "reg004_beta_20"} {
		ast, _ := query.Parse(needle)
		b := eng.Search(context.Background(), model.SearchRequest{Query: ast, Scope: model.ScopeFiles, Limit: 5})
		if len(b.Items) != 1 {
			t.Fatalf("REG-004 REGRESSION: concurrent AddSource lost %s (count=%d)", needle, len(b.Items))
		}
	}
}

// REG-005: v0.0.1 -> v0.1.0 config migration overwrote legacy theme="dark" with color_scheme="system".
func TestREG_005_LegacyThemeDarkMigration(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	legacy := "schema_version = 1\n[appearance]\ntheme = \"dark\"\n"
	if err := os.WriteFile(cfgPath, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := persistence.LoadConfig(cfgPath)
	if err != nil {
		t.Fatalf("LoadConfig(legacy): %v", err)
	}
	if loaded.Appearance.ColorScheme != model.ColorSchemeDark {
		t.Errorf("REG-005 REGRESSION: legacy theme=\"dark\" migrated to ColorScheme=%q, want dark", loaded.Appearance.ColorScheme)
	}
}

// REG-006: Default language accidentally resolving to Esperanto (eo) and tray menu not synced to ActiveLocale.
func TestREG_006_DefaultLocaleNeverEsperantoAndTraySynced(t *testing.T) {
	for _, env := range []string{"DEZIROMENU_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		t.Setenv(env, "")
	}
	cfg := persistence.DefaultConfig()
	if cfg.Appearance.Language != model.LangSystem {
		t.Errorf("REG-006 REGRESSION: default language=%q, want system", cfg.Appearance.Language)
	}
	if got := i18n.ResolveLocale(model.LangSystem, ""); got == model.LangEo {
		t.Errorf("REG-006 REGRESSION: ResolveLocale(system, \"\") falsely resolved to Esperanto (eo)")
	}
	for _, raw := range []string{"C", "POSIX", "ja_JP.UTF-8", ""} {
		if got := i18n.ResolveLocale(model.LangSystem, raw); got == model.LangEo {
			t.Errorf("REG-006 REGRESSION: ResolveLocale(system, %q) returned eo", raw)
		}
	}
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	if !strings.Contains(mainSrc, "OnLocaleChanged:") || !strings.Contains(mainSrc, "tray.SetMenu(") {
		t.Errorf("REG-006 REGRESSION: cmd/deziromenu/main.go missing dynamic tray menu locale sync")
	}
}

// REG-007: Windows console window flash on startup or child spawns (missing -H=windowsgui or combining DETACHED_PROCESS).
func TestREG_007_WindowsNoConsoleFlashFlags(t *testing.T) {
	if !strings.Contains(readRepoSource(t, "Makefile"), "-H=windowsgui") {
		t.Errorf("REG-007 REGRESSION: Makefile missing -H=windowsgui")
	}
	if !strings.Contains(readRepoSource(t, "packaging", "windows", "build-installer.ps1"), "-H=windowsgui") {
		t.Errorf("REG-007 REGRESSION: build-installer.ps1 missing -H=windowsgui")
	}
	for _, rel := range [][]string{
		{"internal", "extractor", "proc_windows.go"},
		{"cmd", "deziromenuctl", "spawn_windows.go"},
		{"cmd", "deziromenu", "daemon_windows.go"},
	} {
		src := readRepoSource(t, rel...)
		if !strings.Contains(src, "CREATE_NO_WINDOW") && !strings.Contains(src, "0x08000000") {
			t.Errorf("REG-007 REGRESSION: %s missing CREATE_NO_WINDOW", filepath.Join(rel...))
		}
		if strings.Contains(src, "windows.DETACHED_PROCESS") {
			t.Errorf("REG-007 REGRESSION: %s combines DETACHED_PROCESS with CREATE_NO_WINDOW", filepath.Join(rel...))
		}
	}
}

// REG-008: O(N) Launchpad slice deep-copy on every page flip causing UI lag.
func TestREG_008_LaunchpadO1ZeroCopyPaging(t *testing.T) {
	paths := makeTestPaths(t)
	apps := make([]model.AppEntry, 0, 400)
	for i := 0; i < 400; i++ {
		apps = append(apps, model.AppEntry{
			AppID: fmt.Sprintf("reg008-%03d", i), SourceKind: model.AppSourceSystem, DisplayName: fmt.Sprintf("App %03d", i), Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: fmt.Sprintf("p%03d", i)}},
		})
	}
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: newStubDesktop(apps), Engine: &stubEngine{}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()
	waitUntil(t, 5*time.Second, "400 apps ready", func() bool { return core.Snapshot().Launchpad.TotalApps == 400 })
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenLaunchpad})

	start := time.Now()
	for i := 0; i < 100; i++ {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: i % 10})
	}
	if dur := time.Since(start); dur > 500*time.Millisecond {
		t.Errorf("REG-008 REGRESSION: 100 Launchpad page flips took %v (expected O(1) <500ms even under -race)", dur)
	}
}

// REG-009: Missing i18n keys and %!(EXTRA ...) printf format-verb mismatch (e.g. toast.copied_command).
func TestREG_009_I18nNoMissingKeysOrExtraFormatVerbs(t *testing.T) {
	for _, loc := range []model.Language{model.LangZhCN, model.LangEn, model.LangEo} {
		samples := []string{
			i18n.Tf(loc, "toast.copied_command", "deziromenu --search"),
			i18n.Tf(loc, "search.status.done", 42, 3),
			i18n.Tf(loc, "toast.ntfs_switched", 1),
			i18n.Tf(loc, "scan.progress.scanning", `C:\`, 1234, i18n.T(loc, "scan.progress.mode.ntfs")),
			i18n.Tf(loc, "scan.progress.ready", `C:\`, 1234, i18n.T(loc, "scan.progress.mode.walk")),
		}
		for _, s := range samples {
			if strings.Contains(s, "%!(") {
				t.Errorf("REG-009 REGRESSION (%s): malformed printf output %q", loc, s)
			}
		}
	}
}

// REG-010: Double-"v" version rendering ("vv0.1.1").
func TestREG_010_NoDoubleVVersion(t *testing.T) {
	for _, in := range []string{"v0.1.4", "vv0.1.4", "V0.1.4", "0.1.4"} {
		if got := updater.NormalizeVersion(in); got != "0.1.4" {
			t.Errorf("REG-010 REGRESSION: NormalizeVersion(%q)=%q, want 0.1.4", in, got)
		}
	}
}

// REG-011: GitHub Updater failing with HTTP 403 unauthenticated API rate limit.
func TestREG_011_UpdaterImmuneToGitHubAPI403(t *testing.T) {
	payload := []byte("reg011-installer")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/releases/latest":
			w.WriteHeader(http.StatusForbidden)
		case "/releases/latest":
			http.Redirect(w, r, "/releases/tag/v9.9.9", http.StatusFound)
		case "/releases/tag/v9.9.9":
			w.WriteHeader(http.StatusOK)
		case "/releases/download/v9.9.9/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  deziromenu-9.9.9-windows-amd64-setup.exe\n", hexSum)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cli := updater.New(updater.Options{
		WebRepoURL:     srv.URL,
		EndpointURL:    srv.URL + "/api/releases/latest",
		CurrentVersion: "0.1.4",
		OS:             "windows",
		Arch:           "amd64",
		HTTPClient:     srv.Client(),
	})
	info, avail, err := cli.Check(context.Background(), "")
	if err != nil || !avail || info == nil || info.Version != "9.9.9" {
		t.Fatalf("REG-011 REGRESSION: Check failed under API 403: err=%v avail=%v info=%+v", err, avail, info)
	}
}

// REG-012: Settings toggle/checkbox click causing ScrollView jump/reflash.
func TestREG_012_SettingsScrollStabilityContract(t *testing.T) {
	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	if !strings.Contains(uiTestSrc, "TestSettingsScrollPreservedOnToggleClick") {
		t.Errorf("REG-012 REGRESSION: TestSettingsScrollPreservedOnToggleClick missing from internal/ui/mygo/ui_test.go")
	}
}

// REG-013: Ordinary walk per-file StatFile/CreateFileW & live watcher full-shard rewrite storm.
func TestREG_013_OrdinaryWalkBatchedAndDeltaOverlay(t *testing.T) {
	walkWin := readRepoSource(t, "internal", "engine", "platform", "walk_windows.go")
	if !strings.Contains(walkWin, "FindFirstFileEx") {
		t.Errorf("REG-013 REGRESSION: walk_windows.go missing batched FindFirstFileEx")
	}
	deltaSrc := readRepoSource(t, "internal", "engine", "core", "delta.go")
	if !strings.Contains(deltaSrc, "maskedDocIDs") {
		t.Errorf("REG-013 REGRESSION: delta.go missing lightweight delta overlay")
	}
}

// REG-014: Toast notification permanently stuck (never auto-dismissing).
func TestREG_014_ToastAutoDismisses(t *testing.T) {
	paths := makeTestPaths(t)
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: newStubDesktop(nil), Engine: &stubEngine{}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionExportDiagnosticsJSON, ExportPath: filepath.Join(t.TempDir(), "d.json")})
	if core.Snapshot().Toast == nil {
		t.Fatalf("REG-014: expected initial Toast")
	}
	waitUntil(t, 4500*time.Millisecond, "REG-014 toast auto-dismiss", func() bool {
		return core.Snapshot().Toast == nil
	})
}

// REG-015: Clicking lower Search item jumping scroll to top & presence of obsolete Load More / Show All buttons.
func TestREG_015_SearchScrollAndNoObsoleteButtons(t *testing.T) {
	searchSrc := readRepoSource(t, "internal", "ui", "mygo", "search_view.go")
	for _, forbidden := range []string{"search.load_more", "search.show_all_apps", "search.empty.title"} {
		if strings.Contains(searchSrc, forbidden) {
			t.Errorf("REG-015 REGRESSION: search_view.go reintroduced %q", forbidden)
		}
	}
	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	if !strings.Contains(uiTestSrc, "TestSearchSelectLowerItemPreservesScroll") {
		t.Errorf("REG-015 REGRESSION: TestSearchSelectLowerItemPreservesScroll missing from ui_test.go")
	}
}

// REG-016: Disabling content indexing permanently closed extractor.Pool so re-enable failed silently.
func TestREG_016_ContentDisableReenableReopensExtractorPool(t *testing.T) {
	root := t.TempDir()
	corpus := filepath.Join(root, "c")
	_ = os.MkdirAll(corpus, 0o755)
	_ = os.WriteFile(filepath.Join(corpus, "doc.txt"), []byte("reg016_reopen_body_needle\n"), 0o644)

	adapter := enginecore.NewExtractorPoolAdapterWithConfig(extractor.PoolConfig{MaxWorkers: 1})
	eng := newTestEngine(t, filepath.Join(root, "state"), filepath.Join(root, "index"), adapter, true)
	defer eng.Close()

	added, err := eng.AddSource(protocol.SourcesAddParams{NativeRoot: corpus, NamePolicy: model.NamePolicy{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	mustWaitIdle(t, eng)

	on := model.DefaultContentPolicy()
	on.Enabled = true
	off := model.DefaultContentPolicy()
	off.Enabled = false
	_, _ = eng.ConfigureContent(protocol.ContentConfigureParams{SourceID: added.Source.SourceID, ContentPolicy: &on})
	mustWaitIdle(t, eng)
	_, _ = eng.ConfigureContent(protocol.ContentConfigureParams{SourceID: added.Source.SourceID, ContentPolicy: &off})
	mustWaitIdle(t, eng)
	_, _ = eng.ConfigureContent(protocol.ContentConfigureParams{SourceID: added.Source.SourceID, ContentPolicy: &on})
	mustWaitIdle(t, eng)

	ast, _ := query.Parse("reg016_reopen_body_needle")
	b := eng.Search(context.Background(), model.SearchRequest{Query: ast, Scope: model.ScopeContent, Limit: 5})
	if len(b.Items) != 1 {
		t.Fatalf("REG-016 REGRESSION: re-enabling content indexing failed: items=%d", len(b.Items))
	}
}

// REG-017: 0% opacity clamped to 0.20 or blocked by opaque veil.
func TestREG_017_ZeroPercentOpacityPreserved(t *testing.T) {
	cfg := persistence.DefaultConfig()
	cfg.Appearance.Opacity = 0.0
	p := filepath.Join(t.TempDir(), "c.toml")
	if err := persistence.SaveConfig(p, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := persistence.LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Appearance.Opacity != 0.0 {
		t.Errorf("REG-017 REGRESSION: Opacity=0.0 loaded back as %.2f", loaded.Appearance.Opacity)
	}
}

// REG-018: Minimize button on floating window & DestroyWindowOnHide exiting main process.
func TestREG_018_NoMinimizeButtonAndDestroyWindowGuard(t *testing.T) {
	topbar := readRepoSource(t, "internal", "ui", "mygo", "topbar.go")
	if strings.Contains(topbar, "topbar-min") || strings.Contains(topbar, "window.minimize") {
		t.Errorf("REG-018 REGRESSION: Minimize button returned to topbar.go")
	}
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	if !strings.Contains(mainSrc, "OnWindowAllClosed") {
		t.Errorf("REG-018 REGRESSION: cmd/deziromenu/main.go missing OnWindowAllClosed non-quitting guard")
	}
}

// REG-019: Elevated NTFS helper Named Pipe missing Medium Mandatory Integrity Label S:(ML;;NW;;;ME).
func TestREG_019_NTFSHelperMediumIntegritySDDL(t *testing.T) {
	authSrc := readRepoSource(t, "internal", "engine", "platform", "ipc_windows.go")
	if !strings.Contains(authSrc, "S:(ML;;NW;;;ME)") {
		t.Errorf("REG-019 REGRESSION: ipc_windows.go missing S:(ML;;NW;;;ME)")
	}
}

// REG-020: NTFS MFT enum allocating giant map[string]*IndexedEntry & duplicate concurrent source scans.
func TestREG_020_NTFSCompactWalkNoHeapMapAndScanGuard(t *testing.T) {
	ntfsSrc := readRepoSource(t, "internal", "engine", "seekfs", "process_windows.go")
	if !strings.Contains(ntfsSrc, "SEEKFS_MEMORY_MODE=lowmem") || !strings.Contains(ntfsSrc, "SEEKFS_STARTUP_WORKERS=1") {
		t.Errorf("REG-020 REGRESSION: seekfs must use mapped indexes and serialize builds")
	}
	engSrc := readRepoSource(t, "internal", "engine", "core", "engine.go")
	if !strings.Contains(engSrc, "scanCancel") {
		t.Errorf("REG-020 REGRESSION: engine.go missing per-source scan preemption guard")
	}
}

// REG-021: Launchpad dropdown ping-pong bounce between selected option and "all".
func TestREG_021_LaunchpadUnifiedFilterNoPingPong(t *testing.T) {
	paths := makeTestPaths(t)
	apps := []model.AppEntry{
		{AppID: "w1", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "WinApp", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "w1"}}},
		{AppID: "l1", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWSL, DisplayName: "WSLApp", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "l1"}}},
	}
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: newStubDesktop(apps), Engine: &stubEngine{}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()
	waitUntil(t, 5*time.Second, "2 apps", func() bool { return core.Snapshot().Launchpad.TotalApps == 2 })

	for _, f := range []string{"origin:windows", "origin:wsl", "pinned", "all"} {
		_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetUnifiedFilter, UnifiedFilter: f})
		if got := core.Snapshot().Launchpad.UnifiedFilter; got != f {
			t.Errorf("REG-021 REGRESSION: UnifiedFilter bounced to %q, want %q", got, f)
		}
	}
}

// REG-022: Light-mode checked Checkbox contrast & uniform sibling button styling.
func TestREG_022_LightModeCheckboxAndUniformButtonsContract(t *testing.T) {
	customIcons := readRepoSource(t, "internal", "ui", "mygo", "custom_icons.go")
	if !strings.Contains(customIcons, "renderThemedCheckbox") {
		t.Errorf("REG-022 REGRESSION: custom_icons.go missing renderThemedCheckbox for high-contrast Light-mode checkboxes")
	}
	lp := readRepoSource(t, "internal", "ui", "mygo", "launchpad_view.go")
	if !strings.Contains(lp, "renderToolbarIconBtn") && !strings.Contains(lp, "uk.toolbar().IconButton(") {
		t.Errorf("REG-022 REGRESSION: launchpad_view.go missing uniform toolbar icon buttons (uk.toolbar().IconButton / renderToolbarIconBtn)")
	}
}

// REG-023: Rapid slider dragging freezing UI/AppCore.
func TestREG_023_RapidSliderUpdatesNonBlocking(t *testing.T) {
	paths := makeTestPaths(t)
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: newStubDesktop(nil), Engine: &stubEngine{}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	// Rapid non-blocking enqueue of 30 rapid slider actions must never deadlock or block the caller.
	startEnqueue := time.Now()
	for i := 0; i < 30; i++ {
		core.Dispatch(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: float64(i) / 100.0})
	}
	if enqDur := time.Since(startEnqueue); enqDur > 50*time.Millisecond {
		t.Errorf("REG-023 REGRESSION: non-blocking Dispatch stalled caller for %v", enqDur)
	}
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetOpacity, Opacity: 0.85}); err != nil {
		t.Fatal(err)
	}
	if got := core.Snapshot().Opacity; got != 0.85 {
		t.Errorf("REG-023 REGRESSION: expected final opacity 0.85, got %.2f", got)
	}
}

// REG-024: Launchpad alias not displayed as primary label & folders not sorted alphabetically.
func TestREG_024_LaunchpadAliasPrimaryLabelAndAlphabeticalFolders(t *testing.T) {
	paths := makeTestPaths(t)
	apps := []model.AppEntry{
		{AppID: "a1", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "Zulu", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "a1"}}},
		{AppID: "a2", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "Alpha", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "a2"}}},
		{AppID: "a3", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows, DisplayName: "Omega", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "a3"}}},
	}
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: newStubDesktop(apps), Engine: &stubEngine{}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()
	waitUntil(t, 5*time.Second, "3 apps", func() bool { return core.Snapshot().Launchpad.TotalApps == 3 })

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetAppAliases, AppID: "a1", Aliases: []string{"C-Alias"}})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionCreateLaunchpadFolder, TargetAppID: "a2", DraggedAppID: "a3", Name: "A-Folder"})
	items := core.Snapshot().Launchpad.AllGridItems
	if len(items) != 2 || items[0].Kind != "folder" || items[0].Folder.Folder.Name != "A-Folder" || items[1].App.LaunchpadLabel != "C-Alias" {
		t.Errorf("REG-024 REGRESSION: expected [A-Folder, C-Alias], got %+v", items)
	}
}

// REG-025: Launchpad summon not focusing search bar automatically.
func TestREG_025_LaunchpadSummonFocusesSearchBarContract(t *testing.T) {
	lpSrc := readRepoSource(t, "internal", "ui", "mygo", "launchpad_view.go")
	if !strings.Contains(lpSrc, "l.focusLP") {
		t.Errorf("REG-025 REGRESSION: launchpad_view.go missing search field focus signal l.focusLP")
	}
	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	if !strings.Contains(uiTestSrc, "TestLaunchpadFocusesSearchInputOnOpen") {
		t.Errorf("REG-025 REGRESSION: ui_test.go missing TestLaunchpadFocusesSearchInputOnOpen")
	}
}

// REG-026: Secondary/toolbar/folder/modal buttons rendered as flat opaque #ffffff boxes under Liquid Glass.
func TestREG_026_LiquidGlassPaletteAndZeroFlatWhiteButtons(t *testing.T) {
	themeSrc := readRepoSource(t, "internal", "ui", "mygo", "theme.go")
	for _, tok := range []string{"func ApplyMaterialPalette(", "model.MaterialLiquidGlass", `mat.kit.DesktopPaint("button",`, "pal.Surface = button("} {
		if !strings.Contains(themeSrc, tok) {
			t.Errorf("REG-026 REGRESSION: theme.go missing %q for translucent Liquid Glass palette", tok)
		}
	}
	// All button variants now share a renderer. Check the material and
	// geometry contract, not the old data-export widget's function name.
	// TestLiquidGlassControlsRetainTintAndGeometry also samples the actual
	// composited pixels over two backgrounds at three configured sizes.
	buttons := readRepoSource(t, "internal", "ui", "mygo", "controls.go")
	for _, token := range []string{"p.Surface", "p.SurfaceHover", "style.Background(bg)", "style.Height(controlHeight(p))", "style.FontSize(p.FontSize)"} {
		if !strings.Contains(buttons, token) {
			t.Errorf("REG-026: missing material or size binding %q", token)
		}
	}

	// Scan every non-test Go file under internal/ui/mygo/ for hardcoded opaque #ffffff background fills.
	uiDir := filepath.Join(repoRoot(t), "internal", "ui", "mygo")
	entries, err := os.ReadDir(uiDir)
	if err != nil {
		t.Fatalf("readdir %s: %v", uiDir, err)
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".go") || strings.HasSuffix(ent.Name(), "_test.go") {
			continue
		}
		src := readRepoSource(t, "internal", "ui", "mygo", ent.Name())
		for _, forbidden := range []string{
			`style.Background(style.Hex("#ffffff"))`,
			`style.Background(style.Hex("#FFFFFF"))`,
			`style.Background(style.Hex("#fff"))`,
		} {
			if strings.Contains(src, forbidden) {
				t.Errorf("REG-026 REGRESSION: %s contains hardcoded opaque white background %s", ent.Name(), forbidden)
			}
		}
	}
}

// REG-027: Dropdown Select wrapping mid-word & Font Family picker not scrollable/searchable across all system fonts.
func TestREG_027_NoWrapSelectAndScrollableFontPicker(t *testing.T) {
	iconsSrc := readRepoSource(t, "internal", "ui", "mygo", "custom_icons.go")
	if !strings.Contains(iconsSrc, "func renderThemedSelect(") || !strings.Contains(iconsSrc, "uk.inputs().SearchSelect(") {
		t.Errorf("REG-027 REGRESSION: custom_icons.go must provide renderThemedSelect backed by authentic uk.inputs().SearchSelect")
	}
	settingsSrc := readRepoSource(t, "internal", "ui", "mygo", "settings_view.go")
	if !strings.Contains(settingsSrc, "uk.inputs().SearchSelect(") {
		t.Errorf("REG-027 REGRESSION: settings_view.go must use uk.inputs().SearchSelect for scrollable/searchable Font Family picker")
	}
	if strings.Count(settingsSrc, "renderThemedSelect(") < 5 {
		t.Errorf("REG-027 REGRESSION: settings_view.go must use renderThemedSelect for Material/Scheme/Language/TaskbarPosition/IndexMode/Trigger")
	}
	lpSrc := readRepoSource(t, "internal", "ui", "mygo", "launchpad_view.go")
	if !strings.Contains(lpSrc, "renderThemedSelect(") {
		t.Errorf("REG-027 REGRESSION: launchpad_view.go must use renderThemedSelect for unified filter dropdown")
	}
}

// REG-028: Changing LaunchpadLabelMaxChars failed to resize tile box width or recalculate grid columns/PageSize.
func TestREG_028_LaunchpadLabelMaxCharsDynamicTileAndGrid(t *testing.T) {
	lpSrc := readRepoSource(t, "internal", "ui", "mygo", "launchpad_view.go")
	if !strings.Contains(lpSrc, "func launchpadGridDims(winW, winH, iconSize, labelMaxChars int)") {
		t.Errorf("REG-028 REGRESSION: launchpad_view.go missing dynamic launchpadGridDims(winW, winH, iconSize, labelMaxChars)")
	}
	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	if !strings.Contains(uiTestSrc, "TestLaunchpadLabelLengthResizesTileAndGridLayout") {
		t.Errorf("REG-028 REGRESSION: ui_test.go missing TestLaunchpadLabelLengthResizesTileAndGridLayout")
	}

	paths := makeTestPaths(t)
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: newStubDesktop(nil), Engine: &stubEngine{}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLaunchpadLabelMaxChars, LabelMaxChars: 8})
	if got := core.Snapshot().LaunchpadLabelMaxChars; got != 8 {
		t.Errorf("REG-028 REGRESSION: expected LaunchpadLabelMaxChars=8, got %d", got)
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLaunchpadLabelMaxChars, LabelMaxChars: 22})
	if got := core.Snapshot().LaunchpadLabelMaxChars; got != 22 {
		t.Errorf("REG-028 REGRESSION: expected LaunchpadLabelMaxChars=22, got %d", got)
	}
	loaded, err := persistence.LoadConfig(paths.ConfigFile)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Appearance.LaunchpadLabelMaxChars != 22 {
		t.Errorf("REG-028 REGRESSION: persisted LaunchpadLabelMaxChars=%d, want 22", loaded.Appearance.LaunchpadLabelMaxChars)
	}
}

// REG-029: Manual apps appeared in a separate "手动" tab instead of Windows or WSL.
func TestREG_029_ManualAppsClassifiedWindowsOrWSLNoManualTab(t *testing.T) {
	// 1. Unit classification of manual entries.
	winEntry := model.AppEntry{
		AppID: "manual:win", SourceKind: model.AppSourceManual, Origin: model.AppOriginManual,
		DisplayName:  "MyWinTool",
		LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{Path: `C:\Tools\mytool.exe`}},
	}
	wslEntry := model.AppEntry{
		AppID: "manual:wsl", SourceKind: model.AppSourceManual, Origin: model.AppOriginManual,
		DisplayName: "MyWSLApp",
		LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: &model.ExecutableRef{
			Path: `C:\Windows\System32\wslg.exe`,
			Args: []string{"-d", "Ubuntu", "--", "code"},
		}},
	}
	if got := desktop.ClassifyAppOrigin(winEntry); got != model.AppOriginWindows {
		t.Errorf("REG-029 REGRESSION: manual .exe classified as %q, want %q", got, model.AppOriginWindows)
	}
	if got := desktop.ClassifyAppOrigin(wslEntry); got != model.AppOriginWSL {
		t.Errorf("REG-029 REGRESSION: manual wslg.exe classified as %q, want %q", got, model.AppOriginWSL)
	}

	// 2. AppCore classifies manual apps added via ActionAddManualApp into Windows/WSL and normalizes "origin:manual" -> "all".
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

	if err := core.DispatchSync(appcore.Action{
		Type: appcore.ActionAddManualApp,
		ManualApp: &appcore.ManualAppInput{
			DisplayName:  winEntry.DisplayName,
			LaunchTarget: winEntry.LaunchTarget,
		},
	}); err != nil {
		t.Fatalf("ActionAddManualApp(win): %v", err)
	}
	if err := core.DispatchSync(appcore.Action{
		Type: appcore.ActionAddManualApp,
		ManualApp: &appcore.ManualAppInput{
			DisplayName:  wslEntry.DisplayName,
			LaunchTarget: wslEntry.LaunchTarget,
		},
	}); err != nil {
		t.Fatalf("ActionAddManualApp(wsl): %v", err)
	}
	waitUntil(t, 5*time.Second, "2 manual apps", func() bool { return core.Snapshot().Launchpad.TotalApps == 2 })

	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "origin:windows"})
	if lp := core.Snapshot().Launchpad; lp.TotalApps != 1 || lp.AllGridItems[0].App.Entry.SourceKind != model.AppSourceManual {
		t.Errorf("REG-029 REGRESSION: expected 1 manual Windows app under origin:windows, got total=%d", lp.TotalApps)
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "origin:wsl"})
	if lp := core.Snapshot().Launchpad; lp.TotalApps != 1 || lp.AllGridItems[0].App.Entry.SourceKind != model.AppSourceManual {
		t.Errorf("REG-029 REGRESSION: expected 1 manual WSL app under origin:wsl, got total=%d", lp.TotalApps)
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionLaunchpadSetUnifiedFilter, UnifiedFilter: "origin:manual"})
	if got := core.Snapshot().Launchpad.UnifiedFilter; got != "all" {
		t.Errorf("REG-029 REGRESSION: legacy origin:manual must normalize to 'all', got %q", got)
	}

	// 3. UI Launchpad & Modals must NOT render a separate "origin:manual" option.
	lpSrc := readRepoSource(t, "internal", "ui", "mygo", "launchpad_view.go")
	if strings.Contains(lpSrc, "model.AppOriginManual") {
		t.Errorf("REG-029 REGRESSION: launchpad_view.go still references model.AppOriginManual")
	}
}

// REG-030: NTFS scan progress stuck at 0, high-alloc trigram builder, and missing exclude-before-ACL check.
func TestREG_030_LiveScanProgressAndLowRAMCountingSortDZN2(t *testing.T) {
	// 1. Verify flat 2-pass counting-sort trigram builder produces wire-identical "DZTG" bytes with low allocs.
	const n = 1500
	names := make([]string, n)
	for i := 0; i < n; i++ {
		names[i] = fmt.Sprintf("Project_Report_%04d_Quarterly_Summary.docx", i)
	}
	tb := enginecore.NewTrigramBuilder()
	for i, nm := range names {
		tb.Add(uint32(i), enginecore.FoldMatchKey(nm))
	}
	wantBlob := tb.Build().Serialize()
	var gotBlob []byte
	allocs := testing.AllocsPerRun(3, func() {
		gotBlob = enginecore.BuildSerializedTrigramsFlat(n, func(docID uint32) string {
			return names[docID]
		})
	})
	if !bytes.Equal(gotBlob, wantBlob) {
		t.Errorf("REG-030 REGRESSION: BuildSerializedTrigramsFlat wire output diverged from legacy DZTG (%d vs %d bytes)", len(gotBlob), len(wantBlob))
	}
	if allocs > 200 {
		t.Errorf("REG-030 REGRESSION: BuildSerializedTrigramsFlat allocs=%.0f (want <=200 for 1500 names)", allocs)
	}

	// 2. Progress belongs to seekfs. Scope enforcement precedes publication.
	client := readRepoSource(t, "internal", "engine", "seekfs", "search_windows.go")
	for _, guard := range []string{"platform.PathUnderRoot", "shared.EffectiveNameMembership", "shared.EffectiveContentScope"} {
		if !strings.Contains(client, guard) {
			t.Errorf("REG-030 missing result gate %s", guard)
		}
	}

	// 3. AppCore 500ms scan progress poller MUST surface live Scanning counts > 0 even without push events!
	var tick atomic.Int64
	eng := &stubEngine{
		sourcesListFn: func(context.Context) (*protocol.SourcesListResult, error) {
			return &protocol.SourcesListResult{
				Sources: []model.Source{{
					SourceID:   "src-c",
					NativeRoot: `C:\`,
					Mode:       model.SourceModeNTFSAccelerated,
				}},
				Statuses: []model.IndexStatus{{
					SourceID: "src-c",
					Mode:     model.SourceModeNTFSAccelerated,
					State:    model.SourceStateScanning,
					Counts:   model.IndexCounts{Scanned: 4000, Indexed: 0},
				}},
			}, nil
		},
		indexStatusFn: func(context.Context, string) (*protocol.IndexStatusResult, error) {
			c := tick.Add(1)
			if c <= 2 {
				return &protocol.IndexStatusResult{
					Statuses: []model.IndexStatus{{
						SourceID: "src-c",
						Mode:     model.SourceModeNTFSAccelerated,
						State:    model.SourceStateScanning,
						Counts:   model.IndexCounts{Scanned: (c + 1) * 4000, Indexed: c * 1500},
					}},
				}, nil
			}
			return &protocol.IndexStatusResult{
				Statuses: []model.IndexStatus{{
					SourceID: "src-c",
					Mode:     model.SourceModeNTFSAccelerated,
					State:    model.SourceStateReady,
					Counts:   model.IndexCounts{Scanned: 12000, Indexed: 12000},
				}},
			}, nil
		},
	}
	paths := makeTestPaths(t)
	core, err := appcore.New(appcore.CoreOptions{
		Paths:   paths,
		Desktop: newStubDesktop(nil),
		Engine:  eng,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	waitUntil(t, 4*time.Second, "live scan progress count > 0", func() bool {
		vm := core.Snapshot()
		return vm.IndexingActive && vm.IndexingScannedCount >= 4000
	})
	waitUntil(t, 4*time.Second, "scan progress completes to ready", func() bool {
		return !core.Snapshot().IndexingActive
	})
}

// REG-031: memory.trim failed to measurably shrink caches/memory, and TrimEngineMemoryOnHide required master LowMemory toggle.
func TestREG_031_EngineTrimMemoryShrinksWorkingSetAndSettingsTrimNow(t *testing.T) {
	// 1. Real IPC Engine + Client TrimMemory clears populated search caches.
	work := t.TempDir()
	corpus := filepath.Join(work, "corpus")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 60; i++ {
		_ = os.WriteFile(filepath.Join(corpus, fmt.Sprintf("trim_doc_%02d.txt", i)), []byte("hello"), 0o644)
	}
	eng := newTestEngine(t, filepath.Join(work, "state"), filepath.Join(work, "index"), nil, true)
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
		ipcAddr = fmt.Sprintf(`\\.\pipe\deziromenu-reg031-%d`, time.Now().UnixNano())
	} else {
		ipcAddr = filepath.Join(work, "reg031.sock")
	}
	srv, err := server.New(server.Options{IPCAddress: ipcAddr, Engine: eng})
	if err != nil {
		t.Fatalf("server.New: %v", err)
	}
	srvCtx, srvCancel := context.WithCancel(context.Background())
	defer srvCancel()
	go func() { _ = srv.Serve(srvCtx) }()
	defer func() { _ = srv.Shutdown("reg031") }()

	cli := client.New(client.Options{IPCAddress: ipcAddr, ClientName: "reg031", ClientVersion: model.AppVersion})
	defer cli.Close()
	for i := 0; i < 15; i++ {
		ast, _ := query.Parse(fmt.Sprintf("trim_doc_%02d", i))
		if _, err := cli.Search(context.Background(), protocol.SearchParams{
			Query:         ast,
			Scope:         model.ScopeFiles,
			Limit:         10,
			QuerySequence: uint64(i + 1),
		}); err != nil {
			t.Fatalf("Search(%d): %v", i, err)
		}
	}
	trimRes, err := cli.TrimMemory(context.Background())
	if err != nil {
		t.Fatalf("Client.TrimMemory: %v", err)
	}
	if trimRes.CachesCleared < 10 {
		t.Errorf("REG-031 REGRESSION: expected CachesCleared >= 10, got %+v", trimRes)
	}
	if runtime.GOOS == "windows" && !trimRes.WorkingSetTrimmed {
		t.Errorf("REG-031 REGRESSION: expected WorkingSetTrimmed=true on Windows, got %+v", trimRes)
	}

	// 2. AppCore ActionTrimEngineMemoryNow AND ActionPanelHidden with TrimEngineMemoryOnHide=true (even when master LowMemory.Enabled=false!).
	desk := newStubDesktop(nil)
	stubEng := &stubEngine{}
	paths := makeTestPaths(t)
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: desk, Engine: stubEng})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()
	waitUntil(t, 4*time.Second, "backend connected", func() bool { return core.Snapshot().BackendConnected })

	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionTrimEngineMemoryNow}); err != nil {
		t.Fatalf("ActionTrimEngineMemoryNow: %v", err)
	}
	waitUntil(t, 3*time.Second, "trim now invoked engine and showed toast.memory_trimmed", func() bool {
		vm := core.Snapshot()
		return stubEng.trimCalls.Load() >= 1 && vm.Toast != nil && vm.Toast.Message != ""
	})

	lm := model.LowMemoryConfig{
		Enabled:                false, // Master toggle OFF!
		TrimWorkingSetOnHide:   true,
		TrimEngineMemoryOnHide: true,
	}
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetLowMemoryConfig, LowMemory: &lm})
	beforeTrim := stubEng.trimCalls.Load()
	beforeWS := desk.trimWSCalls.Load()
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionPanelHidden})
	waitUntil(t, 3*time.Second, "hide triggers engine trim even with master toggle off", func() bool {
		return stubEng.trimCalls.Load() > beforeTrim && desk.trimWSCalls.Load() > beforeWS
	})
}

// REG-032: Auto-updater failed to stop daemon/helpers or exit self before NSIS overwrite.
func TestREG_032_AutoUpdaterFullHookOrderAndNSISTaskkill(t *testing.T) {
	tmp := t.TempDir()
	installerPath := filepath.Join(tmp, "deziromenu-0.1.5-windows-amd64-setup.exe")
	payload := []byte("reg032-verified-installer-payload")
	if err := os.WriteFile(installerPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	wantHash := hex.EncodeToString(sum[:])

	// 1. Bad SHA-256 MUST abort before StopWrites / StopEngine / LaunchInstaller / QuitSelf.
	var badCalled bool
	if err := updater.PrepareAndLaunchUpgrade(context.Background(), installerPath, strings.Repeat("0", 64), updater.UpgradeHooks{
		StopWrites: func(context.Context) error { badCalled = true; return nil },
		QuitSelf:   func() { badCalled = true },
	}); err == nil || badCalled {
		t.Fatalf("REG-032 REGRESSION: bad SHA-256 must abort before any hook runs (err=%v called=%v)", err, badCalled)
	}

	// 2. Full strict hook order: StopWrites -> CommitCheckpoint -> StopEngine -> StopAllHelpers -> LaunchInstaller -> QuitSelf.
	var seq []string
	err := updater.PrepareAndLaunchUpgrade(context.Background(), installerPath, wantHash, updater.UpgradeHooks{
		StopWrites:       func(context.Context) error { seq = append(seq, "stop_writes"); return nil },
		CommitCheckpoint: func(context.Context) error { seq = append(seq, "checkpoint"); return nil },
		StopEngine:       func(context.Context) error { seq = append(seq, "stop_engine"); return nil },
		StopAllHelpers:   func(context.Context) error { seq = append(seq, "stop_helpers"); return nil },
		LaunchInstaller:  func(context.Context, string) error { seq = append(seq, "launch"); return nil },
		QuitSelf:         func() { seq = append(seq, "quit_self") },
	})
	if err != nil {
		t.Fatalf("PrepareAndLaunchUpgrade: %v", err)
	}
	wantSeq := "stop_writes,checkpoint,stop_engine,stop_helpers,launch,quit_self"
	if strings.Join(seq, ",") != wantSeq {
		t.Errorf("REG-032 REGRESSION: hook order=%q, want %q", strings.Join(seq, ","), wantSeq)
	}

	// Upgrade must use the owned job and an installation-specific quit
	// message. The service can be shared by successive GUI processes.
	for _, installer := range []string{"deziromenu.nsi", "deziromenu.iss"} {
		src := readRepoSource(t, "packaging", "windows", installer)
		if !strings.Contains(src, "retire-seekfs-for-upgrade") {
			t.Errorf("%s does not retire the previous private controller", installer)
		}
	}
	winUpd := readRepoSource(t, "internal", "updater", "upgrade_windows.go")
	nsiSrc := readRepoSource(t, "packaging", "windows", "deziromenu.nsi")
	if strings.Contains(winUpd, "TerminateProcess") || strings.Contains(strings.ToLower(nsiSrc), "taskkill") || !strings.Contains(winUpd, "ShellExecuteW") {
		t.Error("REG-032: upgrade must not kill unrelated processes by name")
	}
	for _, tok := range []string{"--quit-installation", "!insertmacro CloseLauncher", "InstallEngineImage \"seekfs.exe\"", "InstallEngineImage \"deziromenud.exe\"", "seekfs-LICENSE", "--background"} {
		if !strings.Contains(nsiSrc, tok) {
			t.Errorf("REG-032: installer missing %q", tok)
		}
	}
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	for _, tok := range []string{"buildUpgradeHooks(", "StopAllHelpers:", "OnQuitForUpgrade:", "stopSessionOnExit", "quitting.Load()"} {
		if !strings.Contains(mainSrc, tok) {
			t.Errorf("REG-032 REGRESSION: cmd/deziromenu/main.go missing %q", tok)
		}
	}
	mainTestSrc := readRepoSource(t, "cmd", "deziromenu", "main_test.go")
	if !strings.Contains(mainTestSrc, "TestUpgradeHooksSingleStopAndOfflineTolerance") {
		t.Errorf("REG-032 REGRESSION: cmd/deziromenu/main_test.go missing TestUpgradeHooksSingleStopAndOfflineTolerance")
	}
}

// REG-033: In-app shortcuts hardcoded instead of configurable with live recording & reset defaults.
func TestREG_033_ConfigurableActionShortcutsDispatchAndReset(t *testing.T) {
	order := model.ActionShortcutOrder()
	if len(order) != 12 {
		t.Fatalf("REG-033 REGRESSION: expected 12 configurable shortcuts, got %d", len(order))
	}

	paths := makeTestPaths(t)
	desk := newStubDesktop(nil)
	desk.captureStartFn = func(_ model.HotkeyTrigger, _ int, onCap func(model.HotkeyBinding), _ func()) error {
		onCap(model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Ctrl+Shift+K"})
		return nil
	}
	core, err := appcore.New(appcore.CoreOptions{Paths: paths, Desktop: desk, Engine: &stubEngine{}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	// Set via ActionSetActionShortcut + verify persistence.
	custom := model.HotkeyBinding{Trigger: model.HotkeyTriggerCombo, Combo: "Alt+K"}
	if err := core.DispatchSync(appcore.Action{
		Type:          appcore.ActionSetActionShortcut,
		ShortcutID:    model.ShortcutFocusSearch,
		HotkeyBinding: &custom,
	}); err != nil {
		t.Fatalf("ActionSetActionShortcut: %v", err)
	}
	if got := core.Snapshot().ActionShortcuts[model.ShortcutFocusSearch].Combo; got != "Alt+K" {
		t.Errorf("REG-033 REGRESSION: focus_search=%q, want Alt+K", got)
	}

	// Set via live recorder ActionStartHotkeyCapture -> ActionCompleteHotkeyCapture.
	if err := core.DispatchSync(appcore.Action{
		Type:       appcore.ActionStartHotkeyCapture,
		ShortcutID: model.ShortcutCopyPath,
	}); err != nil {
		t.Fatalf("ActionStartHotkeyCapture(ShortcutID): %v", err)
	}
	waitUntil(t, 3*time.Second, "recorded shortcut copy_path=Ctrl+Shift+K", func() bool {
		return core.Snapshot().ActionShortcuts[model.ShortcutCopyPath].Combo == "Ctrl+Shift+K"
	})

	// Verify TOML persistence across reload.
	loaded, err := persistence.LoadConfig(paths.ConfigFile)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.Startup.ActionShortcuts[model.ShortcutFocusSearch].Combo != "Alt+K" ||
		loaded.Startup.ActionShortcuts[model.ShortcutCopyPath].Combo != "Ctrl+Shift+K" {
		t.Errorf("REG-033 REGRESSION: ActionShortcuts failed TOML round-trip: %+v", loaded.Startup.ActionShortcuts)
	}

	// Reset defaults restores all 10 bindings.
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionResetActionShortcuts}); err != nil {
		t.Fatalf("ActionResetActionShortcuts: %v", err)
	}
	defaults := model.DefaultActionShortcuts()
	if got := core.Snapshot().ActionShortcuts[model.ShortcutFocusSearch].Combo; got != defaults[model.ShortcutFocusSearch].Combo {
		t.Errorf("REG-033 REGRESSION: reset focus_search=%q, want %q", got, defaults[model.ShortcutFocusSearch].Combo)
	}

	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	if !strings.Contains(uiTestSrc, "TestConfigurableActionShortcutsDynamicDispatch") {
		t.Errorf("REG-033 REGRESSION: ui_test.go missing TestConfigurableActionShortcutsDynamicDispatch")
	}
}

// REG-034: Search "..." menu jumped to top-left (0,0) & keyboard Up/Down arrow keys did not scroll VirtualList.
func TestREG_034_AnchoredSearchMoreMenuAndArrowKeyScrollIntoView(t *testing.T) {
	iconsSrc := readRepoSource(t, "internal", "ui", "mygo", "custom_icons.go")
	if !strings.Contains(iconsSrc, "func renderAnchoredMoreMenu(") || !strings.Contains(iconsSrc, "ui.MenuBase(") {
		t.Errorf("REG-034 REGRESSION: custom_icons.go missing ui.MenuBase-backed renderAnchoredMoreMenu")
	}
	searchSrc := readRepoSource(t, "internal", "ui", "mygo", "search_view.go")
	if !strings.Contains(searchSrc, "renderAnchoredMoreMenu(") {
		t.Errorf("REG-034 REGRESSION: search_view.go missing renderAnchoredMoreMenu(")
	}
	ctrlSrc := readRepoSource(t, "internal", "ui", "mygo", "controller.go")
	for _, tok := range []string{"keyboardScrollPending", ".ScrollTo("} {
		if !strings.Contains(ctrlSrc, tok) {
			t.Errorf("REG-034 REGRESSION: controller.go missing %q", tok)
		}
	}
	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	for _, fn := range []string{"TestSearchKeyboardArrowScrollsIntoView", "TestSearchSelectLowerItemPreservesScroll"} {
		if !strings.Contains(uiTestSrc, fn) {
			t.Errorf("REG-034 REGRESSION: ui_test.go missing %s", fn)
		}
	}
}

// REG-035: Tray Quit left orphaned deziromenud.exe scanning process running in background.
func TestREG_035_LiveTrayQuitAndJobObjectTerminatesDaemon(t *testing.T) {
	daemonWinSrc := readRepoSource(t, "cmd", "deziromenu", "daemon_windows.go")
	for _, tok := range []string{
		"JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE",
		"CreateJobObject",
		"AssignProcessToJobObject",
		"TerminateJobObject",
	} {
		if !strings.Contains(daemonWinSrc, tok) {
			t.Errorf("REG-035 REGRESSION: cmd/deziromenu/daemon_windows.go missing %q", tok)
		}
	}
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	for _, tok := range []string{"daemonSup.TerminateAndClose(", "shutdownAll(\"gui_exit\")", "shutdownAll(\"upgrade_exit\")"} {
		if !strings.Contains(mainSrc, tok) {
			t.Errorf("REG-035 REGRESSION: cmd/deziromenu/main.go missing %q", tok)
		}
	}
	// Live multi-process Windows check: real deziromenud.exe bound to JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE!
	verifyLiveJobObjectKillsDaemon(t)
}

// REG-036: Editing an app alias updated Launchpad only and did not sync to Search results immediately.
func TestREG_036_AliasSynchronizedAcrossSearchAndLaunchpad(t *testing.T) {
	paths := makeTestPaths(t)
	apps := []model.AppEntry{
		{
			AppID: "win:vscode", SourceKind: model.AppSourceSystem, Origin: model.AppOriginWindows,
			DisplayName: "Visual Studio Code", Available: true,
			LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetSystemApp, SystemApp: &model.SystemAppRef{PlatformID: "vscode"}},
		},
	}
	core, err := appcore.New(appcore.CoreOptions{
		Paths:                paths,
		Desktop:              newStubDesktop(apps),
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
	waitUntil(t, 5*time.Second, "1 app discovered", func() bool { return core.Snapshot().Launchpad.TotalApps == 1 })

	// Open Search with active query matching "Visual Studio Code" BEFORE setting alias.
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionOpenSearch})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetScope, Scope: model.ScopeApps})
	_ = core.DispatchSync(appcore.Action{Type: appcore.ActionSetQuery, Query: "Visual"})
	if res := core.Snapshot().FlatResults; len(res) != 1 || res[0].DisplayName != "Visual Studio Code" {
		t.Fatalf("expected initial Search result 'Visual Studio Code', got %+v", res)
	}

	// Set alias -> BOTH Search (immediately without re-typing!) AND Launchpad must show "MyCode"!
	if err := core.DispatchSync(appcore.Action{
		Type:    appcore.ActionSetAppAliases,
		AppID:   "win:vscode",
		Aliases: []string{"MyCode", "editor"},
	}); err != nil {
		t.Fatalf("ActionSetAppAliases: %v", err)
	}
	snap := core.Snapshot()
	if len(snap.FlatResults) != 1 || snap.FlatResults[0].DisplayName != "MyCode" {
		t.Errorf("REG-036 REGRESSION: Search result DisplayName did not sync immediately on alias edit: %+v", snap.FlatResults)
	}
	if !strings.Contains(snap.FlatResults[0].DisplayPath, "Visual Studio Code") {
		t.Errorf("REG-036 REGRESSION: Search subtitle should preserve original name, got DisplayPath=%q", snap.FlatResults[0].DisplayPath)
	}
	if len(snap.Launchpad.AllGridItems) != 1 || snap.Launchpad.AllGridItems[0].App.LaunchpadLabel != "MyCode" {
		t.Errorf("REG-036 REGRESSION: LaunchpadLabel=%+v, want MyCode", snap.Launchpad.AllGridItems)
	}

	// Clearing alias reverts BOTH Search and Launchpad immediately.
	if err := core.DispatchSync(appcore.Action{Type: appcore.ActionSetAppAliases, AppID: "win:vscode", Aliases: nil}); err != nil {
		t.Fatalf("clear alias: %v", err)
	}
	snap = core.Snapshot()
	if len(snap.FlatResults) != 1 || snap.FlatResults[0].DisplayName != "Visual Studio Code" {
		t.Errorf("REG-036 REGRESSION: clearing alias did not revert Search DisplayName: %+v", snap.FlatResults)
	}
	if len(snap.Launchpad.AllGridItems) != 1 || snap.Launchpad.AllGridItems[0].App.LaunchpadLabel != "Visual Studio Code" {
		t.Errorf("REG-036 REGRESSION: clearing alias did not revert LaunchpadLabel: %+v", snap.Launchpad.AllGridItems)
	}
}

// REG-037: Numeric scan/content progress ticks rebuilt UI root and closed/jumped open dropdowns & context menus.
func TestREG_037_NumericScanUpdatesKeepStructuralRevisionConstant(t *testing.T) {
	var tick atomic.Int64
	eng := &stubEngine{
		sourcesListFn: func(context.Context) (*protocol.SourcesListResult, error) {
			return &protocol.SourcesListResult{
				Sources: []model.Source{{
					SourceID:   "src-reg037",
					NativeRoot: `C:\`,
					Mode:       model.SourceModeNTFSAccelerated,
					ContentPolicy: model.ContentPolicy{
						Enabled: true,
					},
				}},
				Statuses: []model.IndexStatus{{
					SourceID: "src-reg037",
					Mode:     model.SourceModeNTFSAccelerated,
					State:    model.SourceStateScanning,
					Stage:    model.IndexStageScanning,
					Counts:   model.IndexCounts{Scanned: 1000, Indexed: 0, PendingExtract: 10, Extracted: 0},
				}},
			}, nil
		},
		indexStatusFn: func(context.Context, string) (*protocol.IndexStatusResult, error) {
			c := tick.Add(1)
			if c <= 3 {
				return &protocol.IndexStatusResult{
					Statuses: []model.IndexStatus{{
						SourceID: "src-reg037",
						Mode:     model.SourceModeNTFSAccelerated,
						State:    model.SourceStateScanning,
						Stage:    model.IndexStageScanning,
						Counts:   model.IndexCounts{Scanned: (c + 1) * 4000, Indexed: c * 1500, PendingExtract: 10 - c*2, Extracted: c * 2},
					}},
				}, nil
			}
			return &protocol.IndexStatusResult{
				Statuses: []model.IndexStatus{{
					SourceID: "src-reg037",
					Mode:     model.SourceModeNTFSAccelerated,
					State:    model.SourceStateReady,
					Stage:    model.IndexStageReady,
					Counts:   model.IndexCounts{Scanned: 20000, Indexed: 20000, PendingExtract: 0, Extracted: 10},
				}},
			}, nil
		},
	}

	paths := makeTestPaths(t)
	core, err := appcore.New(appcore.CoreOptions{
		Paths:   paths,
		Desktop: newStubDesktop(nil),
		Engine:  eng,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	core.Start(ctx)
	defer core.Close()

	// Wait until initial scan state is loaded, then capture StructuralRevision baseline.
	waitUntil(t, 4*time.Second, "initial scanning state", func() bool {
		vm := core.Snapshot()
		return vm.BackendConnected && vm.IndexingActive && vm.IndexingScannedCount >= 1000
	})
	baseStructRev := core.Snapshot().StructuralRevision
	baseRev := core.Snapshot().Revision

	// Wait for multiple live scan + content ticks to advance and finish to Ready.
	waitUntil(t, 5*time.Second, "scan + content ticks complete to Ready", func() bool {
		vm := core.Snapshot()
		return !vm.IndexingActive && !vm.ContentIndexingActive && vm.ContentExtractedCount == 10
	})
	finalVM := core.Snapshot()
	if finalVM.Revision <= baseRev {
		t.Errorf("REG-037 REGRESSION: telemetry Revision did not advance (%d -> %d)", baseRev, finalVM.Revision)
	}
	if finalVM.StructuralRevision != baseStructRev {
		t.Errorf("REG-037 REGRESSION: numeric scan/content ticks bumped StructuralRevision (%d -> %d), which rebuilds UI root & closes menus!",
			baseStructRev, finalVM.StructuralRevision)
	}

	// Audit UI leaf signals & ui.Tester regression test.
	ctrlSrc := readRepoSource(t, "internal", "ui", "mygo", "controller.go")
	for _, tok := range []string{"scanStatusSig", "contentStatusSig", "lastStructuralRev"} {
		if !strings.Contains(ctrlSrc, tok) {
			t.Errorf("REG-037 REGRESSION: controller.go missing leaf-signal isolation %q", tok)
		}
	}
	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	if !strings.Contains(uiTestSrc, "TestNumericScanUpdatesNeverCloseDropdownOrRebuildShell") {
		t.Errorf("REG-037 REGRESSION: ui_test.go missing TestNumericScanUpdatesNeverCloseDropdownOrRebuildShell")
	}
}

// REG-038: Scan hung at final scanned number instead of emitting committing -> ready, and content extraction progress was invisible (#221).
func TestREG_038_ScanCommitReadyStagesAndLiveContentExtractionProgress(t *testing.T) {
	work := t.TempDir()
	corpus := filepath.Join(work, "docs")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		if err := os.WriteFile(filepath.Join(corpus, fmt.Sprintf("reg038_note_%02d.txt", i)), []byte(fmt.Sprintf("reg038_token_%02d content extraction progress\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	adapter := enginecore.NewExtractorPoolAdapterWithConfig(extractor.PoolConfig{MaxWorkers: 1})
	eng := newTestEngine(t, filepath.Join(work, "state"), filepath.Join(work, "index"), adapter, true)
	defer eng.Close()

	var mu sync.Mutex
	var sawCommitting, sawExtracting, sawFinalReady bool
	var maxExtracted int64
	subID, evCh, _, _ := eng.Subscribe(0)
	defer eng.Unsubscribe(subID)
	go func() {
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
			if st.Stage == model.IndexStageCommitting {
				sawCommitting = true
			}
			if st.Stage == model.IndexStageExtracting || st.Counts.PendingExtract > 0 {
				sawExtracting = true
			}
			if st.Counts.Extracted > maxExtracted {
				maxExtracted = st.Counts.Extracted
			}
			if st.State == model.SourceStateReady && st.Stage == model.IndexStageReady && st.Counts.PendingExtract == 0 && st.Counts.Extracted >= 12 {
				sawFinalReady = true
			}
			mu.Unlock()
		}
	}()

	pol := model.DefaultContentPolicy()
	pol.Enabled = true
	if _, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot:    corpus,
		Mode:          model.SourceModeDirectoryWalk,
		NamePolicy:    model.NamePolicy{Enabled: true},
		ContentPolicy: pol,
	}); err != nil {
		t.Fatalf("AddSource: %v", err)
	}
	mustWaitIdle(t, eng)
	waitUntil(t, 4*time.Second, "final ready stage with all 12 docs extracted", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return sawFinalReady
	})

	mu.Lock()
	gotCommit, gotExtract, gotMax := sawCommitting, sawExtracting, maxExtracted
	mu.Unlock()
	if !gotCommit {
		t.Errorf("REG-038 REGRESSION: expected EventIndexStatus with Stage=%q during DZN2 shard write", model.IndexStageCommitting)
	}
	if !gotExtract || gotMax < 12 {
		t.Errorf("REG-038 REGRESSION: expected live content extraction progress (sawExtracting=%v maxExtracted=%d)", gotExtract, gotMax)
	}

	// Verify UI wires contentStatusSig in both Search Content tab & Settings.
	searchSrc := readRepoSource(t, "internal", "ui", "mygo", "search_view.go")
	settingsSrc := readRepoSource(t, "internal", "ui", "mygo", "settings_view.go")
	if !strings.Contains(searchSrc, "contentStatusSig") || !strings.Contains(settingsSrc, "contentStatusSig") {
		t.Errorf("REG-038 REGRESSION: both search_view.go and settings_view.go must bind leaf contentStatusSig")
	}
}

// REG-039: Launchpad stayed fixed at 4 rows when window height stretched & partial last page collapsed into one squeezed row.
func TestREG_039_LaunchpadDynamicRowsOnResizeAndLastPageAlignment(t *testing.T) {
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	if !strings.Contains(mainSrc, "w.OnResize(") || !strings.Contains(mainSrc, "SetWindowSize(") {
		t.Errorf("REG-039 REGRESSION: cmd/deziromenu/main.go must wire w.OnResize -> launcherUI.SetWindowSize")
	}
	lpSrc := readRepoSource(t, "internal", "ui", "mygo", "launchpad_view.go")
	if !strings.Contains(lpSrc, "func launchpadGridDims(winW, winH, iconSize, labelMaxChars int)") {
		t.Errorf("REG-039 REGRESSION: launchpad_view.go missing window-height-aware launchpadGridDims")
	}
	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	if !strings.Contains(uiTestSrc, "TestLaunchpadDynamicRowsAndLastPageAlignment") {
		t.Errorf("REG-039 REGRESSION: ui_test.go missing TestLaunchpadDynamicRowsAndLastPageAlignment")
	}
}

// REG-040: Dropdown selects used a hand-drawn flat gray box instead of authentic deziro-ui themed Select controls.
func TestREG_040_AuthenticThemedSelectZeroHandDrawnGrayBox(t *testing.T) {
	iconsSrc := readRepoSource(t, "internal", "ui", "mygo", "custom_icons.go")
	if strings.Contains(iconsSrc, "func renderNoWrapSelect(") {
		t.Errorf("REG-040 REGRESSION: custom_icons.go must delete hand-drawn flat gray renderNoWrapSelect")
	}
	if !strings.Contains(iconsSrc, "func renderThemedSelect(") || !strings.Contains(iconsSrc, "uk.inputs().SearchSelect(") {
		t.Errorf("REG-040 REGRESSION: custom_icons.go must route selects through authentic uk.inputs().SearchSelect")
	}
	for _, rel := range [][]string{
		{"internal", "ui", "mygo", "settings_view.go"},
		{"internal", "ui", "mygo", "launchpad_view.go"},
		{"internal", "ui", "mygo", "modals.go"},
	} {
		src := readRepoSource(t, rel...)
		if strings.Contains(src, "renderNoWrapSelect(") {
			t.Errorf("REG-040 REGRESSION: %s still calls legacy hand-drawn renderNoWrapSelect", filepath.Join(rel...))
		}
		if !strings.Contains(src, "renderThemedSelect(") {
			t.Errorf("REG-040 REGRESSION: %s must use authentic renderThemedSelect", filepath.Join(rel...))
		}
	}
}

// REG-041: Taskbar Resident mode drew an ugly fake floating square pill over the OS taskbar instead of native taskbar residency.
func TestREG_041_NativeTaskbarResidencyNoFloatingDockPill(t *testing.T) {
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	for _, forbidden := range []string{"dockWin", "syncTaskbarDockPill", "computeTaskbarDockPillPos"} {
		if strings.Contains(mainSrc, forbidden) {
			t.Errorf("REG-041 REGRESSION: cmd/deziromenu/main.go still contains fake floating dock pill symbol %q", forbidden)
		}
	}
	for _, required := range []string{"setProcessAppUserModelID(", "win.Minimize()", "w.OnRestore("} {
		if !strings.Contains(mainSrc, required) {
			t.Errorf("REG-041 REGRESSION: cmd/deziromenu/main.go missing native taskbar residency hook %q", required)
		}
	}
}

// REG-042: Background memory too high in both deziromenud (no idle trim / loose GOGC) and GUI (oversized icon/texture caches).
func TestREG_042_BackgroundMemoryDisciplineIdleTrimAndCompactCaches(t *testing.T) {
	if desktop.DefaultIconCacheMaxBytes > 6<<20 {
		t.Errorf("REG-042 REGRESSION: desktop.DefaultIconCacheMaxBytes=%d exceeds 6 MiB budget", desktop.DefaultIconCacheMaxBytes)
	}
	daemonMain := readRepoSource(t, "cmd", "deziromenud", "main.go")
	if !strings.Contains(daemonMain, "SetGCPercent(35)") || !strings.Contains(daemonMain, "256 << 20") {
		t.Errorf("REG-042 REGRESSION: cmd/deziromenud/main.go must set steady-state GOGC=35 and GOMEMLIMIT=256MiB")
	}
	engTestSrc := readRepoSource(t, "internal", "engine", "core", "v016_cache_stage_idle_test.go")
	if !strings.Contains(engTestSrc, "TestV016_AutomaticIdleMemoryTrimFiresWhenIdle") {
		t.Errorf("REG-042 REGRESSION: v016_cache_stage_idle_test.go missing TestV016_AutomaticIdleMemoryTrimFiresWhenIdle")
	}
	ctrlSrc := readRepoSource(t, "internal", "ui", "mygo", "controller.go")
	if !strings.Contains(ctrlSrc, "func (l *LauncherUI) ReleaseHiddenResources()") || !strings.Contains(ctrlSrc, "l.ReleaseHiddenResources()") {
		t.Errorf("REG-042 REGRESSION: controller.go must invoke l.ReleaseHiddenResources() on NotifyHidden")
	}
}

// REG-043: Liquid Glass used Windows 11 DWM DWMSBT_TRANSIENTWINDOW which strips blur on unfocus instead of continuous WCA blur.
func TestREG_043_LiquidGlassWCAContinuousBlurOnUnfocus(t *testing.T) {
	vibSrc := readRepoSource(t, "cmd", "deziromenu", "vibrancy_windows.go")
	for _, tok := range []string{
		"SetWindowCompositionAttribute",
		"DwmExtendFrameIntoClientArea",
		"DwmSetWindowAttribute",
		"accentEnableAcrylicBlurBehind = 4",
		"dwmsbtNone                    = 1",
		"func applyLiquidGlassBackdrop(",
		"func clearLiquidGlassBackdrop(",
	} {
		if !strings.Contains(vibSrc, tok) {
			t.Errorf("REG-043 REGRESSION: cmd/deziromenu/vibrancy_windows.go missing %q", tok)
		}
	}
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	if !strings.Contains(mainSrc, "applyLiquidGlassBackdrop(") || !strings.Contains(mainSrc, "clearLiquidGlassBackdrop(") {
		t.Errorf("REG-043 REGRESSION: cmd/deziromenu/main.go must wire applyLiquidGlassBackdrop & clearLiquidGlassBackdrop")
	}
}

// REG-044: Launchpad tile right-click menu flattened all folders onto the top-level menu instead of a compact submenu.
func TestREG_044_LaunchpadFolderSubmenuCompact(t *testing.T) {
	ctrlSrc := readRepoSource(t, "internal", "ui", "mygo", "controller.go")
	for _, tok := range []string{"folder.move_to_submenu", "folder.new_from_app", "Children:"} {
		if !strings.Contains(ctrlSrc, tok) {
			t.Errorf("REG-044 REGRESSION: controller.go missing %q for compact folder submenu", tok)
		}
	}
	uiTestSrc := readRepoSource(t, "internal", "ui", "mygo", "ui_test.go")
	if !strings.Contains(uiTestSrc, "TestLaunchpadFolderSubmenuCompact") {
		t.Errorf("REG-044 REGRESSION: ui_test.go missing TestLaunchpadFolderSubmenuCompact")
	}
}

// REG-045: Restarting daemon threw away valid DZN2 disk cache and forced a full rescan on every app launch.
func TestREG_045_DiskCacheStartupZeroFullRescanAndNTFSCheckpointReplay(t *testing.T) {
	work := t.TempDir()
	stateDir := filepath.Join(work, "state")
	indexDir := filepath.Join(work, "index")
	corpus := filepath.Join(work, "corpus")
	if err := os.MkdirAll(corpus, 0o755); err != nil {
		t.Fatal(err)
	}
	// > 256 files so cached non-drive source serves immediately from DZN2 during reconciliation!
	for i := 0; i < 300; i++ {
		if err := os.WriteFile(filepath.Join(corpus, fmt.Sprintf("reg045_cached_%04d.txt", i)), []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	eng1 := newTestEngine(t, stateDir, indexDir, nil, true)
	addRes, err := eng1.AddSource(protocol.SourcesAddParams{
		NativeRoot: corpus,
		Mode:       model.SourceModeDirectoryWalk,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		eng1.Close()
		t.Fatalf("AddSource: %v", err)
	}
	mustWaitIdle(t, eng1)
	st1 := eng1.IndexStatus(addRes.Source.SourceID)
	if len(st1.Statuses) != 1 {
		eng1.Close()
		t.Fatalf("expected 1 status before close, got %+v", st1.Statuses)
	}
	gen1 := st1.Statuses[0].Generation
	eng1.Close()

	// Reopen eng2 on the exact same StateDir/IndexDir -> MUST immediately be Ready without rebuilding the shard!
	eng2 := newTestEngine(t, stateDir, indexDir, nil, true)
	defer eng2.Close()

	st2 := eng2.IndexStatus(addRes.Source.SourceID)
	if len(st2.Statuses) != 1 || st2.Statuses[0].State != model.SourceStateReady || st2.Statuses[0].Stage != model.IndexStageReady {
		t.Fatalf("REG-045 REGRESSION: restarted engine must serve cached DZN2 immediately in Ready state, got %+v", st2.Statuses)
	}
	ast, _ := query.Parse("reg045_cached_0299")
	batch := eng2.Search(context.Background(), model.SearchRequest{Query: ast, Scope: model.ScopeFiles, Limit: 5})
	if len(batch.Items) != 1 {
		t.Fatalf("REG-045 REGRESSION: cached DZN2 search on restart returned %d items, want 1", len(batch.Items))
	}
	mustWaitIdle(t, eng2)
	st2After := eng2.IndexStatus(addRes.Source.SourceID)
	if gen2 := st2After.Statuses[0].Generation; gen2 != gen1 {
		t.Errorf("REG-045 REGRESSION: restart needlessly re-scanned/re-published shard (gen %d -> %d)", gen1, gen2)
	}

	volumeTest := readRepoSource(t, "scripts", "seekfs_service_test.go.in")
	if !strings.Contains(volumeTest, "TestDeziroMenuVolumeReload") || !strings.Contains(volumeTest, "needsBackgroundCatchUp") {
		t.Fatal("REG-045 missing seekfs cached volume and journal test")
	}
}

// REG-046: Summoned Search/Launchpad window failed to come to the front of other Windows apps.
func TestREG_046_WindowsForegroundZOrderBringWindowToFront(t *testing.T) {
	fgSrc := readRepoSource(t, "internal", "desktop", "windows", "foreground_windows.go")
	for _, tok := range []string{
		"func ForceForegroundWindow(",
		"AllowSetForegroundWindow",
		"AttachThreadInput",
		"SetWindowPos",
		"BringWindowToTop",
		"SetForegroundWindow",
		"func (p *Port) BringWindowToFront(",
	} {
		if !strings.Contains(fgSrc, tok) {
			t.Errorf("REG-046 REGRESSION: foreground_windows.go missing %q", tok)
		}
	}
	mainSrc := readRepoSource(t, "cmd", "deziromenu", "main.go")
	if strings.Count(mainSrc, "BringWindowToFront(") < 2 {
		t.Errorf("REG-046 REGRESSION: cmd/deziromenu/main.go must invoke BringWindowToFront on summon & taskbar restore")
	}
}

// New regression tests run in the packages owning the affected code.
// REG-047: cmd/deziromenu TestLiquidGlassComposition, internal/ui/mygo TestLiquidGlassSlider.
// REG-048: internal/engine/seekfs TestRealSeekFSWalkService, scripts/seekfs_service_test.go.in TestDeziroMenuService and TestDeziroMenuVolumeReload.
// REG-049: internal/engine/seekfs TestStartupElevationPolicy, cmd/deziromenu TestPrivilegedServiceSurvivesQuitByDefault, internal/appcore TestStopPrivilegedServiceOptIn.
// REG-050: internal/appcore TestHiddenStartupIdleAndDeferredDiscovery, internal/desktop/taskbar TestFindSlotAvoidsControls.
// REG-051: internal/appcore TestLaunchpadReflowKeepsEveryTile.
// REG-052: internal/appcore TestRecentFilesHomeAndPrivacy, internal/desktop/linux TestXBELOnlyLocalPublicDocuments, internal/desktop/windows TestReadLocalRecentShortcut.
// REG-053: internal/engine/core TestLinuxCachedTreeOfflineEditsAndLiveWatches, TestDZN2PrefixAndDeepPaths and TestLinuxMoreThan32Locations.
// REG-054: internal/engine/core TestLinuxPrivateContentScopeAndPagination, TestLinuxPauseDuringExtractionAndRestore, TestLinuxConfigRollbackAndExclusions and TestLinuxExtractionResumesWithOneQueueSlot.
// REG-055: internal/updater TestWindowsTrustedUpdateFile, TestREG_032 above.
// REG-056: internal/engine/seekfs TestDirectoryAccessIsPerRequest, TestBoundedLocalSortPages and TestCancelBlockedServiceCall.
// REG-057: internal/engine/core TestLinuxReadyAfterPublication, internal/appcore TestRefreshProvisionalContentOnceWhileVisible.
// REG-058: internal/ui/mygo TestLauncherUIViewsSeparatedSurfacesI18nAndIMEGuard and TestZeroPercentOpacityAlphaAndNoMinimizeButton.

// REG-059: internal/ui/mygo TestLaunchpadDynamicRowsAndLastPageAlignment measures the bottom gap and last page origin.
// REG-060: internal/appcore TestLayoutCommandsLeaveCommandMode and internal/ui/mygo TestPrimaryTabsCommandInputAndLayout.
// REG-061: internal/ui/mygo TestFavoritesGuidedCreationAndPin and TestPluginGuideAndBuiltinsThroughControls.
// REG-062: internal/ui/mygo TestHistoryActionColumnTracksLocalizedLabels and TestLiquidGlassControlsRetainTintAndGeometry.
// REG-063: internal/ui/mygo TestCompactWindowClose covers pinned compact and floating search, hide and reopen.
// REG-064: internal/ui/mygo TestGlassIndexStatusBadge checks the light surface and single progress label.
