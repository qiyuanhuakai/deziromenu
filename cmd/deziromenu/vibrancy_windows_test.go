//go:build windows

package main

import (
	"runtime"
	"testing"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/windows"
)

func TestCoveComposition(t *testing.T) {
	frame, policy := coveComposition()
	if frame != (dwmMargins{}) || policy != (wcaAccentPolicy{AccentState: accentEnableAcrylicBlurBehind, GradientColor: 1 << 24}) {
		t.Fatalf("expected blur without tint or extended frame: margins=%+v policy=%+v", frame, policy)
	}
}

// Use a hidden, process-owned window to check the actual transition. No
// focus, user desktop capture or change to system transparency preferences.
func TestCoveToLiquidGlassDisablesNativeBlur(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if procSetWindowCompositionAttrib.Find() != nil {
		t.Skip("WCA unavailable")
	}
	h, _, err := user32DLL.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("STATIC"))), 0, 0x80000000, 0, 0, 120, 120, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal(err)
	}
	defer user32DLL.NewProc("DestroyWindow").Call(h)
	var clip backdropClip
	get := dwmapiDLL.NewProc("DwmGetWindowAttribute")
	for _, square := range []bool{false, true} {
		if !clip.apply(h, model.MaterialCove, true, square) {
			t.Fatalf("Windows rejected Cove blur, square=%t", square)
		}
		// Simulate restoring a window that previously had a system backdrop.
		// Older versions of Windows don't support this DWM attribute.
		const transientWindow = 3
		kind := int32(transientWindow)
		set, _, _ := procDwmSetWindowAttribute.Call(h, dwmwaSystemBackdropType, uintptr(unsafe.Pointer(&kind)), unsafe.Sizeof(kind))
		// Even a stale enable from the previous material cannot keep blur.
		if clip.apply(h, model.MaterialLiquidGlass, true, square) || clip.active() {
			t.Fatal("liquid glass retained Cove's native effect")
		}
		if set == 0 {
			hr, _, _ := get.Call(h, dwmwaSystemBackdropType, uintptr(unsafe.Pointer(&kind)), unsafe.Sizeof(kind))
			if hr != 0 || kind != dwmsbtNone {
				t.Fatalf("expected DWMSBT_NONE after leaving Cove, got type %d (HRESULT %#x)", kind, hr)
			}
		}
		if !clearSystemBlur(h) {
			t.Fatal("Windows rejected the accent reset on restore")
		}
	}
}

// Exercise a real GDI region on a private, hidden HWND, including change
// of size, repeat notifications and leaving the rounded material.
func TestCoveBlurFollowsClient(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if procSetWindowCompositionAttrib.Find() != nil {
		t.Skip("WCA unavailable")
	}
	h, _, err := user32DLL.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("STATIC"))), 0, 0x80000000, 0, 0, 144, 100, 0, 0, 0, 0)
	if h == 0 {
		t.Fatal(err)
	}
	defer user32DLL.NewProc("DestroyWindow").Call(h)
	var clip backdropClip
	if !clip.enable(h, 16) || !clip.active() {
		t.Fatal("rounded blur rejected")
	}
	rgn, _, _ := procCreateRectRgn.Call(0, 0, 0, 0)
	if rgn == 0 {
		t.Fatal("CreateRectRgn")
	}
	defer procDeleteObject.Call(rgn)
	read := user32DLL.NewProc("GetWindowRgn")
	contains := func(x, y int32) bool {
		v, _, _ := gdi32DLL.NewProc("PtInRegion").Call(rgn, uintptr(x), uintptr(y))
		return v != 0
	}
	for _, width := range []int32{144, 300, 126, 126} {
		if ok, _, _ := user32DLL.NewProc("SetWindowPos").Call(h, 0, 0, 0, uintptr(width), 100, 0x16); ok == 0 {
			t.Fatal("SetWindowPos")
		}
		if !clip.resize(h) || clip.last.w != width || clip.last.r < 1 {
			t.Fatalf("bad clip %+v", clip)
		}
		if v, _, _ := read.Call(h, rgn); v == 0 || contains(0, 0) || contains(width-1, 99) || !contains(width-2, 50) || !contains(width/2, 1) || contains(width+2, 50) {
			t.Fatalf("region does not follow width %d", width)
		}
	}
	clip.apply(h, model.MaterialLiquidGlass, false, false)
	if v, _, _ := read.Call(h, rgn); v != 0 || clip.active() {
		t.Fatal("rounded region persisted after theme change")
	}
}
