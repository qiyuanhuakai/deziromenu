package updater_test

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

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/updater"
)

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.0.1", "0.1.0", -1},
		{"v0.1.0", "0.1.0", 0},
		{"v0.1.0-rc.1", "v0.1.0", -1},
		{"v0.1.0-beta.2", "v0.1.0-beta.11", -1},
		{"v0.2.0", "v0.1.9", 1},
		{"1.0.0", "0.9.9", 1},
	}
	for _, tc := range cases {
		got, err := updater.CompareSemver(tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = (%d, %v), want %d", tc.a, tc.b, got, err, tc.want)
		}
	}
}

func TestSelectInstallerAssetPlatformAndArchMatrix(t *testing.T) {
	rel := updater.GitHubRelease{
		TagName: "v0.1.0",
		HTMLURL: "https://github.com/qiyuanhuakai/deziromenu/releases/tag/v0.1.0",
		Assets: []updater.GitHubAsset{
			{Name: "deziromenu-0.1.0-windows-amd64-portable.zip", BrowserDownloadURL: "https://example.invalid/portable.zip"},
			{Name: "deziromenu-0.1.0-windows-amd64-setup.exe", BrowserDownloadURL: "https://example.invalid/win-amd64.exe", Size: 100},
			{Name: "deziromenu-0.1.0-windows-arm64-setup.exe", BrowserDownloadURL: "https://example.invalid/win-arm64.exe", Size: 100},
			{Name: "deziromenu_0.1.0_amd64.deb", BrowserDownloadURL: "https://example.invalid/amd64.deb", Size: 100},
			{Name: "deziromenu_0.1.0_arm64.deb", BrowserDownloadURL: "https://example.invalid/arm64.deb", Size: 100},
			{Name: "deziromenu-0.1.0-1.x86_64.rpm", BrowserDownloadURL: "https://example.invalid/x86_64.rpm", Size: 100},
			{Name: "deziromenu-0.1.0-1.aarch64.rpm", BrowserDownloadURL: "https://example.invalid/aarch64.rpm", Size: 100},
			{Name: "SHA256SUMS.txt", BrowserDownloadURL: "https://example.invalid/SHA256SUMS.txt"},
		},
	}

	winAmd64 := updater.SelectInstallerAsset(rel, "windows", "amd64", "")
	if winAmd64.AssetName != "deziromenu-0.1.0-windows-amd64-setup.exe" || winAmd64.ChecksumURL == "" {
		t.Fatalf("unexpected windows/amd64 asset: %+v", winAmd64)
	}
	winArm64 := updater.SelectInstallerAsset(rel, "windows", "arm64", "")
	if winArm64.AssetName != "deziromenu-0.1.0-windows-arm64-setup.exe" {
		t.Fatalf("unexpected windows/arm64 asset: %+v", winArm64)
	}
	debArm64 := updater.SelectInstallerAsset(rel, "linux", "arm64", updater.DistroDebian)
	if debArm64.AssetName != "deziromenu_0.1.0_arm64.deb" || debArm64.PackageKind != "deb" {
		t.Fatalf("unexpected linux/arm64 deb asset: %+v", debArm64)
	}
	rpmAmd64 := updater.SelectInstallerAsset(rel, "linux", "amd64", updater.DistroRPM)
	if rpmAmd64.AssetName != "deziromenu-0.1.0-1.x86_64.rpm" || rpmAmd64.PackageKind != "rpm" {
		t.Fatalf("unexpected linux/amd64 rpm asset: %+v", rpmAmd64)
	}
	archInfo := updater.SelectInstallerAsset(rel, "linux", "amd64", updater.DistroArch)
	if archInfo.PackageKind != "aur" || !strings.Contains(archInfo.InstallHint, "deziromenu-bin") {
		t.Fatalf("unexpected Arch AUR hint: %+v", archInfo)
	}
}

