package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The quit helper must work with a portable profile. It must never
// signal a different installation (including one with the same basename).
func TestInstallerSignalScope(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := watchInstallation(exe)
	defer stop()
	for _, name := range []string{filepath.Base(exe), filepath.Join(t.TempDir(), filepath.Base(exe)), filepath.Join(filepath.Dir(exe), "other.exe")} {
		if sameInstallationImage(name, exe) {
			t.Fatalf("accepted unrelated target %q", name)
		}
		NotifyReplacement(name)
	}
	if ctx.Err() != nil {
		t.Fatal("unrelated installer signal")
	}
	NotifyReplacement(strings.ToUpper(exe))
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("missed uppercase installation path")
	}
}
