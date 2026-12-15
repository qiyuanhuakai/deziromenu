//go:build windows

package windows

import (
	"os"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Use real hidden windows on the test thread's own input queue. Never
// show a window, simulate typing, or transfer focus to another process.
func TestReleaseHiddenFocus(t *testing.T) {
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" && os.Getenv("DEZIROMENU_DESKTOP_TEST") != "1" {
		t.Skip("requires an isolated desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	focus := func() uintptr {
		h, _, _ := procGetFocus.Call()
		return h
	}
	if focus() != 0 {
		t.Skip("test thread already has keyboard focus")
	}
	create := user32.NewProc("CreateWindowExW")
	destroy := user32.NewProc("DestroyWindow")
	newWindow := func(parent uintptr) uintptr {
		t.Helper()
		var style uintptr
		if parent != 0 {
			style = 0x40000000 // WS_CHILD
		}
		class, err := windows.UTF16PtrFromString("STATIC")
		if err != nil {
			t.Fatal(err)
		}
		h, _, err := create.Call(0, uintptr(unsafe.Pointer(class)), 0, style, 0, 0, 10, 10, parent, 0, 0, 0)
		if h == 0 {
			t.Fatal(err)
		}
		return h
	}
	panel := newWindow(0)
	defer destroy.Call(panel)
	other := newWindow(0)
	defer destroy.Call(other)
	child := newWindow(panel)
	defer destroy.Call(child)
	p := &Port{}
	for _, target := range []uintptr{panel, child, other} {
		procSetFocus.Call(target)
		if focus() != target {
			t.Fatal("could not focus the test control")
		}
		p.ReleaseHiddenFocus(0)
		if focus() != target {
			t.Fatal("missing handle cleared keyboard focus")
		}
		p.ReleaseHiddenFocus(panel)
		if target == other {
			if focus() != other {
				t.Fatal("changed another window's focus")
			}
		} else if focus() != 0 {
			t.Fatal("left focus on the hidden launcher")
		}
	}
}
