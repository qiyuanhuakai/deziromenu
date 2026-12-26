package capfs

import (
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

func renameExclusive(dir *os.File, r Proposal) error {
	defer runtime.KeepAlive(dir)
	fd := int(dir.Fd())
	name := filepath.Base(r.Path)
	var current unix.Stat_t
	if err := unix.Fstatat(fd, name, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return err
	}
	id := r.Expected
	if current.Mode&unix.S_IFMT != unix.S_IFREG || current.Nlink != 1 || uint64(current.Dev) != id.DeviceID ||
		current.Ino != id.ObjectID || current.Size != id.SizeBytes || current.Mtim.Nano() != id.ModTimeUnixNano || current.Ctim.Nano() != id.ChangeTimeUnixNano {
		return denied
	}
	// Keep both names relative to the same verified directory descriptor.
	// On unsupported filesystems fail safely instead of falling back to rename.
	return unix.Renameat2(fd, name, fd, r.Name, unix.RENAME_NOREPLACE)
}
