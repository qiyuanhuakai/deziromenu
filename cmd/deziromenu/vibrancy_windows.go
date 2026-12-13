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
	accentEnableAcrylicBlurBehind = 4
	dwmwaSystemBackdropType       = 38
	dwmsbtNone                    = 1
)

func liquidGlassComposition(dark bool) (dwmMargins, wcaAccentPolicy) {
	// AccentFlags=2 opts into an additional opaque system tint on recent
	// Windows builds. The UI controls its own tint above this light blur.
	gradColor := uint32(0x10FFF8F2)
	if dark {
		gradColor = 0x1828150D
	}
	policy := wcaAccentPolicy{
		AccentState:   accentEnableAcrylicBlurBehind,
		AccentFlags:   0,
		GradientColor: gradColor,
	}
	return dwmMargins{}, policy
}

// MyGo presents a premultiplied DirectComposition surface. Extending a
// full sheet of DWM glass behind it can fill the transparent pixels with
// white (including at 0% opacity). Let WCA do the blur on its own.
func applyLiquidGlassBackdrop(hwnd uintptr, dark bool) {
	if hwnd == 0 {
		return
	}
	// Clear DWM system backdrop first so Windows 11 DWM does NOT override WCA or drop blur on unfocus.
	none := int32(dwmsbtNone)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaSystemBackdropType, uintptr(unsafe.Pointer(&none)), 4)

	m, policy := liquidGlassComposition(dark)
	_, _, _ = procDwmExtendFrameIntoClient.Call(hwnd, uintptr(unsafe.Pointer(&m)))

	data := windowCompositionAttribData{
		Attrib: wcaAccentPolicyAttrib,
		Data:   &policy,
		Size:   unsafe.Sizeof(policy),
	}
	if procSetWindowCompositionAttrib.Find() != nil {
		return
	}
	if ok, _, _ := procSetWindowCompositionAttrib.Call(hwnd, uintptr(unsafe.Pointer(&data))); ok == 0 {
		// Older systems can still provide blur without acrylic. If neither
		// works, preserve the window's alpha rather than paint a solid sheet.
		policy.AccentState = 3
		_, _, _ = procSetWindowCompositionAttrib.Call(hwnd, uintptr(unsafe.Pointer(&data)))
	}
}

// clearLiquidGlassBackdrop resets WCA accent policy to ACCENT_DISABLED before switching to Mica/Acrylic/Flat.
func clearLiquidGlassBackdrop(hwnd uintptr) bool {
	if hwnd == 0 || procSetWindowCompositionAttrib.Find() != nil {
		return false
	}
	// Reset both layers. A zero-alpha canvas cannot undo DWM's blur.
	none := int32(dwmsbtNone)
	procDwmSetWindowAttribute.Call(hwnd, dwmwaSystemBackdropType, uintptr(unsafe.Pointer(&none)), 4)
	var margins dwmMargins
	procDwmExtendFrameIntoClient.Call(hwnd, uintptr(unsafe.Pointer(&margins)))
	policy := wcaAccentPolicy{
		AccentState: accentDisabled,
	}
	data := windowCompositionAttribData{
		Attrib: wcaAccentPolicyAttrib,
		Data:   &policy,
		Size:   unsafe.Sizeof(policy),
	}
	ok, _, _ := procSetWindowCompositionAttrib.Call(hwnd, uintptr(unsafe.Pointer(&data)))
	return ok != 0
}
