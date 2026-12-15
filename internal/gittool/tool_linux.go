package gittool

import (
	"errors"
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
)

func nativeImage(f *os.File, st os.FileInfo) bool {
	var b [4]byte
	_, err := f.ReadAt(b[:], 0)
	if err != nil || string(b[:]) != "\x7fELF" || st.Mode().Perm()&0111 == 0 {
		return false
	}
	_, err = unix.Fgetxattr(int(f.Fd()), "security.capability", nil)
	return errors.Is(err, unix.ENODATA) || errors.Is(err, unix.EOPNOTSUPP)
}
func pin(cmd *exec.Cmd, f *os.File) bool {
	cmd.ExtraFiles = []*os.File{f}
	cmd.Path = "/proc/self/fd/3"
	return true
}

func lockImage(f *os.File, _ string) (*os.File, error) { return f, nil }
