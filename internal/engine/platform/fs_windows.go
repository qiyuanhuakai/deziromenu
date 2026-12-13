//go:build windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const (
	winAttrOffline            = 0x00001000 // FILE_ATTRIBUTE_OFFLINE
	winAttrRecallOnOpen       = 0x00040000 // FILE_ATTRIBUTE_RECALL_ON_OPEN
	winAttrRecallOnDataAccess = 0x00400000 // FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS
)

var (
	modPsapi                  = windows.NewLazySystemDLL("psapi.dll")
	procGetProcessMemoryInfo  = modPsapi.NewProc("GetProcessMemoryInfo")
	modKernel32               = windows.NewLazySystemDLL("kernel32.dll")
	procGetProcessHandleCount = modKernel32.NewProc("GetProcessHandleCount")
)

type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

// StatFile inspects path without following symlinks/junctions and returns Windows NTFS object identity & flags.
func StatFile(path string) (FileIdentity, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return FileIdentity{}, err
	}

	id := FileIdentity{
		SizeBytes:       info.Size(),
		SizeKnown:       !info.IsDir(),
		ModTimeUnixNano: info.ModTime().UnixNano(),
		IsDir:           info.IsDir(),
		IsSymlink:       info.Mode()&os.ModeSymlink != 0,
		Mode:            info.Mode(),
	}

	if sys, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
		attrs := sys.FileAttributes
		if attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			id.IsSymlink = true
		}
		if attrs&(winAttrOffline|winAttrRecallOnOpen|winAttrRecallOnDataAccess) != 0 {
			id.IsOffline = true
		}
		id.ChangeTimeUnixNano = sys.LastWriteTime.Nanoseconds()
	}

	// Open handle with FILE_FLAG_BACKUP_SEMANTICS | FILE_FLAG_OPEN_REPARSE_POINT and 0 access
	// (metadata-only query; works for directories, files, and placeholders without hydrating cloud files).
	p16, err := windows.UTF16PtrFromString(path)
	if err == nil {
		h, herr := windows.CreateFile(
			p16,
			0,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
			0,
		)
		if herr == nil {
			defer windows.CloseHandle(h)
			var bhfi windows.ByHandleFileInformation
			if gerr := windows.GetFileInformationByHandle(h, &bhfi); gerr == nil {
				id.DeviceID = uint64(bhfi.VolumeSerialNumber)
				id.VolumeID = fmt.Sprintf("winvol:%08x", bhfi.VolumeSerialNumber)
				id.ObjectID = (uint64(bhfi.FileIndexHigh) << 32) | uint64(bhfi.FileIndexLow)
				id.IdentityStable = id.ObjectID != 0
				if bhfi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
					id.IsSymlink = true
				}
				if bhfi.FileAttributes&(winAttrOffline|winAttrRecallOnOpen|winAttrRecallOnDataAccess) != 0 {
					id.IsOffline = true
				}
				if !id.IsDir {
					id.SizeBytes = (int64(bhfi.FileSizeHigh) << 32) | int64(bhfi.FileSizeLow)
					id.SizeKnown = true
				}
				id.ModTimeUnixNano = bhfi.LastWriteTime.Nanoseconds()
				// Try FileBasicInfo for accurate ChangeTime (catches preserved-mtime attribute/data mutations).
				var basicInfo struct {
					CreationTime   int64
					LastAccessTime int64
					LastWriteTime  int64
					ChangeTime     int64
					FileAttributes uint32
					_              uint32
				}
				if berr := windows.GetFileInformationByHandleEx(
					h,
					windows.FileBasicInfo,
					(*byte)(unsafe.Pointer(&basicInfo)),
					uint32(unsafe.Sizeof(basicInfo)),
				); berr == nil && basicInfo.ChangeTime > 0 {
					ft := windows.Filetime{
						LowDateTime:  uint32(basicInfo.ChangeTime),
						HighDateTime: uint32(basicInfo.ChangeTime >> 32),
					}
					id.ChangeTimeUnixNano = ft.Nanoseconds()
				}
			}
		}
	}

	return id, nil
}

