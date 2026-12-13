package integration_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// Windows ships the seekfs client and supervisor. Linux alone links
// the local directory indexer and extractor. Check actual build graphs,
// including cross-builds where the Windows executables cannot be run.
func TestAC_SEC_03_PlatformBackendIsolation(t *testing.T) {
	for _, goos := range []string{"windows", "linux"} {
		cmd := exec.Command("go", "list", "-deps", "-tags", "mygo_nowebview", "./cmd/deziromenu", "./cmd/deziromenud", "./cmd/deziromenuctl")
		cmd.Dir = repoRoot(t)
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0")
		raw, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s dependencies: %v %s", goos, err, raw)
		}
		deps := strings.Fields(string(raw))
		for pkg, want := range map[string]bool{
			"engine/ntfshelper": false,
			"engine/core":       goos == "linux",
			"extractor":         goos == "linux",
			"engine/seekfs":     goos == "windows",
		} {
			if slices.Contains(deps, "github.com/qiyuanhuakai/deziromenu/internal/"+pkg) != want {
				t.Errorf("%s dependency %s want %v", goos, pkg, want)
			}
		}
	}
}

func TestAC_SEC_03_ImportedNTFSGracefulFallback(t *testing.T) {
	workDir := t.TempDir()
	eng, err := core.Open(core.Options{
		InstanceID:      "ac-sec-03-fallback",
		OwnerMode:       model.OwnerModeDaemon,
		StateDir:        filepath.Join(workDir, "state"),
		IndexDir:        filepath.Join(workDir, "index"),
		DisableWatchers: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer func() { _ = eng.Close() }()

	dataDir := filepath.Join(workDir, "docs")
	res, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: dataDir,
		Mode:       model.SourceModeNTFSAccelerated,
		NamePolicy: model.NamePolicy{Enabled: true},
	})
	if err != nil {
		t.Fatalf("AddSource with NTFS mode should gracefully fall back, not error: %v", err)
	}
	st := eng.IndexStatus(res.Source.SourceID)
	if len(st.Statuses) != 1 || st.Statuses[0].Mode != model.SourceModeDirectoryWalk || st.Statuses[0].FallbackReason == "" {
		t.Errorf("IDX-005 VIOLATION: expected effective Mode=directory_walk with explicit FallbackReason, got %+v", st.Statuses)
	}
	caps := eng.Capabilities()
	if caps.NTFSHelper == nil {
		t.Errorf("IDX-005 VIOLATION: EngineCapabilities.NTFSHelper must be populated")
	}
}
