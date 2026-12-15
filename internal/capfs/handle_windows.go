package capfs

import (
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"golang.org/x/sys/windows"
	"os"
	"strings"
)

const readFlags = os.O_RDONLY

func stat(f *os.File) (windows.ByHandleFileInformation, error) {
	var b windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &b)
	return b, err
}
func singleLink(f *os.File) bool { b, e := stat(f); return e == nil && b.NumberOfLinks == 1 }
func sameObject(f *os.File, id platform.FileIdentity) bool {
	b, e := stat(f)
	return e == nil && uint64(b.VolumeSerialNumber) == id.DeviceID && uint64(b.FileIndexHigh)<<32|uint64(b.FileIndexLow) == id.ObjectID
}

// Resolve short aliases, SUBST drives and junctions through the open handle.
// A different final path could bypass an excluded directory by another name.
func canonical(f *os.File, name string) bool {
	var buf [512]uint16
	b := buf[:]
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &b[0], uint32(len(b)), 0)
		if err != nil || n == 0 || n >= 32768 {
			return false
		}
		if int(n) < len(b) {
			return strings.EqualFold(strings.TrimPrefix(windows.UTF16ToString(b[:n]), `\\?\`), name)
		}
		b = make([]uint16, n+1)
	}
}
