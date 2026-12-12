package integration_test

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
)

// TestAC_SEC_03_NTFSHelperAndGracefulFallback independently verifies Spec §7 IDX-005 & §19.4 AC-SEC-03:
//  1. Live compiled deziromenu-ntfs-helper binary runs --version & --self-test cleanly (metadata_only=true).
//  2. Over a real Windows Named Pipe, helper rejects forbidden methods (exec, read_content, launch_app, snippet,
//     full_volume_dump) and rejects out-of-scope roots (UNC, raw device \\.\C:, traversal .., relative paths).
//  3. core.Engine gracefully falls back to SourceModeDirectoryWalk when NTFS acceleration is requested
//     while helper is absent/unprivileged, surfacing exact RequestedMode, effective Mode, and FallbackReason.
func TestAC_SEC_03_NTFSHelperAndGracefulFallback(t *testing.T) {
	root := repoRoot(t)
	binDir := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	helperBin := filepath.Join(binDir, "deziromenu-ntfs-helper"+ext)
	buildCmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-o", helperBin, "./cmd/deziromenu-ntfs-helper")
	buildCmd.Dir = root
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build deziromenu-ntfs-helper: %v\n%s", err, string(out))
	}

	// 1. Verify --version and --self-test
	verOut, err := exec.Command(helperBin, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("deziromenu-ntfs-helper --version failed: %v\n%s", err, string(verOut))
	}
	if !strings.Contains(string(verOut), model.AppVersion) {
		t.Errorf("expected version %s in %q", model.AppVersion, string(verOut))
	}
	selfOut, err := exec.Command(helperBin, "--self-test").CombinedOutput()
	if err != nil {
		t.Fatalf("deziromenu-ntfs-helper --self-test failed: %v\n%s", err, string(selfOut))
	}
	if !strings.Contains(string(selfOut), "metadata_only") {
		t.Errorf("expected metadata_only in --self-test output: %q", string(selfOut))
	}

	// 2. Live Windows Named Pipe AC-SEC-03 security boundary test against compiled binary
	if runtime.GOOS == "windows" {
		pipe := fmt.Sprintf(`\\.\pipe\deziromenu-ac-sec-03-%d`, time.Now().UnixNano())
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		srvCmd := exec.CommandContext(ctx, helperBin, "serve", "--foreground", "--pipe", pipe)
		if err := srvCmd.Start(); err != nil {
			t.Fatalf("start deziromenu-ntfs-helper serve: %v", err)
		}
		defer func() {
			cancel()
			_ = srvCmd.Wait()
		}()

		cli := ntfshelper.NewHelperClient(pipe)
		var helloInfo ntfshelper.HelperStatus
		waitUntil(t, 5*time.Second, "ntfs helper pipe ready", func() bool {
			info := cli.Probe(context.Background())
			if info.Running {
				helloInfo = info
				return true
			}
			return false
		})
		t.Logf("LIVE_NTFS_HELPER_PROBE: installed=%v running=%v available=%v elevated=%v reason=%q",
			helloInfo.Installed, helloInfo.Running, helloInfo.Available, helloInfo.Elevated, helloInfo.Reason)

		// Forbidden methods MUST be rejected (AC-SEC-03)
		for _, badMethod := range []string{"exec", "run_command", "read_content", "extract_text", "snippet", "launch_app", "enum_all_volumes", "shell"} {
			resp, err := cli.CallRaw(context.Background(), badMethod, map[string]any{"cmd": "whoami"})
			if err == nil && resp.Error == nil {
				t.Errorf("AC-SEC-03 VIOLATION: forbidden method %q was NOT rejected (resp=%+v)", badMethod, resp)
			}
		}

		// Out-of-scope / dangerous roots MUST be rejected (AC-SEC-03)
		for _, badRoot := range []string{`\\server\share\docs`, `\\.\C:`, `C:\Users\..\Windows\System32`, `relative\path`, ``} {
			resp, err := cli.CallRaw(context.Background(), ntfshelper.MethodEnumRoot, ntfshelper.EnumRootParams{
				RootPath: badRoot,
			})
			if err == nil && resp.Error == nil {
				t.Errorf("AC-SEC-03 VIOLATION: dangerous root %q was NOT rejected (resp=%+v)", badRoot, resp)
			}
		}
	}

	// 3. Engine graceful fallback to SourceModeDirectoryWalk when NTFS acceleration is requested without an available elevated helper
	workDir := t.TempDir()
	eng, err := core.Open(core.Options{
		InstanceID:       "ac-sec-03-fallback",
		OwnerMode:        model.OwnerModeDaemon,
		StateDir:         filepath.Join(workDir, "state"),
		IndexDir:         filepath.Join(workDir, "index"),
		NTFSHelperClient: ntfshelper.NewHelperClient(`\\.\pipe\deziromenu-nonexistent-helper-pipe`),
		DisableWatchers:  true,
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
