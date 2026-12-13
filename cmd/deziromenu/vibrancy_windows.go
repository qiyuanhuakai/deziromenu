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
	Data   uintptr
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

// applyLiquidGlassBackdrop enables Win32 SetWindowCompositionAttribute (ACCENT_ENABLE_ACRYLICBLURBEHIND)
// while clearing Windows 11 DWMWA_SYSTEMBACKDROP_TYPE to DWMSBT_NONE so Liquid Glass keeps continuous
// live optical blur EVEN WHEN UNFOCUSED (v0.1.6 REG-043 — unlike DWM Acrylic which strips blur on blur!).
func applyLiquidGlassBackdrop(hwnd uintptr, dark bool) {
	if hwnd == 0 {
		return
	}
	// Clear DWM system backdrop first so Windows 11 DWM does NOT override WCA or drop blur on unfocus.
	none := int32(dwmsbtNone)
	_, _, _ = procDwmSetWindowAttribute.Call(hwnd, dwmwaSystemBackdropType, uintptr(unsafe.Pointer(&none)), 4)

	// Extend DWM frame across full client rect so transparent pixels compose live glass blur.
	m := dwmMargins{Left: -1, Right: -1, Top: -1, Bottom: -1}
	_, _, _ = procDwmExtendFrameIntoClient.Call(hwnd, uintptr(unsafe.Pointer(&m)))

	// Low-alpha cool optical glass tint (AABBGGRR): Light #F2F8FF@14%, Dark #0D1528@22%.
	gradColor := uint32(0x24FFF8F2)
	if dark {
		gradColor = uint32(0x3828150D)
	}
	policy := wcaAccentPolicy{
		AccentState:   accentEnableAcrylicBlurBehind,
		AccentFlags:   2,
		GradientColor: gradColor,
	}
	data := windowCompositionAttribData{
		Attrib: wcaAccentPolicyAttrib,
		Data:   uintptr(unsafe.Pointer(&policy)),
		Size:   unsafe.Sizeof(policy),
	}
	_, _, _ = procSetWindowCompositionAttrib.Call(hwnd, uintptr(unsafe.Pointer(&data)))
}

// clearLiquidGlassBackdrop resets WCA accent policy to ACCENT_DISABLED before switching to Mica/Acrylic/Flat.
func clearLiquidGlassBackdrop(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	policy := wcaAccentPolicy{
		AccentState: accentDisabled,
	}
	data := windowCompositionAttribData{
		Attrib: wcaAccentPolicyAttrib,
		Data:   uintptr(unsafe.Pointer(&policy)),
		Size:   unsafe.Sizeof(policy),
	}
	_, _, _ = procSetWindowCompositionAttrib.Call(hwnd, uintptr(unsafe.Pointer(&data)))
}
