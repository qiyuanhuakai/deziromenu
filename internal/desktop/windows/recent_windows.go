package windows

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	recentOle            = windows.NewLazySystemDLL("ole32.dll")
	recentInit           = recentOle.NewProc("CoInitializeEx")
	recentUninit         = recentOle.NewProc("CoUninitialize")
	recentCreate         = recentOle.NewProc("CoCreateInstance")
	shellLinkClass       = windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	shellLinkInterface   = windows.GUID{Data1: 0x000214f9, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
	persistFileInterface = windows.GUID{Data1: 0x0000010b, Data4: [8]byte{0xc0, 0, 0, 0, 0, 0, 0, 0x46}}
)

type shellObject struct{ methods *[7]uintptr }

func (o *shellObject) release() { syscall.SyscallN(o.methods[2], uintptr(unsafe.Pointer(o))) }

// Use IPersistFile.Load and IShellLinkW.GetPath(SLGP_RAWPATH). Never invoke
// Resolve, execute a shortcut, expand its arguments or follow a remote link.
func recentTarget(path string) string {
	var link, file *shellObject
	hr, _, _ := recentCreate.Call(uintptr(unsafe.Pointer(&shellLinkClass)), 0, 1, uintptr(unsafe.Pointer(&shellLinkInterface)), uintptr(unsafe.Pointer(&link)))
	if hr != 0 || link == nil {
		return ""
	}
	defer link.release()
	hr, _, _ = syscall.SyscallN(link.methods[0], uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&persistFileInterface)), uintptr(unsafe.Pointer(&file)))
	if hr != 0 || file == nil {
		return ""
	}
	defer file.release()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return ""
	}
	hr, _, _ = syscall.SyscallN(file.methods[5], uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(name)), 0)
	if hr != 0 {
		return ""
	}
	var buf [4096]uint16
	hr, _, _ = syscall.SyscallN(link.methods[3], uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 4)
	if hr != 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

func localRecentPath(path string) bool {
	if len(path) < 3 || path[1] != ':' || path[2] != '\\' || strings.Contains(path[2:], ":") {
		return false
	}
	root, err := windows.UTF16PtrFromString(path[:3])
	return err == nil && windows.GetDriveType(root) == windows.DRIVE_FIXED
}

func (p *Port) RecentFiles(ctx context.Context, limit int) []desktop.RecentFile {
	if limit <= 0 || ctx.Err() != nil {
		return nil
	}
	if k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced`, registry.QUERY_VALUE); err == nil {
		defer k.Close()
		if enabled, _, err := k.GetIntegerValue("Start_TrackDocs"); err == nil && enabled == 0 {
			return nil
		}
	}
	dir, err := windows.KnownFolderPath(windows.FOLDERID_Recent, 0)
	if err != nil || !localRecentPath(dir) {
		return nil
	}
	return recentFilesIn(ctx, dir, limit)
}
func recentFilesIn(ctx context.Context, dir string, limit int) []desktop.RecentFile {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var links []desktop.RecentFile
	for _, entry := range entries {
		if ctx.Err() != nil {
			return nil
		}
		if !entry.Type().IsRegular() || !strings.EqualFold(filepath.Ext(entry.Name()), ".lnk") {
			continue
		}
		if st, err := entry.Info(); err == nil && st.Size() > 0 && st.Size() <= 1<<20 {
			links = append(links, desktop.RecentFile{Path: filepath.Join(dir, entry.Name()), Used: st.ModTime()})
		}
	}
	slices.SortStableFunc(links, func(a, b desktop.RecentFile) int { return b.Used.Compare(a.Used) })
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	hr, _, _ := recentInit.Call(0, 2)
	if int32(hr) < 0 {
		return nil
	}
	defer recentUninit.Call()
	var files []desktop.RecentFile
	seen := make(map[string]bool)
	for _, link := range links[:min(len(links), max(64, limit*4))] {
		if ctx.Err() != nil || len(files) >= limit {
			break
		}
		path := filepath.Clean(recentTarget(link.Path))
		if !localRecentPath(path) {
			continue
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".lnk", ".url", ".exe", ".com", ".bat", ".cmd", ".ps1", ".scr", ".appref-ms", ".msi":
			continue
		}
		key := strings.ToLower(path)
		if seen[key] {
			continue
		}
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			continue
		}
		attrs, err := windows.GetFileAttributes(name)
		if err != nil || attrs&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_OFFLINE|windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_HIDDEN) != 0 {
			continue
		}
		seen[key] = true
		files = append(files, desktop.RecentFile{Path: path, Used: link.Used})
	}
	return files
}
