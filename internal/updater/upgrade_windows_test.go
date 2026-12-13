package updater

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUntrustedUpdateKeepsLauncherRunning(t *testing.T) {
	path := filepath.Join(t.TempDir(), "setup.exe")
	data := []byte("unsigned preview")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	stopped := false
	err := PrepareAndLaunchUpgrade(t.Context(), path, fmt.Sprintf("%x", sha256.Sum256(data)), UpgradeHooks{
		StopWrites: func(context.Context) error { stopped = true; return errors.New("unexpected shutdown") },
	})
	if stopped || err == nil || !strings.Contains(err.Error(), "Authenticode") {
		t.Fatalf("untrusted update reached shutdown: stopped=%v err=%v", stopped, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("verifier leaked handle: %v", err)
	}
}

// Pass a known, trusted, embedded-signed PE to test the native success path
// without executing it or adding certificates to the system store.
func TestWindowsTrustedUpdateFile(t *testing.T) {
	sample := os.Getenv("DEZIROMENU_SIGNED_FIXTURE")
	if sample == "" {
		t.Skip("requires a signed PE fixture")
	}
	data, err := os.ReadFile(sample)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "setup.exe")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	release, err := verifyInstaller(path, fmt.Sprintf("%x", sha256.Sum256(data)))
	if err != nil {
		t.Fatal(err)
	}
	if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
		f.Close()
		release()
		t.Fatal("verified update can be overwritten")
	}
	if err := os.Rename(path, path+".moved"); err == nil {
		release()
		t.Fatal("verified update can be replaced")
	}
	release()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseProvenance(t *testing.T) {
	data, err := os.ReadFile("testdata/v0.1.8.sigstore.json")
	if err != nil {
		t.Fatal(err)
	}
	const name = "deziromenu-0.1.8-windows-amd64-setup.exe"
	const hash = "9d53d8d73618bfe05e38e26ad05baf528a6be44af98582514ff1a45c48035d74"
	if err = verifyProvenance(data, "0.1.8", name, hash); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ version, file, digest string }{
		{"0.1.9", name, hash},
		{"0.1.8", "deziromenu-0.1.8-windows-arm64-setup.exe", hash},
		{"0.1.8", name, strings.Repeat("0", 64)},
	} {
		if verifyProvenance(data, tc.version, tc.file, tc.digest) == nil {
			t.Errorf("accepted mismatched provenance %+v", tc)
		}
	}
}

// Redirect only the test HTTP client, keeping the production verifier,
// official repository identity and native Windows file lock in the path.
type fixtureTransport func(*http.Request) (*http.Response, error)

func (f fixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestInstallPublishedRelease(t *testing.T) {
	if runtime.GOARCH != "amd64" {
		t.Skip("amd64 fixture")
	}
	const name = "deziromenu-0.1.8-windows-amd64-setup.exe"
	const hash = "9d53d8d73618bfe05e38e26ad05baf528a6be44af98582514ff1a45c48035d74"
	b, err := os.ReadFile("testdata/v0.1.8.sigstore.json")
	if err != nil {
		t.Fatal(err)
	}
	c := New(Options{CurrentVersion: "0.1.7", HTTPClient: &http.Client{Transport: fixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != DefaultWebRepoURL+"/releases/download/v0.1.8/deziromenu-0.1.8.sigstore.json" {
			return nil, errors.New("wrong bundle URL")
		}
		w := httptest.NewRecorder()
		_, _ = w.Write(b)
		return w.Result(), nil
	})}})
	info := model.UpdateInfo{Version: "0.1.8", AssetName: name, ExpectedSHA256: hash}
	stopped, launched := false, false
	hooks := UpgradeHooks{StopWrites: func(context.Context) error { stopped = true; return nil }, LaunchInstaller: func(_ context.Context, path string) error {
		if !stopped {
			t.Fatal("unexpected order")
		}
		if f, err := os.OpenFile(path, os.O_WRONLY, 0); err == nil {
			f.Close()
			t.Fatal("installer was not locked")
		}
		launched = true
		return nil
	}}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.InstallRelease(t.Context(), path, info, hooks); err == nil || stopped || launched {
		t.Fatal("tampered installer reached shutdown")
	}
	if dir := os.Getenv("DEZIROMENU_RELEASE_FIXTURES"); dir != "" {
		if err := c.InstallRelease(t.Context(), filepath.Join(dir, name), info, hooks); err != nil || !launched {
			t.Fatalf("release rejected: %v", err)
		}
	}
}