func TestCheckDownloadVerifyAndSafeUpgradeHooks(t *testing.T) {
	payload := []byte("fake-deziromenu-0.1.0-installer-binary-contents")
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	tamperMode := false
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			rel := updater.GitHubRelease{
				TagName: "v0.1.0",
				HTMLURL: srv.URL + "/releases/tag/v0.1.0",
				Body:    "Release notes for v0.1.0",
				Assets: []updater.GitHubAsset{
					{Name: "deziromenu-0.1.0-windows-amd64-setup.exe", Size: int64(len(payload)), BrowserDownloadURL: srv.URL + "/dl/setup.exe"},
					{Name: "SHA256SUMS.txt", BrowserDownloadURL: srv.URL + "/dl/SHA256SUMS.txt"},
				},
			}
			_ = json.NewEncoder(w).Encode(rel)
		case "/dl/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  deziromenu-0.1.0-windows-amd64-setup.exe\n", sumHex)
		case "/dl/setup.exe":
			if tamperMode {
				_, _ = w.Write([]byte("TAMPERED-MALICIOUS-BINARY"))
				return
			}
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := updater.New(updater.Options{
		EndpointURL:    srv.URL + "/releases/latest",
		CurrentVersion: "0.0.1",
		OS:             "windows",
		Arch:           "amd64",
		HTTPClient:     srv.Client(),
	})

	ctx := context.Background()

	// Skipped version is suppressed.
	info, avail, err := client.Check(ctx, "0.1.0")
	if err != nil || avail || info != nil {
		t.Fatalf("expected skipped 0.1.0 to return avail=false, got (%+v, %v, %v)", info, avail, err)
	}

	// Normal check detects v0.1.0 update.
	info, avail, err = client.Check(ctx, "")
	if err != nil || !avail || info == nil || info.Version != "0.1.0" {
		t.Fatalf("expected update available v0.1.0, got (%+v, %v, %v)", info, avail, err)
	}

	// Tampered download MUST be rejected and deleted.
	tamperMode = true
	tamperDir := filepath.Join(t.TempDir(), "tamper")
	if _, err := client.DownloadAndVerify(ctx, info, tamperDir, nil); err == nil {
		t.Fatalf("expected SHA-256 mismatch error on tampered payload")
	}
	if _, err := os.Stat(filepath.Join(tamperDir, info.AssetName)); !os.IsNotExist(err) {
		t.Fatalf("tampered file must not remain on disk")
	}

	// Valid download succeeds and verifies SHA-256.
	tamperMode = false
	info.ExpectedSHA256 = "" // Force fresh fetch from SHA256SUMS.txt
	var lastPct int
	okDir := filepath.Join(t.TempDir(), "ok")
	dlPath, err := client.DownloadAndVerify(ctx, info, okDir, func(pct int) { lastPct = pct })
	if err != nil {
		t.Fatalf("DownloadAndVerify failed: %v", err)
	}
	if lastPct != 100 {
		t.Fatalf("expected final progress 100%%, got %d", lastPct)
	}

	// Verify Spec §17.1 strict upgrade sequence: checkpoint -> stop engine -> launch installer.
	var steps []string
	err = updater.PrepareAndLaunchUpgrade(ctx, dlPath, info.ExpectedSHA256, updater.UpgradeHooks{
		CommitCheckpoint: func(context.Context) error {
			steps = append(steps, "checkpoint")
			return nil
		},
		StopEngine: func(context.Context) error {
			steps = append(steps, "stop_engine")
			return nil
		},
		LaunchInstaller: func(_ context.Context, p string) error {
			if p != dlPath {
				return fmt.Errorf("unexpected path %q", p)
			}
			steps = append(steps, "launch_installer")
			return nil
		},
	})
	if err != nil {
		t.Fatalf("PrepareAndLaunchUpgrade: %v", err)
	}
	if strings.Join(steps, "->") != "checkpoint->stop_engine->launch_installer" {
		t.Fatalf("unexpected upgrade hook order: %v", steps)
	}
}

