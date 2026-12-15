package capfs

import (
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"golang.org/x/sys/unix"
	"os"
	"strconv"
)

const readFlags = os.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK

func stat(f *os.File) (unix.Stat_t, error) {
	var b unix.Stat_t
	err := unix.Fstat(int(f.Fd()), &b)
	return b, err
}
func singleLink(f *os.File) bool { b, e := stat(f); return e == nil && b.Nlink == 1 }
func sameObject(f *os.File, id platform.FileIdentity) bool {
	b, e := stat(f)
	return e == nil && b.Ino == id.ObjectID && uint64(b.Dev) == id.DeviceID
}

func canonical(f *os.File, name string, _ []string) bool {
	path, err := os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(f.Fd()), 10))
	return err == nil && path == name
}
