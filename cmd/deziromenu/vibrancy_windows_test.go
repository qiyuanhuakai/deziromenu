//go:build windows

package main

import (
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestLiquidGlassComposition(t *testing.T) {
	for _, dark := range []bool{false, true} {
		frame, policy := liquidGlassComposition(dark)
		if frame != (dwmMargins{}) || policy.AccentFlags != 0 || policy.AccentState != accentEnableAcrylicBlurBehind {
			t.Fatalf("double backdrop for dark=%t: margins=%+v policy=%+v", dark, frame, policy)
		}
		if alpha := policy.GradientColor >> 24; alpha == 0 || alpha > 0x20 {
			t.Fatalf("invalid acrylic tint for dark=%t: alpha=%d", dark, alpha)
		}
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
	for _, dark := range []bool{false, true} {
		applyLiquidGlassBackdrop(h, dark)
		if !clearLiquidGlassBackdrop(h) {
			t.Fatalf("Windows rejected accent reset for dark=%v", dark)
		}
	}
}
