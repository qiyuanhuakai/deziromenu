//go:build windows

package platform

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	winFindExInfoStandard    = 0
	winFindExInfoBasic       = 1
	winFindExSearchNameMatch = 0
	winFindFirstExLargeFetch = 2

	winThreadPriorityNormal      = 0
	winThreadPriorityBelowNormal = -1
)

var (
	procFindFirstFileExW  = modKernel32.NewProc("FindFirstFileExW")
	procSetThreadPriority = modKernel32.NewProc("SetThreadPriority")
)

// WalkDirectory enumerates opts.Root using batched Win32 FindFirstFileExW (FindExInfoBasic +
// FIND_FIRST_EX_LARGE_FETCH), obtaining attributes, sizes, and timestamps with ZERO per-file
// CreateFileW/GetFileInformationByHandle syscalls and cooperative background CPU pacing.
func WalkDirectory(ctx context.Context, opts WalkOptions, fn func(ent WalkEntry, err error) error) error {
	if opts.LowPriority {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		curThread := windows.CurrentThread()
		belowNormal := int32(winThreadPriorityBelowNormal)
		_, _, _ = procSetThreadPriority.Call(uintptr(curThread), uintptr(belowNormal))
		defer func() {
			_, _, _ = procSetThreadPriority.Call(uintptr(curThread), uintptr(winThreadPriorityNormal))
		}()
	}

	root := filepath.Clean(opts.Root)
	rootStat, rerr := StatFile(root)
	if rerr != nil {
		return fn(WalkEntry{Path: root, ParentPath: filepath.Dir(root), Name: filepath.Base(root), IsDir: true}, rerr)
	}
	rootDev := opts.RootDeviceID
	if rootDev == 0 {
		rootDev = rootStat.DeviceID
	}

	rootEntry := WalkEntry{
		Path:               root,
		ParentPath:         filepath.Dir(root),
		Name:               filepath.Base(root),
		SizeBytes:          rootStat.SizeBytes,
		SizeKnown:          rootStat.SizeKnown,
		ModTimeUnixNano:    rootStat.ModTimeUnixNano,
		ChangeTimeUnixNano: rootStat.ChangeTimeUnixNano,
		IsDir:              rootStat.IsDir && !rootStat.IsSymlink,
		IsSymlink:          rootStat.IsSymlink,
		IsOffline:          rootStat.IsOffline,
		DeviceID:           rootDev,
		ObjectID:           rootStat.ObjectID,
		IdentityStable:     rootStat.IdentityStable,
	}
	if err := fn(rootEntry, nil); err != nil {
		if err == ErrSkipDir {
			return nil
		}
		return err
	}
	if !rootStat.IsDir || rootStat.IsSymlink {
		return nil
	}

	warmup := opts.YieldWarmup
	if warmup <= 0 {
		warmup = 2048
	}
	yieldEvery := opts.YieldEvery
	yieldSleep := opts.YieldSleep

	var paceTimer *time.Timer
	defer func() {
		if paceTimer != nil {
			paceTimer.Stop()
		}
	}()

	visited := 1
	stack := make([]string, 1, 64)
	stack[0] = root
	var fd windows.Win32finddata
	var subdirs []string

	for len(stack) > 0 {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		h, ferr := findFirstBatched(dir, &fd)
		if ferr != nil {
			if ferr == windows.ERROR_FILE_NOT_FOUND || ferr == windows.ERROR_NO_MORE_FILES {
				continue
			}
			// Report inaccessible subdirectory without aborting the entire drive walk.
			if cbErr := fn(WalkEntry{Path: dir, ParentPath: filepath.Dir(dir), Name: filepath.Base(dir), IsDir: true}, ferr); cbErr != nil && cbErr != ErrSkipDir {
				return cbErr
			}
			continue
		}

		subdirs = subdirs[:0]
		for {
			if ctx != nil && visited&255 == 0 && ctx.Err() != nil {
				_ = windows.FindClose(h)
				return ctx.Err()
			}

			name := windows.UTF16ToString(fd.FileName[:])
			if name != "." && name != ".." && name != "" {
				childPath := joinWinPath(dir, name)
				attrs := fd.FileAttributes
				isDir := attrs&windows.FILE_ATTRIBUTE_DIRECTORY != 0
				isSymlink := attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
				isOffline := attrs&(winAttrOffline|winAttrRecallOnOpen|winAttrRecallOnDataAccess) != 0
				sizeBytes := (int64(fd.FileSizeHigh) << 32) | int64(fd.FileSizeLow)
				modNano := fd.LastWriteTime.Nanoseconds()

				ent := WalkEntry{
					Path:               childPath,
					ParentPath:         dir,
					Name:               name,
					SizeBytes:          sizeBytes,
					SizeKnown:          !isDir || isSymlink,
					ModTimeUnixNano:    modNano,
					ChangeTimeUnixNano: modNano,
					IsDir:              isDir && !isSymlink,
					IsSymlink:          isSymlink,
					IsOffline:          isOffline,
					DeviceID:           rootDev,
				}
				cbErr := fn(ent, nil)
				if cbErr == ErrSkipDir {
					// Skip descending into this directory (do not push onto subdirs).
				} else if cbErr != nil {
					_ = windows.FindClose(h)
					return cbErr
				} else if isDir && !isSymlink {
					subdirs = append(subdirs, childPath)
				}

				visited++
				if yieldEvery > 0 && yieldSleep > 0 && visited > warmup && visited%yieldEvery == 0 {
					if paceTimer == nil {
						paceTimer = time.NewTimer(yieldSleep)
					} else {
						paceTimer.Reset(yieldSleep)
					}
					if ctx != nil {
						select {
						case <-ctx.Done():
							_ = windows.FindClose(h)
							return ctx.Err()
						case <-paceTimer.C:
						}
					} else {
						<-paceTimer.C
					}
				}
			}

			if nerr := windows.FindNextFile(h, &fd); nerr != nil {
				break
			}
		}
		_ = windows.FindClose(h)

		// Push in reverse so depth-first traversal visits subdirs in enumeration order.
		for i := len(subdirs) - 1; i >= 0; i-- {
			stack = append(stack, subdirs[i])
		}
	}
	return nil
}

