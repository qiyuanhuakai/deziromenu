package gittool

import (
	"golang.org/x/sys/windows"
	"os"
	"os/exec"
)

func nativeImage(f *os.File, _ os.FileInfo) bool {
	var b [2]byte
	_, err := f.ReadAt(b[:], 0)
	return err == nil && string(b[:]) == "MZ"
}

func pin(cmd *exec.Cmd, f *os.File) bool {
	before, e := f.Stat()
	after, e2 := os.Lstat(cmd.Path)
	if e != nil || e2 != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		return false
	}
	cmd.Env = append(cmd.Env, "SystemRoot="+os.Getenv("SystemRoot"))
	cmd.SysProcAttr = &windows.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return true
}

// Deny concurrent replacement and in-place writes from hashing through
// process creation. The capfs handle still pins the identity while opening.
func lockImage(f *os.File, name string) (*os.File, error) {
	defer f.Close()
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	lock := os.NewFile(uintptr(h), name)
	a, e1 := f.Stat()
	b, e2 := lock.Stat()
	if e1 != nil || e2 != nil || !b.Mode().IsRegular() || !os.SameFile(a, b) {
		lock.Close()
		return nil, ErrUnavailable
	}
	return lock, nil
}
