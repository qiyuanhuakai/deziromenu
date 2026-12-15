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

// Expand only DOS aliases. GetLongPathName does not resolve a junction or
// SUBST mapping into its destination, unlike the final handle path.
func longPath(name string) (string, error) {
	p, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	var buf [512]uint16
	b := buf[:]
	for {
		n, err := windows.GetLongPathName(p, &b[0], uint32(len(b)))
		if err != nil {
			return "", err
		}
		if n == 0 || n >= 32768 {
			return "", denied
		}
		if int(n) < len(b) {
			return windows.UTF16ToString(b[:n]), nil
		}
		b = make([]uint16, n+1)
	}
}
func canonical(f *os.File, name string, protected []string) bool {
	var buf [512]uint16
	b := buf[:]
	var final string
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &b[0], uint32(len(b)), 0)
		if err != nil || n == 0 || n >= 32768 {
			return false
		}
		if int(n) < len(b) {
			final = strings.TrimPrefix(windows.UTF16ToString(b[:n]), `\\?\`)
			break
		}
		b = make([]uint16, n+1)
	}
	if !strings.EqualFold(final, name) {
		expanded, err := longPath(name)
		if err != nil || !strings.EqualFold(final, expanded) {
			return false
		}
	}
	// Compare exclusions in the same namespace even if only the EXCLUSION
	// used a DOS alias. Keep the earlier lexical checks before opening too.
	for _, root := range protected {
		if root == "" {
			continue
		}
		if below(final, root) {
			return false
		}
		expanded, err := longPath(root)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return false
		}
		if below(final, expanded) {
			return false
		}
	}
	return true
}
