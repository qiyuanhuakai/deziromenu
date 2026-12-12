//go:build windows

package extractor

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

type winFileBasicInfo struct {
	CreationTime   int64
	LastAccessTime int64
	LastWriteTime  int64
	ChangeTime     int64
	FileAttributes uint32
	_              uint32
}

func winLongPath(path string) string {
	if strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) {
		return path
	}
	if len(path) < 248 {
		return path
	}
	clean := filepath.Clean(path)
	if !filepath.IsAbs(clean) {
		abs, err := filepath.Abs(clean)
		if err != nil {
			return path
		}
		clean = abs
	}
	if strings.HasPrefix(clean, `\\`) {
		return `\\?\UNC\` + clean[2:]
	}
	return `\\?\` + clean
}

func stripWinExtendedPrefix(p string) string {
	if strings.HasPrefix(p, `\\?\UNC\`) {
		return `\\` + p[len(`\\?\UNC\`):]
	}
	if strings.HasPrefix(p, `\\?\`) {
		return p[len(`\\?\`):]
	}
	return p
}

func openHandleVerified(path, allowedRoot string) (*os.File, handleMeta, Status, string, error) {
	// Pre-check file attributes before opening to avoid hydrating cloud placeholders on open.
	p, err := windows.UTF16PtrFromString(winLongPath(path))
	if err != nil {
		return nil, handleMeta{}, StatusError, err.Error(), err
	}
	attrs, attrErr := windows.GetFileAttributes(p)
	if attrErr != nil {
		return nil, handleMeta{}, classifyWinOpenErr(attrErr), attrErr.Error(), attrErr
	}
	if attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
		return nil, handleMeta{IsDir: true}, StatusFormatUnsupported, "path is a directory", nil
	}
	if IsCloudPlaceholderAttributes(attrs) {
		return nil, handleMeta{IsOffline: true}, StatusContentNotLocal, "content not local (cloud placeholder / offline file)", nil
	}

	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|WinFileFlagOpenNoRecall,
		0,
	)
	if err != nil {
		return nil, handleMeta{}, classifyWinOpenErr(err), err.Error(), &os.PathError{Op: "open", Path: path, Err: err}
	}

	f := os.NewFile(uintptr(h), path)
	meta, statErr := statOpenHandle(f)
	if statErr != nil {
		_ = f.Close()
		return nil, handleMeta{}, classifyWinOpenErr(statErr), statErr.Error(), statErr
	}
	if meta.IsOffline {
		_ = f.Close()
		return nil, meta, StatusContentNotLocal, "content not local (cloud placeholder / offline file)", nil
	}
	if meta.IsDir {
		_ = f.Close()
		return nil, meta, StatusFormatUnsupported, "path is a directory", nil
	}

	// Verify handle-bound final path stays within AllowedRoot (closes symlink/junction escape TOCTOU).
	if allowedRoot != "" {
		resolvedTarget, rerr := finalPathForHandle(h)
		if rerr != nil {
			_ = f.Close()
			return nil, handleMeta{}, StatusPermissionDenied, "failed to verify handle final path: " + rerr.Error(), rerr
		}
		meta.ResolvedPath = resolvedTarget
		resolvedRoot, rootErr := resolveWinRoot(allowedRoot)
		if rootErr != nil {
			_ = f.Close()
			return nil, handleMeta{}, StatusPermissionDenied, "failed to resolve allowed root: " + rootErr.Error(), rootErr
		}
		if !isPathWithinRoot(resolvedTarget, resolvedRoot, true) {
			_ = f.Close()
			return nil, handleMeta{}, StatusPermissionDenied, "opened file handle resolves outside allowed content root", nil
		}
	}

	return f, meta, StatusOK, "", nil
}

func statOpenHandle(f *os.File) (handleMeta, error) {
	h := windows.Handle(f.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return handleMeta{}, err
	}

	size := (int64(info.FileSizeHigh) << 32) | int64(info.FileSizeLow)
	fileID := (uint64(info.FileIndexHigh) << 32) | uint64(info.FileIndexLow)
	modNano := info.LastWriteTime.Nanoseconds()
	changeNano := modNano
	attrs := info.FileAttributes

	// Query FileBasicInfo for accurate ChangeTime (metadata + content change timestamp) and fresh attributes.
	var basic winFileBasicInfo
	if err := windows.GetFileInformationByHandleEx(
		h,
		windows.FileBasicInfo,
		(*byte)(unsafe.Pointer(&basic)),
		uint32(unsafe.Sizeof(basic)),
	); err == nil {
		if basic.ChangeTime > 0 {
			ft := windows.Filetime{
				LowDateTime:  uint32(basic.ChangeTime & 0xFFFFFFFF),
				HighDateTime: uint32(uint64(basic.ChangeTime) >> 32),
			}
			changeNano = ft.Nanoseconds()
		}
		if basic.FileAttributes != 0 {
			attrs = basic.FileAttributes
		}
	}

	return handleMeta{
		DeviceID:       uint64(info.VolumeSerialNumber),
		FileID:         fileID,
		Size:           size,
		ModUnixNano:    modNano,
		ChangeUnixNano: changeNano,
		IsDir:          attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
		IsOffline:      IsCloudPlaceholderAttributes(attrs),
	}, nil
}

func pathMatchesHandle(path string, expected handleMeta) (bool, error) {
	p, err := windows.UTF16PtrFromString(winLongPath(path))
	if err != nil {
		return false, err
	}
	h, err := windows.CreateFile(
		p,
		0, // metadata-only query, does not hydrate
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|WinFileFlagOpenNoRecall,
		0,
	)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return false, err
	}
	fileID := (uint64(info.FileIndexHigh) << 32) | uint64(info.FileIndexLow)
	return uint64(info.VolumeSerialNumber) == expected.DeviceID && fileID == expected.FileID, nil
}

const winFileNameNormalized uint32 = 0x0

func finalPathForHandle(h windows.Handle) (string, error) {
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), winFileNameNormalized)
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			return stripWinExtendedPrefix(windows.UTF16ToString(buf[:n])), nil
		}
		buf = make([]uint16, n+1)
	}
}

func resolveWinRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	p, err := windows.UTF16PtrFromString(winLongPath(abs))
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(
		p,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		return filepath.Clean(abs), nil
	}
	defer windows.CloseHandle(h)
	final, ferr := finalPathForHandle(h)
	if ferr != nil {
		return filepath.Clean(abs), nil
	}
	return final, nil
}

func classifyWinOpenErr(err error) Status {
	var errno windows.Errno
	if errors.As(err, &errno) {
		switch errno {
		case windows.ERROR_ACCESS_DENIED, windows.ERROR_PRIVILEGE_NOT_HELD:
			return StatusPermissionDenied
		case windows.ERROR_FILE_OFFLINE, windows.ERROR_CLOUD_FILE_PROVIDER_NOT_RUNNING, windows.ERROR_CLOUD_FILE_NETWORK_UNAVAILABLE:
			return StatusContentNotLocal
		}
	}
	if errors.Is(err, os.ErrPermission) {
		return StatusPermissionDenied
	}
	return StatusError
}
