//go:build linux

package extractor

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func openHandleVerified(path, allowedRoot string) (*os.File, handleMeta, Status, string, error) {
	// Open with O_NOFOLLOW so a symlink swap at the target cannot silently escape allowedRoot.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, handleMeta{}, classifyUnixOpenErr(err), err.Error(), &os.PathError{Op: "open", Path: path, Err: err}
	}

	f := os.NewFile(uintptr(fd), path)
	meta, statErr := statOpenHandle(f)
	if statErr != nil {
		_ = f.Close()
		return nil, handleMeta{}, classifyUnixOpenErr(statErr), statErr.Error(), statErr
	}
	if meta.IsDir {
		_ = f.Close()
		return nil, meta, StatusFormatUnsupported, "path is a directory", nil
	}

	if allowedRoot != "" {
		resolvedRoot, rerr := filepath.EvalSymlinks(allowedRoot)
		if rerr != nil {
			_ = f.Close()
			return nil, handleMeta{}, StatusPermissionDenied, "failed to resolve allowed root: " + rerr.Error(), rerr
		}
		// Prefer kernel-reported fd path via /proc/self/fd/<fd>; fall back to canonical parent+base.
		resolvedTarget, perr := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
		if perr != nil {
			parentReal, derr := filepath.EvalSymlinks(filepath.Dir(path))
			if derr != nil {
				_ = f.Close()
				return nil, handleMeta{}, StatusPermissionDenied, "failed to resolve file parent: " + derr.Error(), derr
			}
			resolvedTarget = filepath.Join(parentReal, filepath.Base(path))
		}
		meta.ResolvedPath = resolvedTarget
		if !isPathWithinRoot(resolvedTarget, resolvedRoot, false) {
			_ = f.Close()
			return nil, handleMeta{}, StatusPermissionDenied, "opened file descriptor resolves outside allowed content root", nil
		}
	}

	return f, meta, StatusOK, "", nil
}

func statOpenHandle(f *os.File) (handleMeta, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return handleMeta{}, err
	}
	isDir := (st.Mode & unix.S_IFMT) == unix.S_IFDIR
	return handleMeta{
		DeviceID:       uint64(st.Dev),
		FileID:         uint64(st.Ino),
		Size:           st.Size,
		ModUnixNano:    st.Mtim.Nano(),
		ChangeUnixNano: st.Ctim.Nano(),
		IsDir:          isDir,
	}, nil
}

func pathMatchesHandle(path string, expected handleMeta) (bool, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return false, err
	}
	return uint64(st.Dev) == expected.DeviceID && uint64(st.Ino) == expected.FileID, nil
}

func classifyUnixOpenErr(err error) Status {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		switch errno {
		case unix.EACCES, unix.EPERM, unix.ELOOP:
			return StatusPermissionDenied
		}
	}
	if errors.Is(err, os.ErrPermission) {
		return StatusPermissionDenied
	}
	return StatusError
}