func findFirstBatched(dir string, fd *windows.Win32finddata) (windows.Handle, error) {
	pattern := joinWinPath(dir, "*")
	if len(pattern) >= 240 && !strings.HasPrefix(pattern, `\\?\`) {
		if strings.HasPrefix(pattern, `\\`) {
			pattern = `\\?\UNC\` + strings.TrimPrefix(pattern, `\\`)
		} else {
			pattern = `\\?\` + pattern
		}
	}
	p16, err := windows.UTF16PtrFromString(pattern)
	if err != nil {
		return windows.InvalidHandle, err
	}
	r1, _, e1 := procFindFirstFileExW.Call(
		uintptr(unsafe.Pointer(p16)),
		winFindExInfoBasic,
		uintptr(unsafe.Pointer(fd)),
		winFindExSearchNameMatch,
		0,
		winFindFirstExLargeFetch,
	)
	h := windows.Handle(r1)
	if h != windows.InvalidHandle {
		return h, nil
	}
	// Fallback for legacy/network filesystem drivers that reject FindExInfoBasic or LARGE_FETCH.
	if e1 == syscall.Errno(windows.ERROR_INVALID_PARAMETER) || e1 == syscall.Errno(windows.ERROR_NOT_SUPPORTED) {
		r2, _, e2 := procFindFirstFileExW.Call(
			uintptr(unsafe.Pointer(p16)),
			winFindExInfoStandard,
			uintptr(unsafe.Pointer(fd)),
			winFindExSearchNameMatch,
			0,
			0,
		)
		h2 := windows.Handle(r2)
		if h2 != windows.InvalidHandle {
			return h2, nil
		}
		return windows.InvalidHandle, e2
	}
	return windows.InvalidHandle, e1
}

func joinWinPath(dir, name string) string {
	if strings.HasSuffix(dir, `\`) || strings.HasSuffix(dir, `/`) {
		return dir + name
	}
	return dir + `\` + name
}
