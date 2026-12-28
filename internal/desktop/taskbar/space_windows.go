package taskbar

import (
	"image"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var createInstance = windows.NewLazySystemDLL("ole32.dll").NewProc("CoCreateInstance")

type automationObject struct{ vtbl *[76]uintptr }

//go:uintptrescapes
func (a *automationObject) call(method int, args ...uintptr) bool {
	hr, _, _ := syscall.SyscallN(a.vtbl[method], append([]uintptr{uintptr(unsafe.Pointer(a))}, args...)...)
	runtime.KeepAlive(a)
	return int32(hr) >= 0
}
func (a *automationObject) release() { a.call(2) }

// Query only the control type and screen bounds in this taskbar.
// A batched UI Automation cache request keeps this to one enumeration,
// performed off the GUI thread, on layout changes only. Unknown layouts
// fall back to Windows' own taskbar button.
func occupied(shell, awareness uintptr) []image.Rectangle {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// A Go worker may have a different DPI context than the window thread.
	// Keep both the UIA provider and GetWindowRect in the same coordinates.
	if awareness != 0 {
		dpi := user.NewProc("SetThreadDpiAwarenessContext")
		old, _, _ := dpi.Call(awareness)
		if old != 0 {
			defer dpi.Call(old)
		}
	}
	if err := windows.CoInitializeEx(0, windows.COINIT_MULTITHREADED); err != nil {
		return nil
	}
	defer windows.CoUninitialize()
	class, _ := windows.GUIDFromString("{FF48DBA4-60EF-4201-AA87-54103EEF594E}")
	iid, _ := windows.GUIDFromString("{30CBE57D-D9D0-452A-AB13-7AC5AC4825EE}")
	var u, root, cache, all, controls *automationObject
	hr, _, _ := createInstance.Call(uintptr(unsafe.Pointer(&class)), 0, 1, uintptr(unsafe.Pointer(&iid)), uintptr(unsafe.Pointer(&u)))
	if int32(hr) < 0 || u == nil {
		return nil
	}
	defer u.release()
	if !u.call(6, shell, uintptr(unsafe.Pointer(&root))) || root == nil {
		return nil
	} // ElementFromHandle
	defer root.release()
	if !u.call(20, uintptr(unsafe.Pointer(&cache))) || cache == nil {
		return nil
	} // CreateCacheRequest
	defer cache.release()
	// AutomationElementMode_None: we only read the three cached properties.
	// Do not marshal a live automation provider for each taskbar descendant.
	// Older providers may fall back to the default full-element mode.
	cache.call(11, 0)
	for _, property := range []uintptr{30001, 30003, 30022} { // BoundingRectangle, ControlType, IsOffscreen
		if !cache.call(3, property) {
			return nil
		}
	}
	if !u.call(21, uintptr(unsafe.Pointer(&all))) || all == nil {
		return nil
	} // CreateTrueCondition
	defer all.release()
	const descendants = 4
	if !root.call(8, descendants, uintptr(unsafe.Pointer(all)), uintptr(unsafe.Pointer(cache)), uintptr(unsafe.Pointer(&controls))) || controls == nil {
		return nil
	} // FindAllBuildCache
	defer controls.release()
	var n int32
	if !controls.call(3, uintptr(unsafe.Pointer(&n))) || n > 1024 {
		return nil
	}
	var ranges []image.Rectangle
	for i := int32(0); i < n; i++ {
		var child *automationObject
		if !controls.call(4, uintptr(i), uintptr(unsafe.Pointer(&child))) || child == nil {
			continue
		}
		r, ok := child.controlBounds()
		child.release()
		if ok {
			ranges = append(ranges, r)
		}
	}
	return ranges
}

func (a *automationObject) controlBounds() (image.Rectangle, bool) {
	var kind, offscreen int32
	var r windows.Rect
	if !a.call(53, uintptr(unsafe.Pointer(&kind))) || !a.call(70, uintptr(unsafe.Pointer(&offscreen))) || offscreen != 0 {
		return image.Rectangle{}, false
	}
	// Skip frames, panes, toolbar and list containers. Reserve buttons,
	// edits, links, checkboxes and list items (including Start and the tray).
	switch kind {
	case 50000, 50002, 50003, 50004, 50005, 50007, 50011, 50013, 50019:
	default:
		return image.Rectangle{}, false
	}
	if !a.call(75, uintptr(unsafe.Pointer(&r))) || r.Right <= r.Left || r.Bottom <= r.Top {
		return image.Rectangle{}, false
	}
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom)), true
}
