//go:build windows

package updater

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modShell32       = windows.NewLazySystemDLL("shell32.dll")
	procShellExecute = modShell32.NewProc("ShellExecuteW")
)

var siblingExeNames = map[string]bool{
	"deziromenud.exe":            true,
	"deziromenu-extractor.exe":   true,
	"deziromenuctl.exe":          true,
	"deziromenu-ntfs-helper.exe": true,
}

// StopSiblingProcesses cleanly terminates any lingering DeziroMenu helper/daemon processes
// on Windows via Win32 Toolhelp snapshot + TerminateProcess (zero console flash) so NSIS
// can overwrite every installed binary cleanly. Never terminates the calling process.
func StopSiblingProcesses(ctx context.Context) error {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return fmt.Errorf("snapshot processes: %w", err)
	}
	defer windows.CloseHandle(snap)

	selfPID := uint32(os.Getpid())
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}

	var firstErr error
	for {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		exeName := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		if entry.ProcessID != selfPID && siblingExeNames[exeName] {
			h, openErr := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, entry.ProcessID)
			if openErr == nil {
				if termErr := windows.TerminateProcess(h, 0); termErr != nil && firstErr == nil {
					firstErr = termErr
				} else {
					_, _ = windows.WaitForSingleObject(h, 1500)
				}
				_ = windows.CloseHandle(h)
			}
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return firstErr
}

// defaultLaunchInstaller spawns the verified Windows NSIS/MSI installer completely detached
// so its GUI wizard displays normally and survives deziromenu.exe exiting immediately afterward.
func defaultLaunchInstaller(installerPath string) error {
	absPath, err := filepath.Abs(installerPath)
	if err != nil {
		absPath = installerPath
	}

	if strings.HasSuffix(strings.ToLower(absPath), ".msi") {
		cmd := exec.Command("msiexec", "/i", absPath)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
		}
		return cmd.Start()
	}

	// Prefer ShellExecuteW("open") so Windows handles detached GUI launch and optional UAC cleanly.
	verbPtr, err := windows.UTF16PtrFromString("open")
	if err == nil {
		filePtr, err2 := windows.UTF16PtrFromString(absPath)
		dirPtr, err3 := windows.UTF16PtrFromString(filepath.Dir(absPath))
		if err2 == nil && err3 == nil {
			ret, _, _ := procShellExecute.Call(
				0,
				uintptr(unsafe.Pointer(verbPtr)),
				uintptr(unsafe.Pointer(filePtr)),
				0,
				uintptr(unsafe.Pointer(dirPtr)),
				windows.SW_SHOWNORMAL,
			)
			if ret > 32 {
				return nil
			}
		}
	}

	// Fallback: direct detached process group (never set CREATE_NO_WINDOW so NSIS UI renders).
	cmd := exec.Command(absPath)
	cmd.Dir = filepath.Dir(absPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP,
	}
	return cmd.Start()
}
