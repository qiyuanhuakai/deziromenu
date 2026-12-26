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

// WCA blurs the whole window, even where the DirectComposition surface
// has transparent corners. Match the recipe in device pixels. Keep the
// invisible non-client resize frame outside the rounded client area.
var (
	gdi32DLL               = windows.NewLazySystemDLL("gdi32.dll")
	procGetWindowRect      = user32DLL.NewProc("GetWindowRect")
	procGetClientRect      = user32DLL.NewProc("GetClientRect")
	procClientToScreen     = user32DLL.NewProc("ClientToScreen")
	procGetDpiForWindow    = user32DLL.NewProc("GetDpiForWindow")
	procSetWindowRgn       = user32DLL.NewProc("SetWindowRgn")
	procCreateRoundRectRgn = gdi32DLL.NewProc("CreateRoundRectRgn")
	procCreateRectRgn      = gdi32DLL.NewProc("CreateRectRgn")
	procCombineRgn         = gdi32DLL.NewProc("CombineRgn")
	procDeleteObject       = gdi32DLL.NewProc("DeleteObject")
)

type blurBounds struct {
	width, height, x, y, w, h, r int32
}

type backdropClip struct {
	radius   int
	changing bool
	last     blurBounds
}

func (b *backdropClip) active() bool { return b.radius > 0 && !b.changing }

func (b *backdropClip) reset(hwnd uintptr) {
	b.radius = 0
	if b.last.r != 0 {
		b.last = blurBounds{}
		procSetWindowRgn.Call(hwnd, 0, 1)
	}
}

func (b *backdropClip) enable(hwnd uintptr, radius int) bool {
	b.radius = radius
	if b.resize(hwnd) && applyLiquidGlassBackdrop(hwnd) {
		return true
	}
	b.reset(hwnd)
	clearLiquidGlassBackdrop(hwnd)
	return false
}

func (b *backdropClip) resize(hwnd uintptr) bool {
	if !b.active() || hwnd == 0 {
		return false
	}
	b.changing = true
	defer func() { b.changing = false }()
	if !b.updateRegion(hwnd) {
		b.reset(hwnd)
		clearLiquidGlassBackdrop(hwnd)
		return false
	}
	return true
}

func (b *backdropClip) updateRegion(hwnd uintptr) bool {
	var frame, client windows.Rect
	var origin struct{ x, y int32 }
	if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&frame))); ok == 0 {
		return false
	}
	if ok, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return false
	}
	if ok, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&origin))); ok == 0 {
		return false
	}
	dpi := int32(96)
	if procGetDpiForWindow.Find() == nil {
		if n, _, _ := procGetDpiForWindow.Call(hwnd); n != 0 {
			dpi = int32(n)
		}
	}
	g := blurBounds{width: frame.Right - frame.Left, height: frame.Bottom - frame.Top, x: origin.x - frame.Left, y: origin.y - frame.Top,
		w: client.Right, h: client.Bottom, r: min((int32(b.radius)*dpi+48)/96, client.Right/2, client.Bottom/2)}
	if g.r <= 0 {
		return false
	}
	if b.last == g {
		return true
	}
	region, _, _ := procCreateRoundRectRgn.Call(uintptr(g.x), uintptr(g.y), uintptr(g.x+g.w+1), uintptr(g.y+g.h+1), uintptr(2*g.r), uintptr(2*g.r))
	if region == 0 {
		return false
	}
	if g.w != g.width || g.h != g.height {
		// Add the invisible side, bottom and title-bar hit areas.
		if !g.includeFrame(region) {
			procDeleteObject.Call(region)
			return false
		}
	}
	// Windows owns the region only after a successful SetWindowRgn.
	if ok, _, _ := procSetWindowRgn.Call(hwnd, region, 1); ok == 0 {
		procDeleteObject.Call(region)
		return false
	}
	b.last = g
	return true
}

func (g blurBounds) includeFrame(region uintptr) bool {
	const (
		rgnOr   = 2
		rgnDiff = 4
	)
	frame, _, _ := procCreateRectRgn.Call(0, 0, uintptr(g.width), uintptr(g.height))
	if frame == 0 {
		return false
	}
	defer procDeleteObject.Call(frame)
	client, _, _ := procCreateRectRgn.Call(uintptr(g.x), uintptr(g.y), uintptr(g.x+g.w), uintptr(g.y+g.h))
	if client == 0 {
		return false
	}
	defer procDeleteObject.Call(client)
	if ok, _, _ := procCombineRgn.Call(frame, frame, client, rgnDiff); ok == 0 {
		return false
	}
	ok, _, _ := procCombineRgn.Call(region, region, frame, rgnOr)
	return ok != 0
}
