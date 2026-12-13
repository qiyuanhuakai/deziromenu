package platform

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// PersonalFolder returns a local, fixed-drive known folder without creating
// it. The shell may redirect these folders away from the profile (OneDrive,
// another volume). A redirected share must not be touched on panel open.
func PersonalFolder(label string) string {
	var id *windows.KNOWNFOLDERID
	switch label {
	case "Documents":
		id = windows.FOLDERID_Documents
	case "Desktop":
		id = windows.FOLDERID_Desktop
	case "Downloads":
		id = windows.FOLDERID_Downloads
	case "Pictures":
		id = windows.FOLDERID_Pictures
	case "Music":
		id = windows.FOLDERID_Music
	case "Videos":
		id = windows.FOLDERID_Videos
	default:
		return ""
	}
	home, _ := os.UserHomeDir()
	dir, err := windows.KnownFolderPath(id, windows.KF_FLAG_DONT_VERIFY)
	if err != nil && home != "" {
		dir = filepath.Join(home, label)
	}
	dir = filepath.Clean(dir)
	volume := filepath.VolumeName(dir)
	if len(volume) != 2 || volume[1] != ':' || !filepath.IsAbs(dir) || IsDriveRoot(dir) || strings.EqualFold(dir, home) {
		return ""
	}
	root, err := windows.UTF16PtrFromString(volume + "\\")
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return ""
	}
	return dir
}
