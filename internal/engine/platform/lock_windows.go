//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

type windowsFileLock struct {
	path   string
	handle windows.Handle
}

// AcquireFileLock acquires a real exclusive Win32 LockFileEx lock on path.
// If blocking is false and the lock is held, returns ErrLockHeld immediately.
func AcquireFileLock(path string, blocking bool) (FileLock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("mkdir lock dir: %w", err)
	}
	p16, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		p16,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("open lock file %q: %w", path, err)
	}

	flags := uint32(windows.LOCKFILE_EXCLUSIVE_LOCK)
	if !blocking {
		flags |= windows.LOCKFILE_FAIL_IMMEDIATELY
	}
	var ol windows.Overlapped
	if err := windows.LockFileEx(h, flags, 0, 1, 0, &ol); err != nil {
		_ = windows.CloseHandle(h)
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil, ErrLockHeld
		}
		return nil, fmt.Errorf("LockFileEx(%q): %w", path, err)
	}

	return &windowsFileLock{path: path, handle: h}, nil
}

func (l *windowsFileLock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

func (l *windowsFileLock) Release() error {
	if l == nil || l.handle == 0 {
		return nil
	}
	var ol windows.Overlapped
	_ = windows.UnlockFileEx(l.handle, 0, 1, 0, &ol)
	err := windows.CloseHandle(l.handle)
	l.handle = 0
	return err
}
