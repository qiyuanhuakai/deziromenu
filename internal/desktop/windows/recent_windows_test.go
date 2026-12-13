package windows

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestReadLocalRecentShortcut(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "测试 recent.txt")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	writeRecentLink(t, filepath.Join(root, "sample.lnk"), path)
	// The runner's TEMP can use an 8.3 alias. Shell links return the long
	// directory name, so compare the actual target as well as its Unicode basename.
	list := recentFilesIn(context.Background(), root, 10)
	if len(list) != 1 || !strings.EqualFold(filepath.Base(list[0].Path), filepath.Base(path)) {
		t.Fatalf("unexpected recent list for %q: %+v", path, list)
	}
	want, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(list[0].Path)
	if err != nil || !os.SameFile(want, got) {
		t.Fatalf("shortcut returned %q, want %q (stat: %v)", list[0].Path, path, err)
	}
	if localRecentPath(`\\server\share\file.txt`) || localRecentPath(`\\?\C:\file.txt`) {
		t.Fatal("remote path accepted")
	}
}

// WScript.Shell rejects targets outside the runner's ANSI code page.
// Create the fixture with IShellLinkW.SetPath and IPersistFile.Save.
func writeRecentLink(t *testing.T, path, target string) {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	check := func(op string, hr uintptr) {
		t.Helper()
		if int32(hr) < 0 {
			t.Fatalf("%s: HRESULT %#x", op, uint32(hr))
		}
	}
	hr, _, _ := recentInit.Call(0, 2)
	check("CoInitializeEx", hr)
	defer recentUninit.Call()
	var link *struct{ methods *[21]uintptr }
	var file *shellObject
	hr, _, _ = recentCreate.Call(uintptr(unsafe.Pointer(&shellLinkClass)), 0, 1, uintptr(unsafe.Pointer(&shellLinkInterface)), uintptr(unsafe.Pointer(&link)))
	check("CoCreateInstance", hr)
	defer syscall.SyscallN(link.methods[2], uintptr(unsafe.Pointer(link)))
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		t.Fatal(err)
	}
	hr, _, _ = syscall.SyscallN(link.methods[20], uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(name)))
	check("SetPath", hr)
	hr, _, _ = syscall.SyscallN(link.methods[0], uintptr(unsafe.Pointer(link)), uintptr(unsafe.Pointer(&persistFileInterface)), uintptr(unsafe.Pointer(&file)))
	check("QueryInterface", hr)
	defer file.release()
	dst, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	hr, _, _ = syscall.SyscallN(file.methods[6], uintptr(unsafe.Pointer(file)), uintptr(unsafe.Pointer(dst)), 1)
	check("Save", hr)
}
