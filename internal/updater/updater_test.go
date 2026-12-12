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
