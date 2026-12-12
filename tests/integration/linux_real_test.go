//go:build linux

package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/protocol"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// TestLinuxRealPlatformAndSecurity exercises real Linux kernel primitives inside a native Linux runtime:
//   - PORT-002 / AC-QRY-02: case-sensitive A vs a, literal backslash in filename, non-UTF-8 raw filename bytes
//   - PORT-003 / IDX-004: real recursive inotify live file create/rename/delete + /proc & /sys rejection
//   - PORT-004: real unix.Mmap/Munmap + real unix.Flock contention
//   - PORT-005 / AC-SEC-01: 0700 runtime dir, 0600 UDS socket, and real /proc/<pid>/smaps_rollup PSS telemetry
func TestLinuxRealPlatformAndSecurity(t *testing.T) {
	root := t.TempDir()
	corpus := filepath.Join(root, "linux_corpus")
	subDir := filepath.Join(corpus, "nested", "leaf")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. PORT-004: Real unix.Mmap + unix.Flock verification.
	t.Run("PORT-004_real_mmap_and_flock", func(t *testing.T) {
		f := filepath.Join(root, "mmap_probe.bin")
		payload := []byte("DeziroMenu-Linux-Real-Mmap-Payload-0123456789")
		if err := os.WriteFile(f, payload, 0o600); err != nil {
			t.Fatal(err)
		}
		mf, err := platform.MapFileReadOnly(f)
		if err != nil {
			t.Fatalf("MapFileReadOnly: %v", err)
		}
		if string(mf.Data()) != string(payload) {
			t.Errorf("mmap data mismatch: got %q", string(mf.Data()))
		}
		if err := mf.Close(); err != nil {
			t.Errorf("Munmap Close: %v", err)
		}

		lockPath := filepath.Join(root, "flock_probe.lock")
		l1, err := platform.AcquireFileLock(lockPath, false)
		if err != nil {
			t.Fatalf("AcquireFileLock #1: %v", err)
		}
		defer func() { _ = l1.Release() }()
		if _, err := platform.AcquireFileLock(lockPath, false); err == nil {
			t.Errorf("PORT-004 VIOLATION: second non-blocking AcquireFileLock succeeded on locked file (no-op lock!)")
		}
	})

	// 2. PORT-002 / AC-QRY-02: Case-sensitive A/a, backslash in filename, non-UTF-8 raw bytes filename.
	fileUpper := filepath.Join(corpus, "CaseProbe_Alpha.txt")
	fileLower := filepath.Join(corpus, "caseprobe_alpha.txt")
	fileBackslash := filepath.Join(corpus, `back\slash_name.txt`)
	fileInvalidUTF8 := string(append([]byte(corpus+"/raw_nonutf8_"), 0xFF, 0xFE, '.', 't', 'x', 't'))

	for _, p := range []string{fileUpper, fileLower, fileBackslash, fileInvalidUTF8} {
		if err := os.WriteFile(p, []byte("linux test file"), 0o644); err != nil {
			t.Fatalf("create %q: %v", p, err)
		}
	}

	eng, err := core.Open(core.Options{
		InstanceID:     "linux-real-test",
		OwnerMode:      model.OwnerModeDaemon,
		StateDir:       filepath.Join(root, "state"),
		IndexDir:       filepath.Join(root, "index"),
		DebounceWindow: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer func() { _ = eng.Close() }()

	// 3. PORT-003: Virtual filesystem mounts (/proc, /sys) MUST be rejected.
	t.Run("PORT-003_reject_virtual_mounts", func(t *testing.T) {
		for _, bad := range []string{"/proc", "/sys", "/dev"} {
			if _, err := eng.AddSource(protocol.SourcesAddParams{
				NativeRoot: bad,
				NamePolicy: model.NamePolicy{Enabled: true},
			}); err == nil {
				t.Errorf("PORT-003 VIOLATION: virtual mount %s was accepted as a source", bad)
			}
		}
	})

	if _, err := eng.AddSource(protocol.SourcesAddParams{
		NativeRoot: corpus,
		NamePolicy: model.NamePolicy{Enabled: true},
	}); err != nil {
		t.Fatalf("AddSource corpus: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := eng.WaitIdle(ctx); err != nil {
		t.Fatalf("WaitIdle: %v", err)
	}

	t.Run("AC-QRY-02_case_backslash_nonutf8", func(t *testing.T) {
		// Both CaseProbe_Alpha.txt and caseprobe_alpha.txt must coexist with distinct ResultIDs and exact native paths!
		astCase, _ := query.Parse("caseprobe_alpha")
		bCase := eng.Search(ctx, model.SearchRequest{RequestID: "lc1", Scope: model.ScopeFiles, Query: astCase, Limit: 10})
		if len(bCase.Items) != 2 {
			t.Fatalf("AC-QRY-02 VIOLATION: expected 2 distinct case-sensitive entries (A vs a), got %d (%+v)", len(bCase.Items), bCase.Items)
		}
		if bCase.Items[0].ResultID == bCase.Items[1].ResultID {
			t.Errorf("AC-QRY-02 VIOLATION: case-sensitive A and a collided on ResultID %q", bCase.Items[0].ResultID)
		}
		paths := map[string]bool{bCase.Items[0].NativePath: true, bCase.Items[1].NativePath: true}
		if !paths[fileUpper] || !paths[fileLower] {
			t.Errorf("AC-QRY-02 VIOLATION: native paths altered: got %v", paths)
		}

		// Literal backslash in Linux filename must be preserved verbatim!
		astBS, _ := query.Parse("slash_name")
		bBS := eng.Search(ctx, model.SearchRequest{RequestID: "lc2", Scope: model.ScopeFiles, Query: astBS, Limit: 10})
		if len(bBS.Items) != 1 || bBS.Items[0].NativePath != fileBackslash {
			t.Errorf("AC-QRY-02 VIOLATION: backslash filename not preserved: got %+v want %q", bBS.Items, fileBackslash)
		}

		// Non-UTF-8 raw filename preserved via opaque entry/target ID & raw native bytes!
		astRaw, _ := query.Parse("raw_nonutf8_")
		bRaw := eng.Search(ctx, model.SearchRequest{RequestID: "lc3", Scope: model.ScopeFiles, Query: astRaw, Limit: 10})
		if len(bRaw.Items) != 1 {
			t.Fatalf("AC-QRY-02 VIOLATION: non-UTF-8 file not indexed/found, got %d items", len(bRaw.Items))
		}
		if bRaw.Items[0].TargetRef.FileRef == nil || len(bRaw.Items[0].TargetRef.FileRef.CurrentNativePathBytes) == 0 {
			t.Errorf("AC-QRY-02 VIOLATION: non-UTF-8 file missing CurrentNativePathBytes")
		}
	})

	// 4. PORT-003: Real recursive inotify live create -> rename -> delete reflection.
	t.Run("PORT-003_real_recursive_inotify", func(t *testing.T) {
		newSub := filepath.Join(subDir, "dynamic_watch_dir")
		if err := os.MkdirAll(newSub, 0o755); err != nil {
			t.Fatal(err)
		}
		time.Sleep(150 * time.Millisecond)

		created := filepath.Join(newSub, "inotify_live_created.txt")
		if err := os.WriteFile(created, []byte("inotify"), 0o644); err != nil {
			t.Fatal(err)
		}
		astCreate, _ := query.Parse("inotify_live_created")
		waitUntil(t, 5*time.Second, "inotify create reflected", func() bool {
			b := eng.Search(ctx, model.SearchRequest{RequestID: "ic", Scope: model.ScopeFiles, Query: astCreate, Limit: 5})
			return len(b.Items) == 1
		})

		renamed := filepath.Join(newSub, "inotify_live_renamed.txt")
		if err := os.Rename(created, renamed); err != nil {
			t.Fatal(err)
		}
		astRename, _ := query.Parse("inotify_live_renamed")
		waitUntil(t, 5*time.Second, "inotify rename reflected", func() bool {
			b := eng.Search(ctx, model.SearchRequest{RequestID: "ir", Scope: model.ScopeFiles, Query: astRename, Limit: 5})
			return len(b.Items) == 1
		})

		if err := os.Remove(renamed); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 5*time.Second, "inotify delete reflected", func() bool {
			b := eng.Search(ctx, model.SearchRequest{RequestID: "id", Scope: model.ScopeFiles, Query: astRename, Limit: 5})
			return len(b.Items) == 0
		})
	})

	// 5. PORT-005: UDS 0700 dir / 0600 socket permissions + real Linux PSS telemetry.
	t.Run("PORT-005_uds_permissions_and_pss", func(t *testing.T) {
		runDir := filepath.Join(root, "private_run")
		sockPath := filepath.Join(runDir, "deziromenud.sock")
		ln, err := platform.ListenIPC(sockPath)
		if err != nil {
			t.Fatalf("ListenIPC: %v", err)
		}
		defer func() { _ = ln.Close() }()

		dirInfo, err := os.Stat(runDir)
		if err != nil {
			t.Fatal(err)
		}
		if perm := dirInfo.Mode().Perm(); perm != 0o700 {
			t.Errorf("AC-SEC-01 VIOLATION: runtime dir perm=%#o, want 0700", perm)
		}
		sockInfo, err := os.Stat(sockPath)
		if err != nil {
			t.Fatal(err)
		}
		if perm := sockInfo.Mode().Perm(); perm != 0o600 {
			t.Errorf("AC-SEC-01 VIOLATION: UDS socket perm=%#o, want 0600", perm)
		}

		// Verify real Linux /proc/self/smaps_rollup PSS & /proc/self/fd stats.
		mem := platform.ProcessMemoryStats()
		if mem.PSSBytes == 0 && mem.WorkingSetBytes == 0 {
			t.Errorf("PORT-005 VIOLATION: ProcessMemoryStats returned 0 PSS & 0 RSS on Linux")
		}
		if mem.OpenHandles == 0 {
			t.Errorf("PORT-005 VIOLATION: ProcessMemoryStats returned 0 OpenHandles on Linux")
		}
		t.Logf("LINUX_SELF_MEM: PSS=%.2fMiB RSS=%.2fMiB Private=%.2fMiB OpenFDs=%d",
			float64(mem.PSSBytes)/(1024*1024), float64(mem.WorkingSetBytes)/(1024*1024),
			float64(mem.PrivateBytes)/(1024*1024), mem.OpenHandles)
	})
}

// TestLinuxMultiProcessPSS verifies real Linux deziromenud + deziromenuctl + extractor E2E with /proc/<pid>/smaps_rollup PSS.
func TestLinuxMultiProcessPSS(t *testing.T) {
	root := repoRoot(t)
	binDir := t.TempDir()
	for _, b := range []struct{ pkg, name string }{
		{"./cmd/deziromenud", "deziromenud"},
		{"./cmd/deziromenuctl", "deziromenuctl"},
		{"./cmd/deziromenu-extractor", "deziromenu-extractor"},
	} {
		cmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-o", filepath.Join(binDir, b.name), b.pkg)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", b.pkg, err, string(out))
		}
	}

	portDir := t.TempDir()
	corpusDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(corpusDir, "linux_e2e_report.txt"), []byte("DeziroMenu Linux real daemon content 索引验证\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(portDir, "run", "deziromenud.sock")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dCmd := exec.CommandContext(ctx, filepath.Join(binDir, "deziromenud"), "serve", "--foreground", "--owner", "daemon", "--portable", portDir, "--ipc", sock)
	if err := dCmd.Start(); err != nil {
		t.Fatalf("start deziromenud: %v", err)
	}
	defer func() {
		cancel()
		_ = dCmd.Wait()
	}()

	ctl := func(args ...string) ([]byte, error) {
		full := append([]string{"--no-start", "--portable", portDir, "--ipc", sock}, args...)
		return exec.Command(filepath.Join(binDir, "deziromenuctl"), full...).CombinedOutput()
	}

	waitUntil(t, 5*time.Second, "linux daemon ready", func() bool {
		_, err := ctl("index", "status", "--json")
		return err == nil
	})
	if out, err := ctl("sources", "add", "--content", "--json", corpusDir); err != nil {
		t.Fatalf("sources add: %v\n%s", err, string(out))
	}
	waitUntil(t, 10*time.Second, "linux content search hit", func() bool {
		out, err := ctl("search", "--scope", "content", "--query", "索引验证", "--json")
		return err == nil && strings.Contains(string(out), "linux_e2e_report.txt")
	})

	// Read real /proc/<pid>/smaps_rollup for deziromenud!
	smaps, err := os.ReadFile(fmt.Sprintf("/proc/%d/smaps_rollup", dCmd.Process.Pid))
	if err == nil {
		for _, line := range strings.Split(string(smaps), "\n") {
			if strings.HasPrefix(line, "Pss:") || strings.HasPrefix(line, "Rss:") || strings.HasPrefix(line, "Private_") {
				t.Logf("LINUX_DAEMON_SMAPS: %s", strings.TrimSpace(line))
			}
		}
	}
	if fds, err := os.ReadDir(fmt.Sprintf("/proc/%d/fd", dCmd.Process.Pid)); err == nil {
		t.Logf("LINUX_DAEMON_FDS: %d", len(fds))
	}

	diagOut, err := ctl("diagnostics", "--json")
	if err == nil {
		var diag model.DiagnosticsSummary
		if json.Unmarshal(diagOut, &diag) == nil {
			t.Logf("LINUX_DAEMON_DIAG: mem_pss=%dB mem_private=%dB mem_rss=%dB fds=%d",
				diag.Memory.PSSBytes, diag.Memory.PrivateBytes, diag.Memory.WorkingSetBytes, diag.Memory.OpenHandles)
		}
	}

	if out, err := ctl("daemon", "stop", "--json"); err != nil {
		t.Fatalf("daemon stop: %v\n%s", err, string(out))
	}
}
