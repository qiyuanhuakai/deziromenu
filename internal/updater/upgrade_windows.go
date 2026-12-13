//go:build windows

package updater

import (
	"errors"
	"fmt"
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

// Hold a read-only shared handle across hashing, signature verification and
// ShellExecute. Windows will reject writes, delete and rename during this time.
func pinInstaller(path, expectedSHA256 string) (windows.Handle, func(), error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return 0, nil, fmt.Errorf("open update for verification: %w", err)
	}
	release := func() { _ = windows.CloseHandle(h) }
	if err := VerifyFileSHA256(path, expectedSHA256); err != nil {
		release()
		return 0, nil, err
	}
	return h, release, nil
}

func verifyInstaller(path, expectedSHA256 string) (func(), error) {
	h, release, err := pinInstaller(path, expectedSHA256)
	if err != nil {
		return nil, err
	}
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		release()
		return nil, err
	}
	file := windows.WinTrustFileInfo{Size: uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})), FilePath: p, File: h}
	data := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_WHOLECHAIN,
		ProvFlags:                       windows.WTD_REVOCATION_CHECK_CHAIN_EXCLUDE_ROOT | windows.WTD_DISABLE_MD2_MD4,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&file),
	}
	verifyErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	data.StateAction = windows.WTD_STATEACTION_CLOSE
	closeErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &windows.WINTRUST_ACTION_GENERIC_VERIFY_V2, &data)
	if err := errors.Join(verifyErr, closeErr); err != nil {
		release()
		return nil, fmt.Errorf("update Authenticode verification failed: %w", err)
	}
	return release, nil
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
