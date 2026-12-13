//go:build windows

package integration_test

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/client"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"golang.org/x/sys/windows"
)

// verifyLiveJobObjectKillsDaemon spawns a real deziromenud.exe bound to a Win32 Job Object
// (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE), confirms live IPC Hello, then closes/terminates the
// Job Object (matching cmd/deziromenu/daemon_windows.go on Tray Quit / crash) and asserts
// deziromenud.exe exits cleanly within 2 seconds with zero orphaned process!
func verifyLiveJobObjectKillsDaemon(t *testing.T) {
	t.Helper()
	root := repoRoot(t)
	tmp := t.TempDir()
	daemonExe := filepath.Join(tmp, "deziromenud.exe")

	buildCmd := exec.Command("go", "build", "-ldflags", "-s -w -H=windowsgui", "-o", daemonExe, "./cmd/deziromenud")
	buildCmd.Dir = root
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build deziromenud.exe: %v\n%s", err, string(out))
	}

	portableDir := filepath.Join(tmp, "portable")
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: portableDir})
	if err != nil {
		t.Fatalf("ResolvePaths: %v", err)
	}
	if err := paths.EnsureAllDirs(); err != nil {
		t.Fatalf("EnsureAllDirs: %v", err)
	}
	ipcAddr := `\\.\pipe\DeziroMenu-reg035-` + filepath.Base(tmp)

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatalf("CreateJobObject: %v", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		t.Fatalf("SetInformationJobObject: %v", err)
	}

	cmd := exec.Command(daemonExe, "--portable", portableDir, "--ipc", ipcAddr, "--owner", "gui")
	if err := cmd.Start(); err != nil {
		_ = windows.CloseHandle(job)
		t.Fatalf("start deziromenud.exe: %v", err)
	}
	pid := cmd.Process.Pid
	exitedCh := make(chan error, 1)
	go func() {
		exitedCh <- cmd.Wait()
	}()

	procH, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		_ = cmd.Process.Kill()
		_ = windows.CloseHandle(job)
		t.Fatalf("OpenProcess(%d): %v", pid, err)
	}
	if err := windows.AssignProcessToJobObject(job, procH); err != nil {
		_ = windows.CloseHandle(procH)
		_ = cmd.Process.Kill()
		_ = windows.CloseHandle(job)
		t.Fatalf("AssignProcessToJobObject: %v", err)
	}
	_ = windows.CloseHandle(procH)

	// Verify daemon is genuinely alive & serving IPC Hello before Job Object termination.
	cli := client.New(client.Options{IPCAddress: ipcAddr, ClientName: "reg035-probe", ClientVersion: "0.1.5"})
	defer cli.Close()
	waitUntil(t, 6*time.Second, "live deziromenud IPC Hello", func() bool {
		hCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		_, hErr := cli.Hello(hCtx)
		return hErr == nil
	})

	// Close Job Object (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE) without calling Process.Kill -> MUST kill daemon!
	if err := windows.CloseHandle(job); err != nil {
		t.Fatalf("CloseHandle(job): %v", err)
	}

	select {
	case <-exitedCh:
		t.Logf("REG-035 LIVE PASS: Win32 JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE cleanly terminated deziromenud.exe (PID=%d)", pid)
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-exitedCh
		t.Fatalf("REG-035 REGRESSION: deziromenud.exe (PID=%d) survived Win32 Job Object close (orphaned daemon!)", pid)
	}
}
