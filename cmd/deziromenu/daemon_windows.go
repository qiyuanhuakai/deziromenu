//go:build windows

package main

import (
	"context"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/seekfs"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32DLL            = windows.NewLazySystemDLL("shell32.dll")
	procSetAppUserModelID = shell32DLL.NewProc("SetCurrentProcessExplicitAppUserModelID")
)

func setProcessAppUserModelID(appID string) {
	if appID == "" {
		return
	}
	if ptr, err := windows.UTF16PtrFromString(appID); err == nil {
		_, _, _ = procSetAppUserModelID.Call(uintptr(unsafe.Pointer(ptr)))
	}
}

func configureDaemonCmd(cmd *exec.Cmd) {
	const createNoWindow = 0x08000000
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
}

// daemonSupervisor binds GUI-spawned daemon processes to a Win32 Job Object with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so Tray Quit (or crash) NEVER leaves an orphaned
// deziromenud.exe or deziromenu-extractor.exe scanning process running (v0.1.5 REG-035).
type daemonSupervisor struct {
	mu     sync.Mutex
	job    windows.Handle
	cmd    *exec.Cmd
	done   chan struct{}
	pid    int
	closed bool
}

func newDaemonSupervisor() *daemonSupervisor {
	s := &daemonSupervisor{}
	job, err := windows.CreateJobObject(nil, nil)
	if err == nil && job != 0 {
		var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
		if _, setErr := windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			uint32(unsafe.Sizeof(info)),
		); setErr == nil {
			s.job = job
		} else {
			_ = windows.CloseHandle(job)
		}
	}
	return s
}

func (s *daemonSupervisor) JobActive() bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.job != 0 && !s.closed
}

func (s *daemonSupervisor) Track(cmd *exec.Cmd) {
	if s == nil || cmd == nil || cmd.Process == nil {
		return
	}
	done := make(chan struct{})
	pid := cmd.Process.Pid

	s.mu.Lock()
	s.cmd = cmd
	s.done = done
	s.pid = pid
	job := s.job
	s.mu.Unlock()

	if job != 0 && pid > 0 {
		if h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid)); err == nil {
			_ = windows.AssignProcessToJobObject(job, h)
			_ = windows.CloseHandle(h)
		}
	}

	go func() {
		_ = cmd.Wait()
		close(done)
	}()
}

// TerminateAndClose waits up to graceWait for graceful daemon exit, then forcefully kills
// any lingering daemon/scanner child and terminates/closes the Win32 Job Object.
func (s *daemonSupervisor) TerminateAndClose(graceWait time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	cmd := s.cmd
	done := s.done
	job := s.job
	s.job = 0
	s.closed = true
	s.mu.Unlock()

	if done != nil && graceWait > 0 {
		select {
		case <-done:
		case <-time.After(graceWait):
		}
	}

	if cmd != nil && cmd.Process != nil {
		// Still running after graceful stop -> force kill immediately.
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
		}
	}

	if job != 0 {
		_ = windows.TerminateJobObject(job, 0)
		_ = windows.CloseHandle(job)
	}

	if done != nil {
		select {
		case <-done:
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func endManagedSeekFS(profile string, stop bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if !stop {
		return seekfs.SessionProfile(profile).ParkSession(ctx)
	}
	return seekfs.SessionProfile(profile).StopSession(ctx)
}

func needsNTFSConsent(ctx context.Context, profile string) bool {
	return seekfs.SessionProfile(profile).NeedsConsent(ctx)
}