// ProbeFilesystem inspects the volume hosting root.
func ProbeFilesystem(root string) (model.FilesystemIdentity, error) {
	abs := NormalizeRootPath(root)
	fsID := model.FilesystemIdentity{
		CaseSensitive: false,
	}

	if strings.HasPrefix(abs, `\\`) && !strings.HasPrefix(abs, `\\?\`) {
		fsID.Network = true
	}

	volName := filepath.VolumeName(abs)
	if volName != "" {
		rootPath := volName + `\`
		fsID.MountPoint = rootPath
		if r16, err := windows.UTF16PtrFromString(rootPath); err == nil {
			dt := windows.GetDriveType(r16)
			switch dt {
			case windows.DRIVE_REMOVABLE:
				fsID.Removable = true
			case windows.DRIVE_REMOTE:
				fsID.Network = true
			}

			var volBuf [windows.MAX_PATH + 1]uint16
			var fsBuf [windows.MAX_PATH + 1]uint16
			var serial, maxComp, flags uint32
			if err := windows.GetVolumeInformation(
				r16,
				&volBuf[0], uint32(len(volBuf)),
				&serial, &maxComp, &flags,
				&fsBuf[0], uint32(len(fsBuf)),
			); err == nil {
				fsID.VolumeID = fmt.Sprintf("winvol:%08x", serial)
				fsID.FSType = windows.UTF16ToString(fsBuf[:])
			}
		}
	}

	// Check Windows per-directory case-sensitivity flag (WSL / fsutil file setCaseSensitiveInfo)
	// via FileCaseSensitiveInfo (info class 23) if supported by OS & volume.
	if p16, err := windows.UTF16PtrFromString(abs); err == nil {
		h, herr := windows.CreateFile(
			p16,
			0,
			windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
			nil,
			windows.OPEN_EXISTING,
			windows.FILE_FLAG_BACKUP_SEMANTICS,
			0,
		)
		if herr == nil {
			defer windows.CloseHandle(h)
			var csInfo uint32
			const fileCaseSensitiveInfoClass = 23
			if err := windows.GetFileInformationByHandleEx(
				h,
				fileCaseSensitiveInfoClass,
				(*byte)(unsafe.Pointer(&csInfo)),
				uint32(unsafe.Sizeof(csInfo)),
			); err == nil && (csInfo&1) != 0 {
				fsID.CaseSensitive = true
			}
		}
	}

	return fsID, nil
}

// IsVirtualOrExcludedMount reports whether path is a system pseudo-filesystem that must never be indexed.
func IsVirtualOrExcludedMount(path string) bool {
	return false
}

// SameFilesystem reports whether two DeviceIDs belong to the same filesystem mount.
func SameFilesystem(rootDev, entryDev uint64) bool {
	if rootDev == 0 || entryDev == 0 {
		return true
	}
	return rootDev == entryDev
}

// CheckDiskSpace returns free and total bytes available to the current user on the volume containing dir.
func CheckDiskSpace(dir string) (freeBytes uint64, totalBytes uint64, err error) {
	p16, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0, 0, err
	}
	var freeAvail, total, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p16, &freeAvail, &total, &totalFree); err != nil {
		return 0, 0, err
	}
	return freeAvail, total, nil
}

// ProcessMemoryStats queries Win32 GetProcessMemoryInfo and GetProcessHandleCount for real PrivateBytes/WorkingSet.
func ProcessMemoryStats() ProcessStats {
	return processMemoryStats(windows.CurrentProcess())
}

// ServiceUsage takes one sample without opening the process for VM reads.
// Ignore stale PIDs after an exit or restart.
func ServiceUsage(pid int, exe, role string) (model.ProcessUsage, bool) {
	if pid <= 0 {
		return model.ProcessUsage{}, false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return model.ProcessUsage{}, false
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 32768)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(h, 0, &buf[0], &n) != nil {
		return model.ProcessUsage{}, false
	}
	actual := filepath.Base(windows.UTF16ToString(buf[:n]))
	if !strings.EqualFold(actual, exe) && !strings.EqualFold(actual, exe+".previous") {
		return model.ProcessUsage{}, false
	}
	st := processMemoryStats(h)
	return st.Usage(role, pid), st.PrivateBytes != 0 || st.WorkingSetBytes != 0
}

func processMemoryStats(h windows.Handle) ProcessStats {
	var stats ProcessStats
	var started, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &started, &exited, &kernel, &user) == nil {
		ticks := func(t windows.Filetime) uint64 { return uint64(t.HighDateTime)<<32 | uint64(t.LowDateTime) }
		stats.CPUTimeMS = (ticks(kernel) + ticks(user)) / 10000
	}
	var pmc processMemoryCountersEx
	pmc.CB = uint32(unsafe.Sizeof(pmc))
	if r1, _, _ := procGetProcessMemoryInfo.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&pmc)),
		uintptr(pmc.CB),
	); r1 != 0 {
		stats.PrivateBytes = uint64(pmc.PrivateUsage)
		stats.WorkingSetBytes = uint64(pmc.WorkingSetSize)
	}
	var handles uint32
	if r1, _, _ := procGetProcessHandleCount.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&handles)),
	); r1 != 0 {
		stats.OpenHandles = int(handles)
	}
	return stats
}

// WatcherBackendName returns the platform watcher backend identifier.
func WatcherBackendName() string {
	return "ReadDirectoryChangesW"
}