func TestCheckSucceedsWhenGitHubAPIReturns403(t *testing.T) {
	payload := []byte("deziromenu-0.1.2-windows-amd64-setup-bytes")
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	var srv *httptest.Server
	apiHits := 0
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/releases/latest":
			apiHits++
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case "/releases/latest":
			http.Redirect(w, r, srv.URL+"/releases/tag/v0.1.2", http.StatusFound)
		case "/releases/download/v0.1.2/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  deziromenu-0.1.2-windows-amd64-setup.exe\n", sumHex)
			_, _ = fmt.Fprintf(w, "%s  deziromenu_0.1.2_amd64.deb\n", sumHex)
		case "/releases/download/v0.1.2/deziromenu-0.1.2-windows-amd64-setup.exe":
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	client := updater.New(updater.Options{
		WebRepoURL:     srv.URL,
		EndpointURL:    srv.URL + "/api/releases/latest",
		CurrentVersion: "0.1.1",
		OS:             "windows",
		Arch:           "amd64",
		HTTPClient:     srv.Client(),
	})

	ctx := context.Background()
	info, avail, err := client.Check(ctx, "")
	if err != nil {
		t.Fatalf("Check MUST succeed even when api.github.com returns HTTP 403, got err: %v", err)
	}
	if !avail || info == nil {
		t.Fatalf("expected update available v0.1.2")
	}
	if info.Version != "0.1.2" {
		t.Fatalf("expected normalized bare version 0.1.2 (never vv0.1.2), got %q", info.Version)
	}
	if info.AssetName != "deziromenu-0.1.2-windows-amd64-setup.exe" {
		t.Fatalf("unexpected asset: %q", info.AssetName)
	}
	if info.ExpectedSHA256 != sumHex {
		t.Fatalf("expected pre-populated SHA256 %q, got %q", sumHex, info.ExpectedSHA256)
	}
	if apiHits == 0 {
		t.Fatalf("expected best-effort API enrichment attempt (and silent 403 ignore)")
	}

	// Verify full download & SHA256 check works end-to-end via web URL.
	dlPath, err := client.DownloadAndVerify(ctx, info, t.TempDir(), nil)
	if err != nil || dlPath == "" {
		t.Fatalf("DownloadAndVerify via web redirect URL failed: %v", err)
	}
}

func TestNormalizeVersionNoDoubleV(t *testing.T) {
	if got := updater.NormalizeVersion("vv0.1.2"); got != "0.1.2" {
		t.Fatalf("NormalizeVersion(vv0.1.2) = %q", got)
	}
	if got := updater.NormalizeVersion("v0.1.2"); got != "0.1.2" {
		t.Fatalf("NormalizeVersion(v0.1.2) = %q", got)
	}
	if got := updater.NormalizeVersion("0.1.2"); got != "0.1.2" {
		t.Fatalf("NormalizeVersion(0.1.2) = %q", got)
	}
}

