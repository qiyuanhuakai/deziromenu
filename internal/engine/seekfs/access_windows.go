package seekfs

import (
	"path/filepath"

	"golang.org/x/sys/windows"
)

// A volume index may know names from directories that this user cannot
// enumerate. Check the directory with the bridge's non-elevated token.
// Share decisions only within a single query, never across ACL changes.
type directoryAccess map[string]bool

func (a directoryAccess) visible(path string) bool {
	parent := filepath.Dir(path)
	if ok, seen := a[parent]; seen {
		return ok
	}
	a[parent] = false
	name, err := windows.UTF16PtrFromString(parent)
	if err != nil {
		return false
	}
	h, err := windows.CreateFile(name, windows.FILE_LIST_DIRECTORY,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_NO_RECALL, 0)
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(h)
	a[parent] = true
	return true
}
