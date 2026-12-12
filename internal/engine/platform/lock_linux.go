//go:build linux

package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type linuxFileLock struct {
	path string
	file *os.File
}

// AcquireFileLock acquires a real Linux exclusive flock(2) lock on path.
// Unlike upstream seekfs content_volume_lock_other.go, this is NEVER a no-op (PORT-004).
func AcquireFileLock(path string, blocking bool) (FileLock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("mkdir lock dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open lock file %q: %w", path, err)
	}

	how := unix.LOCK_EX
	if !blocking {
		how |= unix.LOCK_NB
	}
	if err := unix.Flock(int(f.Fd()), how); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrLockHeld
		}
		return nil, fmt.Errorf("flock(%q): %w", path, err)
	}

	return &linuxFileLock{path: path, file: f}, nil
}

func (l *linuxFileLock) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

func (l *linuxFileLock) Release() error {
	if l == nil || l.file == nil {
		return nil
	}
	_ = unix.Flock(int(l.file.Fd()), unix.LOCK_UN)
	err := l.file.Close()
	l.file = nil
	return err
}