func TestPrepareAndLaunchUpgradeFullHookOrderAndAbortGuards(t *testing.T) {
	dir := t.TempDir()
	installer := filepath.Join(dir, "deziromenu-0.1.5-windows-amd64-setup.exe")
	payload := []byte("verified-nsis-installer-0.1.5")
	if err := os.WriteFile(installer, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	sumHex := hex.EncodeToString(sum[:])

	var steps []string
	err := updater.PrepareAndLaunchUpgrade(context.Background(), installer, sumHex, updater.UpgradeHooks{
		StopWrites: func(context.Context) error {
			steps = append(steps, "stop_writes")
			return nil
		},
		CommitCheckpoint: func(context.Context) error {
			steps = append(steps, "checkpoint")
			return nil
		},
		StopEngine: func(context.Context) error {
			steps = append(steps, "stop_engine")
			return nil
		},
		StopAllHelpers: func(context.Context) error {
			steps = append(steps, "stop_all_helpers")
			return nil
		},
		LaunchInstaller: func(_ context.Context, p string) error {
			if p != installer {
				t.Errorf("unexpected installer path: %q", p)
			}
			steps = append(steps, "launch")
			return nil
		},
		QuitSelf: func() {
			steps = append(steps, "quit_self")
		},
	})
	if err != nil {
		t.Fatalf("PrepareAndLaunchUpgrade failed: %v", err)
	}
	want := "stop_writes->checkpoint->stop_engine->stop_all_helpers->launch->quit_self"
	if got := strings.Join(steps, "->"); got != want {
		t.Fatalf("hook order = %q, want %q", got, want)
	}

	// If LaunchInstaller fails, QuitSelf MUST NOT be invoked.
	quitCalled := false
	err = updater.PrepareAndLaunchUpgrade(context.Background(), installer, sumHex, updater.UpgradeHooks{
		StopAllHelpers:  func(context.Context) error { return nil },
		LaunchInstaller: func(context.Context, string) error { return fmt.Errorf("launch boom") },
		QuitSelf:        func() { quitCalled = true },
	})
	if err == nil || quitCalled {
		t.Fatalf("expected error without QuitSelf on launch failure: err=%v quitCalled=%v", err, quitCalled)
	}

	// If SHA-256 mismatches, NO hook (not even StopWrites or QuitSelf) may run.
	anyRan := false
	err = updater.PrepareAndLaunchUpgrade(context.Background(), installer, strings.Repeat("0", 64), updater.UpgradeHooks{
		StopWrites:      func(context.Context) error { anyRan = true; return nil },
		StopAllHelpers:  func(context.Context) error { anyRan = true; return nil },
		LaunchInstaller: func(context.Context, string) error { anyRan = true; return nil },
		QuitSelf:        func() { anyRan = true },
	})
	if err == nil || anyRan {
		t.Fatalf("SHA mismatch must abort before any hook runs: err=%v anyRan=%v", err, anyRan)
	}
}

func TestDownloadIntegrityAndCancellation(t *testing.T) {
	payload := []byte(strings.Repeat("installer", 10000))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
		w.(http.Flusher).Flush() // chunked with no Content-Length
		_, _ = w.Write(payload)
	}))
	defer srv.Close()
	c := updater.New(updater.Options{HTTPClient: srv.Client()})
	for _, kind := range []string{"larger", "smaller", "digest", "nonhex", "cancel", "oversize", "slash", "backslash", "empty", "valid"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			info := model.UpdateInfo{AssetURL: srv.URL, AssetName: "setup.exe", AssetSize: int64(len(payload)), ExpectedSHA256: fmt.Sprintf("%x", sha256.Sum256(payload))}
			switch kind {
			case "larger":
				info.AssetSize--
			case "smaller":
				info.AssetSize++
			case "digest":
				info.ExpectedSHA256 = strings.Repeat("0", 64)
			case "nonhex":
				info.ExpectedSHA256 = strings.Repeat("x", 64)
			case "oversize":
				info.AssetSize = 513 << 20
			case "slash":
				info.AssetName = "../setup.exe"
			case "backslash":
				info.AssetName = "..\\setup.exe"
			case "empty":
				info.AssetName = "."
			}
			sentinel := filepath.Join(dir, "setup.exe.download")
			if err := os.WriteFile(sentinel, []byte("unrelated"), 0600); err != nil {
				t.Fatal(err)
			}
			done := 0
			path, err := c.DownloadAndVerify(ctx, &info, dir, func(p int) {
				if p == 100 {
					done++
				}
				if kind == "cancel" {
					cancel()
				}
			})
			entries, readErr := os.ReadDir(dir)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if kind == "valid" {
				if err != nil || done != 1 || len(entries) != 2 || path != filepath.Join(dir, "setup.exe") {
					t.Fatalf("path=%s progress=%d err=%v", path, done, err)
				}
			} else if err == nil || done != 0 || len(entries) != 1 {
				t.Fatalf("rejected download progress=%d files=%v err=%v", done, entries, err)
			}
			if b, err := os.ReadFile(sentinel); err != nil || string(b) != "unrelated" {
				t.Fatal("overwrote pre-existing file")
			}
		})
	}
}
