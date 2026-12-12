package integration_test

import (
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

// Permanent CI Historical Regression Suite (REG-001 .. REG-025).
// Every real bug fixed from v0.0.1 through v0.1.4 (and all future releases) MUST have a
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
	authSrc := readRepoSource(t, "internal", "engine", "ntfshelper", "auth_windows.go")
	if !strings.Contains(authSrc, "S:(ML;;NW;;;ME)") {
		t.Errorf("REG-019 REGRESSION: auth_windows.go missing S:(ML;;NW;;;ME)")
	}
}

// REG-020: NTFS MFT enum allocating giant map[string]*IndexedEntry & duplicate concurrent source scans.
func TestREG_020_NTFSCompactWalkNoHeapMapAndScanGuard(t *testing.T) {
	ntfsSrc := readRepoSource(t, "internal", "engine", "core", "ntfs_accel.go")
	if !strings.Contains(ntfsSrc, "CompactWalkBuilder") || strings.Contains(ntfsSrc, "make(map[string]*IndexedEntry") {
		t.Errorf("REG-020 REGRESSION: ntfs_accel.go must use CompactWalkBuilder without map[string]*IndexedEntry")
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
	if !strings.Contains(lp, "renderToolbarIconBtn") {
		t.Errorf("REG-022 REGRESSION: launchpad_view.go missing uniform renderToolbarIconBtn")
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
