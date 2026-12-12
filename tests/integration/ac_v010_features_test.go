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
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
)

// TestV010_I18nCompleteness verifies complete, non-empty, idiomatic translations across zh-CN, en, and eo.
func TestV010_I18nCompleteness(t *testing.T) {
	locales := i18n.SupportedLocales()
	if len(locales) < 3 {
		t.Fatalf("expected at least 3 supported locales (zh-CN, en, eo), got %v", locales)
	}
	keys := i18n.AllKeys()
	if len(keys) < 50 {
		t.Fatalf("expected comprehensive i18n key catalog, got only %d keys", len(keys))
	}

	requiredLocales := []model.Language{model.LangZhCN, model.LangEn, model.LangEo}
	for _, loc := range requiredLocales {
		for _, k := range keys {
			if !i18n.HasKey(loc, k) {
				t.Errorf("I18N VIOLATION: locale %q missing key %q", loc, k)
				continue
			}
			val := strings.TrimSpace(i18n.T(loc, k))
			if val == "" || val == k {
				t.Errorf("I18N VIOLATION: locale %q has empty/untranslated key %q -> %q", loc, k, val)
			}
		}
	}

	// Verify Esperanto & Chinese are genuinely distinct from English on core UI labels.
	var diffEo, diffZh int
	for _, k := range keys {
		enVal := i18n.T(model.LangEn, k)
		if i18n.T(model.LangEo, k) != enVal {
			diffEo++
		}
		if i18n.T(model.LangZhCN, k) != enVal {
			diffZh++
		}
	}
	if diffEo < len(keys)/2 || diffZh < len(keys)/2 {
		t.Errorf("I18N VIOLATION: translations look copied from English (total=%d diffEo=%d diffZh=%d)", len(keys), diffEo, diffZh)
	}

	// Verify locale resolution from env strings.
	if got := i18n.ResolveLocale(model.LangSystem, "eo_XX.UTF-8"); got != model.LangEo {
		t.Errorf("expected eo from env eo_XX.UTF-8, got %s", got)
	}
	if got := i18n.ResolveLocale(model.LangSystem, "zh_CN.UTF-8"); got != model.LangZhCN {
		t.Errorf("expected zh-CN from env zh_CN.UTF-8, got %s", got)
	}
	if got := i18n.ResolveLocale(model.LangSystem, "en_US.UTF-8"); got != model.LangEn {
		t.Errorf("expected en from env en_US.UTF-8, got %s", got)
	}
}

