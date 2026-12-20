//go:build windows

package main

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32DLL                      = windows.NewLazySystemDLL("user32.dll")
	dwmapiDLL                      = windows.NewLazySystemDLL("dwmapi.dll")
	procSetWindowCompositionAttrib = user32DLL.NewProc("SetWindowCompositionAttribute")
	procDwmExtendFrameIntoClient   = dwmapiDLL.NewProc("DwmExtendFrameIntoClientArea")
	procDwmSetWindowAttribute      = dwmapiDLL.NewProc("DwmSetWindowAttribute")
)

type wcaAccentPolicy struct {
	AccentState   uint32
	AccentFlags   uint32
	GradientColor uint32 // AABBGGRR
	AnimationID   uint32
}

type windowCompositionAttribData struct {
	Attrib uint32
	Data   *wcaAccentPolicy
	Size   uintptr
}

type dwmMargins struct {
	Left   int32
	Right  int32
	Top    int32
	Bottom int32
}

const (
	wcaAccentPolicyAttrib         = 19
	accentDisabled                = 0
	accentEnableBlurBehind        = 3
	accentEnableAcrylicBlurBehind = 4
	dwmwaSystemBackdropType       = 38
	dwmsbtNone                    = 1
)

// Windows 11 can acknowledge legacy blur-behind without drawing it.
// Acrylic requires a nonzero alpha to enable blur. Use the minimum (1/255)
// with no RGB tint or tint flag, identically in light and dark. Clear
// glass (0%) always bypasses this policy and disables the effect entirely.
func liquidGlassComposition() (dwmMargins, wcaAccentPolicy) {
	return dwmMargins{}, wcaAccentPolicy{AccentState: accentEnableAcrylicBlurBehind, GradientColor: 1 << 24}
}

// MyGo presents a premultiplied DirectComposition surface. Extending a
// full sheet of DWM glass behind it can fill the transparent pixels with
// white (including at 0% opacity). Let WCA do the blur on its own.
func applyLiquidGlassBackdrop(hwnd uintptr) bool {
	if hwnd == 0 || procSetWindowCompositionAttrib.Find() != nil {
		return false
	}
	frame, policy := liquidGlassComposition()
	resetDWMBackdrop(hwnd, frame)
	if setWindowAccent(hwnd, policy) {
		return true
	}
	return setWindowAccent(hwnd, wcaAccentPolicy{AccentState: accentEnableBlurBehind})
}

func clearLiquidGlassBackdrop(hwnd uintptr) bool {
	if hwnd == 0 || procSetWindowCompositionAttrib.Find() != nil {
		return false
	}
	resetDWMBackdrop(hwnd, dwmMargins{})
	return setWindowAccent(hwnd, wcaAccentPolicy{AccentState: accentDisabled})
}

func resetDWMBackdrop(hwnd uintptr, margins dwmMargins) {
	none := int32(dwmsbtNone)
	procDwmSetWindowAttribute.Call(hwnd, dwmwaSystemBackdropType, uintptr(unsafe.Pointer(&none)), unsafe.Sizeof(none))
	procDwmExtendFrameIntoClient.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
}

func setWindowAccent(hwnd uintptr, policy wcaAccentPolicy) bool {
	data := windowCompositionAttribData{
		Attrib: wcaAccentPolicyAttrib,
		Data:   &policy,
		Size:   unsafe.Sizeof(policy),
	}
	ok, _, _ := procSetWindowCompositionAttrib.Call(hwnd, uintptr(unsafe.Pointer(&data)))
	return ok != 0
}
