package taskbar

import (
	"image"
	"unsafe"

	"golang.org/x/image/draw"
	"golang.org/x/sys/windows"
)

var (
	gdi          = windows.NewLazySystemDLL("gdi32.dll")
	newDC        = gdi.NewProc("CreateCompatibleDC")
	deleteDC     = gdi.NewProc("DeleteDC")
	newBitmap    = gdi.NewProc("CreateDIBSection")
	selectBitmap = gdi.NewProc("SelectObject")
	deleteBitmap = gdi.NewProc("DeleteObject")
	updateLayer  = user.NewProc("UpdateLayeredWindow")
)

type bitmapHeader struct {
	size          uint32
	width, height int32
	planes, bpp   uint16
	reserved      [6]uint32
}
type point struct{ x, y int32 }

// A tiny per-pixel-alpha window needs no renderer, WebView or animation
// loop. Its one almost-transparent pixel of alpha keeps the padding clickable.
func paint(hwnd uintptr, icon image.Image, bounds image.Rectangle, hover bool) bool {
	n := bounds.Dx()
	if n <= 0 || n > 512 || n != bounds.Dy() {
		return false
	}
	dc, _, _ := newDC.Call(0)
	if dc == 0 {
		return false
	}
	defer deleteDC.Call(dc)
	h := bitmapHeader{width: int32(n), height: -int32(n), planes: 1, bpp: 32}
	h.size = uint32(unsafe.Sizeof(h))
	var pixels *uint32
	bmp, _, _ := newBitmap.Call(dc, uintptr(unsafe.Pointer(&h)), 0, uintptr(unsafe.Pointer(&pixels)), 0, 0)
	if bmp == 0 {
		return false
	}
	defer deleteBitmap.Call(bmp)
	if pixels == nil {
		return false
	}
	old, _, _ := selectBitmap.Call(dc, bmp)
	defer selectBitmap.Call(dc, old)

	rgba := image.NewRGBA(image.Rect(0, 0, n, n))
	margin := max(1, n/7)
	draw.CatmullRom.Scale(rgba, rgba.Rect.Inset(margin), icon, icon.Bounds(), draw.Src, nil)
	out := unsafe.Slice(pixels, n*n)
	for i := range out {
		v := rgba.Pix[i*4:]
		a := uint32(v[3])
		// Windows requires premultiplied BGRA. Composite the subtle hover
		// highlight behind the icon without obscuring the user's taskbar.
		tint := uint32(0)
		if hover {
			x, y := i%n, i/n
			r := max(2, n/6)
			dx, dy := max(0, r-x, x+r-n+1), max(0, r-y, y+r-n+1)
			if dx*dx+dy*dy <= r*r {
				tint = (255 - a) * 43 / 255
			}
		}
		out[i] = max(1, a+tint)<<24 | (uint32(v[0])+tint)<<16 | (uint32(v[1])+tint)<<8 | (uint32(v[2]) + tint)
	}
	origin := point{}
	pos := point{int32(bounds.Min.X), int32(bounds.Min.Y)}
	size := point{int32(n), int32(n)}
	blend := [4]byte{0, 0, 255, 1}
	ok, _, _ := updateLayer.Call(hwnd, 0, uintptr(unsafe.Pointer(&pos)), uintptr(unsafe.Pointer(&size)), dc, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend)), 2)
	return ok != 0
}
