package updater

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

	"github.com/qiyuanhuakai/deziromenu/internal/release"
)

// Used before publishing and by the clean Windows upgrade job. Use the same
// pinned trust root, exact workflow and tag checks the application uses.
func TestAttestedRelease(t *testing.T) {
	dir := os.Getenv("DEZIROMENU_VERIFY_DIR")
	if dir == "" {
		t.Skip("set DEZIROMENU_VERIFY_DIR to the downloaded release")
	}
	v := os.Getenv("DEZIROMENU_VERIFY_VERSION")
	if _, err := release.Parse(v); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "deziromenu-"+v+".sigstore.json"))
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		if filepath.Base(name) != name || strings.ContainsAny(name, "/:\\") {
			t.Fatal(name)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	verify := func(name, expected string) {
		sum := sha256.Sum256(read(name))
		hexsum := hex.EncodeToString(sum[:])
		if expected != "" && !strings.EqualFold(hexsum, expected) {
			t.Fatal(name, "digest mismatch")
		}
		if err := verifyProvenance(b, v, name, hexsum); err != nil {
			t.Fatal(name, err)
		}
		t.Log("verified", name)
	}
	verify("SHA256SUMS.txt", "")
	lines := strings.Split(strings.TrimSpace(string(read("SHA256SUMS.txt"))), "\n")
	seen := map[string]bool{}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 2 || len(fields[0]) != 64 || seen[fields[1]] {
			t.Fatal("malformed checksum file")
		}
		name := fields[1]
		seen[name] = true
		if os.Getenv("DEZIROMENU_VERIFY_SUBSET") == "1" {
			if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
				continue
			}
		}
		verify(name, fields[0])
	}
	name := "deziromenu-" + v + "-windows-amd64-setup.exe"
	want := []string{
		"PKGBUILD", "default.SRCINFO", name, "deziromenu-" + v + "-windows-arm64-setup.exe",
		"deziromenu_" + v + "_amd64.deb", "deziromenu_" + v + "_arm64.deb",
		"deziromenu-" + v + "-1.aarch64.rpm", "deziromenu-" + v + "-1.x86_64.rpm",
	}
	for _, asset := range want {
		if !seen[asset] {
			t.Fatalf("distribution missing %s", asset)
		}
	}
	if len(seen) != len(want) {
		t.Fatal("unexpected assets in distribution")
	}
	sum := sha256.Sum256(read(name))
	digest := hex.EncodeToString(sum[:])
	if verifyProvenance(b, v, "wrong.exe", digest) == nil || verifyProvenance(b, "0.0.0", name, digest) == nil || verifyProvenance(b, v, name, strings.Repeat("0", 64)) == nil {
		t.Fatal("accepted mismatched identity")
	}

	// The same release series must never share an attestation. Keep the
	// original filename and digest here to isolate the source-ref check.
	base, _, preview := strings.Cut(v, "-")
	other := base
	if !preview {
		other = base + "-rc.1"
	}
	if verifyProvenance(b, other, name, digest) == nil {
		t.Fatalf("accepted %s provenance for %s", v, other)
	}

	if runtime.GOARCH == "amd64" {
		from := os.Getenv("DEZIROMENU_UPGRADE_FROM")
		if from == "" {
			from = "0.1.10"
			if v == from {
				from = "0.1.9"
			}
		}
		t.Run("app_upgrade", func(t *testing.T) { testVerifiedUpgrade(t, dir, v, name, digest, from, true) })
		if !preview {
			// An actual stable release signs the destination. Only the
			// installed RC version is hypothetical, no RC is published here.
			for _, on := range []bool{false, true} {
				t.Run(fmt.Sprintf("rc_to_stable/preview=%v", on), func(t *testing.T) {
					testVerifiedUpgrade(t, dir, v, name, digest, other, on)
				})
			}
		}
	}
}

