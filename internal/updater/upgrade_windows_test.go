package updater

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
