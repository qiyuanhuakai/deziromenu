//go:build windows

package main

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestLiquidGlassComposition(t *testing.T) {
	frame, policy := liquidGlassComposition()
	if frame != (dwmMargins{}) || policy != (wcaAccentPolicy{AccentState: accentEnableAcrylicBlurBehind, GradientColor: 1 << 24}) {
		t.Fatalf("expected blur without tint or extended frame: margins=%+v policy=%+v", frame, policy)
	}
}

// Use a hidden, process-owned window to check the actual transition. No
// focus, user desktop capture or change to system transparency preferences.
func TestClearGlassDisablesNativeBlur(t *testing.T) {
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
	for i := range 2 {
		if !applyLiquidGlassBackdrop(h) {
			t.Fatalf("Windows rejected native blur on cycle %d", i)
		}
		if !clearLiquidGlassBackdrop(h) {
			t.Fatalf("Windows rejected accent reset on cycle %d", i)
		}
	}
}
