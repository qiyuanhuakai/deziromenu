//go:build windows

package windows

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The Start Menu handles traditional installers (including WSL shortcuts).
// Packaged applications can appear in AppsFolder without creating a .lnk.
const appPackagesKey = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`

func (p *Port) WatchAppChanges(ctx context.Context, changed func()) {
	packages := ""
	if p.opts.UseMyGoRuntime {
		packages = appPackagesKey
	}
	watchApps(ctx, startMenuDirs(), packages, changed)
}

// Use one blocking wait, no polling, per-file buffers or COM work while idle.
func watchApps(ctx context.Context, roots []string, packages string, changed func()) {
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return
	}
	handles := []windows.Handle{stop}
	var key registry.Key
	var pkgEvent windows.Handle
	armPackages := func() error {
		return windows.RegNotifyChangeKeyValue(windows.Handle(key), false,
			windows.REG_NOTIFY_CHANGE_NAME|windows.REG_NOTIFY_THREAD_AGNOSTIC, pkgEvent, true)
	}
	if packages != "" {
		key, err = registry.OpenKey(registry.CURRENT_USER, packages, registry.NOTIFY)
		if err == nil {
			pkgEvent, err = windows.CreateEvent(nil, 0, 0, nil)
			if err == nil && armPackages() == nil {
				handles = append(handles, pkgEvent)
			}
		}
	}

	// A recursive watch follows its handle if an installer renames Programs.
	// Also observe only directory names in Start Menu (or the nearest existing
	// parent). Never recursively watch a whole profile or ProgramData.
	type directory struct {
		root    string
		subtree bool
	}
	dirs := make(map[windows.Handle]directory)
	add := func(root string) bool {
		parent := filepath.Dir(root)
		var missing []string
		for dir := parent; filepath.Dir(dir) != dir; dir = filepath.Dir(dir) {
			h, err := windows.FindFirstChangeNotification(dir, false, windows.FILE_NOTIFY_CHANGE_DIR_NAME)
			if err != nil {
				if !os.IsNotExist(err) {
					break
				}
				missing = append(missing, dir)
				continue
			}
			// An installer may create several levels before the parent is
			// armed. Retry each component with its parent already subscribed.
			for i := len(missing) - 1; i >= 0; i-- {
				child, err := windows.FindFirstChangeNotification(missing[i], false, windows.FILE_NOTIFY_CHANGE_DIR_NAME)
				if err != nil {
					break
				}
				_ = windows.FindCloseChangeNotification(h)
				h = child
			}
			dirs[h] = directory{root, false}
			handles = append(handles, h)
			break
		}
		const mask = windows.FILE_NOTIFY_CHANGE_DIR_NAME | windows.FILE_NOTIFY_CHANGE_FILE_NAME | windows.FILE_NOTIFY_CHANGE_LAST_WRITE
		h, err := windows.FindFirstChangeNotification(root, true, mask)
		if err != nil {
			return false
		}
		dirs[h] = directory{root, true}
		handles = append(handles, h)
		return true
	}
	rearm := func(root string) bool {
		wasPresent := false
		handles = slices.DeleteFunc(handles, func(h windows.Handle) bool {
			d, ok := dirs[h]
			if !ok || d.root != root {
				return false
			}
			wasPresent = wasPresent || d.subtree
			_ = windows.FindCloseChangeNotification(h)
			delete(dirs, h)
			return true
		})
		present := add(root)
		return present || wasPresent
	}
	for _, root := range roots {
		add(root)
	}

	go func() {
		signaled := make(chan struct{})
		cancel := context.AfterFunc(ctx, func() {
			_ = windows.SetEvent(stop)
			close(signaled)
		})
		defer func() {
			if !cancel() {
				<-signaled
			}
			for h := range dirs {
				_ = windows.FindCloseChangeNotification(h)
			}
			if key != 0 {
				_ = key.Close()
			}
			if pkgEvent != 0 {
				_ = windows.CloseHandle(pkgEvent)
			}
			_ = windows.CloseHandle(stop)
		}()
		for len(handles) > 1 && ctx.Err() == nil {
			n, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
			if err != nil || n == windows.WAIT_OBJECT_0 || int(n) >= len(handles) {
				return
			}
			h := handles[n]
			if h == pkgEvent {
				if armPackages() != nil {
					handles = append(handles[:n], handles[n+1:]...)
				}
				changed()
				continue
			}
			d := dirs[h]
			if (d.subtree && windows.FindNextChangeNotification(h) == nil) || rearm(d.root) {
				changed()
			}
		}
	}()
}