// Use the actual release assets. Only HTTP transport and starting an installer
// are simulated. Keep production URLs so this never takes the embedder bypass.
func testVerifiedUpgrade(t *testing.T, dir, v, name, digest, from string, preview bool) {
	rel := previewRelease(v)
	if meta := os.Getenv("DEZIROMENU_RELEASE_META"); meta != "" {
		data, err := os.ReadFile(meta)
		if err != nil {
			t.Fatal(err)
		}
		rel = GitHubRelease{}
		if err = json.Unmarshal(data, &rel); err != nil {
			t.Fatal(err)
		}
		checkPublishedPlatforms(t, rel, v)
	} else {
		for i, a := range rel.Assets {
			st, err := os.Stat(filepath.Join(dir, a.Name))
			if err != nil {
				t.Fatal(err)
			}
			rel.Assets[i].Size = st.Size()
		}
	}
	prefix := DefaultWebRepoURL + "/releases/download/v" + v + "/"
	hc := &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		url := r.URL.String()
		if !rel.Prerelease && url == DefaultWebRepoURL+"/releases/latest" {
			w := httptest.NewRecorder()
			http.Redirect(w, r, rel.HTMLURL, http.StatusFound)
			return w.Result(), nil
		}
		if !rel.Prerelease && url == DefaultLatestReleaseURL {
			w := httptest.NewRecorder()
			if err := json.NewEncoder(w).Encode(rel); err != nil {
				return nil, err
			}
			return w.Result(), nil
		}
		if url == strings.TrimSuffix(DefaultLatestReleaseURL, "/latest")+"?per_page=50" {
			w := httptest.NewRecorder()
			if err := json.NewEncoder(w).Encode([]GitHubRelease{rel}); err != nil {
				return nil, err
			}
			return w.Result(), nil
		}
		for _, a := range []string{name, "SHA256SUMS.txt", "deziromenu-" + v + ".sigstore.json"} {
			if url == prefix+a {
				f, err := os.Open(filepath.Join(dir, a))
				if err != nil {
					return nil, err
				}
				st, err := f.Stat()
				if err != nil {
					f.Close()
					return nil, err
				}
				return &http.Response{StatusCode: 200, Header: make(http.Header), ContentLength: st.Size(), Body: f}, nil
			}
		}
		return nil, fmt.Errorf("unexpected release URL %q", url)
	})}
	c := New(Options{CurrentVersion: from, HTTPClient: hc})
	c.SetPreview(preview)
	info, ok, err := c.Check(t.Context(), "")
	if err != nil || !ok || info == nil || info.Version != v || info.AssetName != name || info.AssetSize <= 0 {
		t.Fatalf("check %s -> %s: ok=%v err=%v", from, v, ok, err)
	}
	path, err := c.DownloadAndVerify(t.Context(), info, t.TempDir(), nil)
	if err != nil || info.ExpectedSHA256 != digest {
		t.Fatalf("download digest=%s err=%v", info.ExpectedSHA256, err)
	}
	var steps []string
	step := func(s string) func(context.Context) error {
		return func(context.Context) error { steps = append(steps, s); return nil }
	}
	hooks := UpgradeHooks{
		StopWrites: step("writes"), CommitCheckpoint: step("checkpoint"), StopEngine: step("engine"), StopAllHelpers: step("helpers"),
		LaunchInstaller: func(_ context.Context, p string) error {
			if p != path {
				t.Fatal("wrong installer", p)
			}
			if f, err := os.OpenFile(p, os.O_WRONLY, 0); err == nil {
				f.Close()
				t.Fatal("unlocked installer")
			}
			steps = append(steps, "launch")
			return nil
		}, QuitSelf: func() { steps = append(steps, "quit") },
	}
	for _, bad := range []string{"wrong digest", "wrong tag", "wrong name", "disabled preview", "changed on disk"} {
		x := *info
		switch bad {
		case "wrong digest":
			x.ExpectedSHA256 = strings.Repeat("0", 64)
		case "wrong tag":
			x.TagName = "v0.2.0-rc.99"
		case "wrong name":
			x.AssetName = "other.exe"
		case "disabled preview":
			if !rel.Prerelease {
				continue
			}
			c.SetPreview(false)
		case "changed on disk":
			if err = os.WriteFile(path, []byte("changed after download"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err = c.InstallRelease(t.Context(), path, x, hooks); err == nil || len(steps) > 0 {
			t.Fatalf("%s: shutdown reached %v err=%v", bad, steps, err)
		}
		c.SetPreview(preview)
	}
	path, err = c.DownloadAndVerify(t.Context(), info, filepath.Dir(path), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.InstallRelease(t.Context(), path, *info, hooks); err != nil || strings.Join(steps, ",") != "writes,checkpoint,engine,helpers,launch,quit" {
		t.Fatalf("unexpected upgrade %v err=%v", steps, err)
	}
	t.Logf("%s -> %s verified up to locked installer handoff", from, v)
}

// Confirm what each updater would actually offer from a GitHub release
// object. This does not claim that an ARM64 device ran the selected binary.
func checkPublishedPlatforms(t *testing.T, r GitHubRelease, v string) {
	t.Helper()
	for arch, rpmArch := range map[string]string{"amd64": "x86_64", "arm64": "aarch64"} {
		for _, target := range []struct {
			os     string
			family LinuxDistroFamily
			name   string
		}{
			{"windows", "", "deziromenu-" + v + "-windows-" + arch + "-setup.exe"},
			{"linux", DistroDebian, "deziromenu_" + v + "_" + arch + ".deb"},
			{"linux", DistroRPM, "deziromenu-" + v + "-1." + rpmArch + ".rpm"},
			{"linux", DistroArch, "PKGBUILD"},
		} {
			c := New(Options{OS: target.os, Arch: arch, LinuxDistro: target.family})
			info := SelectInstallerAsset(r, target.os, arch, target.family)
			if !c.candidate(r) || info.Version != v || info.ChecksumURL != DefaultWebRepoURL+"/releases/download/v"+v+"/SHA256SUMS.txt" {
				t.Fatalf("not a complete release for %s", target.name)
			}
			if target.family == DistroArch {
				if info.InstallHint == "" || r.Prerelease && info.InstallHint != DefaultWebRepoURL+"/releases/download/v"+v+"/PKGBUILD" {
					t.Fatal("bad Arch hint", info.InstallHint)
				}
				continue
			}
			if info.AssetName != target.name || info.AssetSize <= 0 {
				t.Fatalf("offered %s instead of %s", info.AssetName, target.name)
			}
		}
	}
}