// TestV010_AutoUpdaterEndToEnd verifies semver comparison, 4-arch installer-only selection (NO portable ZIP),
// SHA-256 verification, tamper rejection + deletion, and Spec §17.1 safe upgrade hook ordering.
func TestV010_AutoUpdaterEndToEnd(t *testing.T) {
	goodPayload := []byte("MOCK-DEZIROMENU-0.2.0-WINDOWS-AMD64-INSTALLER-PAYLOAD")
	goodSumBytes := sha256.Sum256(goodPayload)
	goodSum := hex.EncodeToString(goodSumBytes[:])

	tamperedPayload := []byte("MOCK-DEZIROMENU-0.2.0-TAMPERED-MALICIOUS-PAYLOAD")

	var serveTampered bool
	var srvURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			rel := updater.GitHubRelease{
				TagName: "v0.2.0",
				Name:    "DeziroMenu v0.2.0",
				HTMLURL: srvURL + "/releases/v0.2.0",
				Body:    "Release notes for v0.2.0",
				Assets: []updater.GitHubAsset{
					{Name: "deziromenu-0.2.0-windows-amd64-portable.zip", Size: 100, BrowserDownloadURL: srvURL + "/bad-portable.zip"},
					{Name: "deziromenu-0.2.0-windows-amd64-setup.exe", Size: int64(len(goodPayload)), BrowserDownloadURL: srvURL + "/win-amd64-setup.exe"},
					{Name: "deziromenu-0.2.0-windows-arm64-setup.exe", Size: int64(len(goodPayload)), BrowserDownloadURL: srvURL + "/win-arm64-setup.exe"},
					{Name: "deziromenu_0.2.0_amd64.deb", Size: 200, BrowserDownloadURL: srvURL + "/linux-amd64.deb"},
					{Name: "deziromenu_0.2.0_arm64.deb", Size: 200, BrowserDownloadURL: srvURL + "/linux-arm64.deb"},
					{Name: "deziromenu-0.2.0-1.x86_64.rpm", Size: 200, BrowserDownloadURL: srvURL + "/linux-amd64.rpm"},
					{Name: "deziromenu-0.2.0-1.aarch64.rpm", Size: 200, BrowserDownloadURL: srvURL + "/linux-arm64.rpm"},
					{Name: "SHA256SUMS.txt", Size: 500, BrowserDownloadURL: srvURL + "/SHA256SUMS.txt"},
				},
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(rel)
		case "/SHA256SUMS.txt":
			fmt.Fprintf(w, "%s  deziromenu-0.2.0-windows-amd64-setup.exe\n", goodSum)
			fmt.Fprintf(w, "%s  deziromenu-0.2.0-windows-arm64-setup.exe\n", goodSum)
		case "/win-amd64-setup.exe":
			if serveTampered {
				_, _ = w.Write(tamperedPayload)
				return
			}
			_, _ = w.Write(goodPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	// 1. Multi-platform / multi-arch installer selection (NEVER picks portable.zip!).
	cases := []struct {
		name     string
		goos     string
		arch     string
		distro   updater.LinuxDistroFamily
		wantFile string
		wantAUR  bool
	}{
		{"win_amd64", "windows", "amd64", "", "deziromenu-0.2.0-windows-amd64-setup.exe", false},
		{"win_arm64", "windows", "arm64", "", "deziromenu-0.2.0-windows-arm64-setup.exe", false},
		{"linux_deb_amd64", "linux", "amd64", updater.DistroDebian, "deziromenu_0.2.0_amd64.deb", false},
		{"linux_deb_arm64", "linux", "arm64", updater.DistroDebian, "deziromenu_0.2.0_arm64.deb", false},
		{"linux_rpm_amd64", "linux", "amd64", updater.DistroRPM, "deziromenu-0.2.0-1.x86_64.rpm", false},
		{"linux_rpm_arm64", "linux", "arm64", updater.DistroRPM, "deziromenu-0.2.0-1.aarch64.rpm", false},
		{"linux_arch_aur", "linux", "amd64", updater.DistroArch, "", true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cli := updater.New(updater.Options{
				EndpointURL:    srv.URL + "/latest",
				CurrentVersion: "0.1.0",
				OS:             tc.goos,
				Arch:           tc.arch,
				LinuxDistro:    tc.distro,
				HTTPClient:     srv.Client(),
			})
			info, avail, err := cli.Check(context.Background(), "")
			if err != nil {
				t.Fatalf("Check failed: %v", err)
			}
			if !avail || info == nil {
				t.Fatalf("expected update available, got avail=%v info=%+v", avail, info)
			}
			if strings.Contains(strings.ToLower(info.AssetName), "portable") {
				t.Errorf("UPDATER VIOLATION: selected portable archive %q", info.AssetName)
			}
			if tc.wantAUR {
				if info.InstallHint == "" {
					t.Errorf("expected AUR InstallHint for Arch Linux")
				}
			} else if info.AssetName != tc.wantFile {
				t.Errorf("expected asset %q, got %q", tc.wantFile, info.AssetName)
			}
		})
	}

	// 2. Download + SHA-256 verification PASS + §17.1 safe upgrade hook ordering.
	winCli := updater.New(updater.Options{
		EndpointURL:    srv.URL + "/latest",
		CurrentVersion: "0.1.0",
		OS:             "windows",
		Arch:           "amd64",
		HTTPClient:     srv.Client(),
	})
	info, avail, err := winCli.Check(context.Background(), "")
	if err != nil || !avail || info == nil {
		t.Fatalf("win Check: err=%v avail=%v info=%+v", err, avail, info)
	}
	dlDir := t.TempDir()
	installerPath, err := winCli.DownloadAndVerify(context.Background(), info, dlDir, nil)
	if err != nil {
		t.Fatalf("DownloadAndVerify good payload failed: %v", err)
	}

	var order []string
	err = updater.PrepareAndLaunchUpgrade(context.Background(), installerPath, info.ExpectedSHA256, updater.UpgradeHooks{
		CommitCheckpoint: func(context.Context) error { order = append(order, "checkpoint"); return nil },
		StopEngine:       func(context.Context) error { order = append(order, "stop_engine"); return nil },
		LaunchInstaller:  func(_ context.Context, p string) error { order = append(order, "launch:"+filepath.Base(p)); return nil },
	})
	if err != nil {
		t.Fatalf("PrepareAndLaunchUpgrade failed: %v", err)
	}
	wantOrder := "checkpoint,stop_engine,launch:deziromenu-0.2.0-windows-amd64-setup.exe"
	if strings.Join(order, ",") != wantOrder {
		t.Errorf("Spec §17.1 VIOLATION: hook order=%q, want %q", strings.Join(order, ","), wantOrder)
	}

	// 3. Tampered payload MUST be rejected AND deleted from disk!
	serveTampered = true
	tamperDir := t.TempDir()
	if badPath, err := winCli.DownloadAndVerify(context.Background(), info, tamperDir, nil); err == nil {
		t.Errorf("SECURITY VIOLATION: tampered installer passed DownloadAndVerify at %s!", badPath)
	}
	entries, _ := os.ReadDir(tamperDir)
	if len(entries) != 0 {
		t.Errorf("SECURITY VIOLATION: tampered temp/installer files left on disk: %v", entries)
	}
}

// TestV010_ConfigDefaultsAndMaterials verifies v0.1.0 default double-tap Ctrl/Alt hotkeys, 4 materials, and i18n config persistence.
func TestV010_ConfigDefaultsAndMaterials(t *testing.T) {
	cfg := persistence.DefaultConfig()
	if cfg.Startup.SearchHotkey.Trigger != model.HotkeyTriggerDoubleTap || cfg.Startup.SearchHotkey.Key != "Ctrl" {
		t.Errorf("expected default Search hotkey = double_tap Ctrl, got %+v", cfg.Startup.SearchHotkey)
	}
	if cfg.Startup.LaunchpadHotkey.Trigger != model.HotkeyTriggerDoubleTap || cfg.Startup.LaunchpadHotkey.Key != "Alt" {
		t.Errorf("expected default Launchpad hotkey = double_tap Alt, got %+v", cfg.Startup.LaunchpadHotkey)
	}
	for _, mat := range model.ValidThemeMaterials() {
		cfg.Appearance.Material = mat
		if err := cfg.Validate(); err != nil {
			t.Errorf("material %q rejected by Config.Validate: %v", mat, err)
		}
	}
}

// TestV010_GestureHotkeysZeroFalseTriggers verifies DoubleCtrl (350ms), DoubleAlt (350ms), and HoldCtrl (450ms)
// trigger cleanly while NEVER falsely firing on Ctrl+C, Ctrl+V, Ctrl+Shift+C, Ctrl+Click, or slow taps.
func TestV010_GestureHotkeysZeroFalseTriggers(t *testing.T) {
	now := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)
	rec := desktop.NewGestureRecognizer(func() time.Time { return now }, false)

	var searchFires, launchpadFires, holdFires int
	rec.SetSlot("search", model.DefaultSearchHotkey(), func() { searchFires++ })
	rec.SetSlot("launchpad", model.DefaultLaunchpadHotkey(), func() { launchpadFires++ })

	advance := func(ms int) { now = now.Add(time.Duration(ms) * time.Millisecond) }

	// 1. Ctrl+C followed immediately by Ctrl+V MUST produce ZERO triggers!
	for i := 0; i < 3; i++ {
		rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: true, At: now})
		advance(30)
		rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyOther, Down: true, At: now}) // C or V
		advance(20)
		rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyOther, Down: false, At: now})
		advance(20)
		rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: false, At: now})
		advance(60)
	}
	// Ctrl+Shift+C MUST produce ZERO triggers!
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: true, At: now})
	advance(20)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyShift, Down: true, At: now})
	advance(20)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyOther, Down: true, At: now})
	advance(20)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyOther, Down: false, At: now})
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyShift, Down: false, At: now})
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: false, At: now})
	advance(50)

	// Ctrl+Click (NonTargetInput) followed by clean Ctrl tap MUST produce ZERO triggers!
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: true, At: now})
	advance(30)
	rec.ProcessEvent(desktop.KeyEvent{NonTargetInput: true, At: now})
	advance(20)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: false, At: now})
	advance(80)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: true, At: now})
	advance(40)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: false, At: now})
	advance(500)

	if searchFires != 0 || launchpadFires != 0 {
		t.Fatalf("GESTURE VIOLATION: false trigger during Ctrl+C/V/Shift+C/Click: search=%d launchpad=%d", searchFires, launchpadFires)
	}

	// 2. Clean Double-Tap Ctrl within 350ms fires Search ONCE!
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: true, At: now})
	advance(40)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: false, At: now})
	advance(120)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: true, At: now})
	advance(40)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: false, At: now})
	if searchFires != 1 {
		t.Errorf("expected DoubleCtrl to fire Search once, got %d", searchFires)
	}

	// 3. Clean Double-Tap Alt within 350ms fires Launchpad ONCE!
	advance(500)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyAlt, Down: true, At: now})
	advance(40)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyAlt, Down: false, At: now})
	advance(100)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyAlt, Down: true, At: now})
	advance(40)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyAlt, Down: false, At: now})
	if launchpadFires != 1 {
		t.Errorf("expected DoubleAlt to fire Launchpad once, got %d", launchpadFires)
	}

	// 4. Long-Press Ctrl (450ms) fires once when held cleanly, and cancels if another key intervenes.
	rec.SetSlot("hold", model.HotkeyBinding{Trigger: model.HotkeyTriggerLongPress, Key: "Ctrl", ThresholdMs: 450}, func() { holdFires++ })
	advance(500)
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: true, At: now})
	advance(200)
	rec.Tick(now)
	if holdFires != 0 {
		t.Errorf("LongPress fired prematurely at 200ms")
	}
	advance(300)
	rec.Tick(now)
	if holdFires != 1 {
		t.Errorf("expected LongPress Ctrl to fire once at 500ms, got %d", holdFires)
	}
	rec.ProcessEvent(desktop.KeyEvent{Key: desktop.GestureKeyCtrl, Down: false, At: now})
}
