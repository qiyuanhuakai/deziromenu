//go:build linux

package main

import (
	"math"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const blurHint = "_KDE_NET_WM_BLUR_BEHIND_REGION"

// MyGo's Linux window handle is a GtkWindow. Use the realized surface
// and its own X connection on the GTK thread. Never open a second display
// or assume that DISPLAY implies an X11 surface (notably on Wayland).
type x11Backdrop struct {
	width, height, scale func(uintptr) int32
	surface              func(uintptr) uintptr
	display              func(uintptr) uintptr
	isA                  func(uintptr, uintptr) int32
	surfaceType          func() uintptr
	xid                  func(uintptr) uintptr
	xdisplay             func(uintptr) uintptr
	intern               func(uintptr, string, int32) uintptr
	change               func(uintptr, uintptr, uintptr, uintptr, int32, int32, uintptr, int32) int32
	remove               func(uintptr, uintptr, uintptr) int32
}

// Bind optional X11 symbols only when using Cove. GTK builds without
// this backend can still display the original recipe with its own alpha.
var loadX11Backdrop = sync.OnceValue(func() *x11Backdrop {
	if os.Getenv("DISPLAY") == "" {
		return nil
	}
	lib, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	x := &x11Backdrop{}
	for name, fn := range map[string]any{
		"gdk_surface_get_width": &x.width, "gdk_surface_get_height": &x.height, "gdk_surface_get_scale_factor": &x.scale,
		"gtk_native_get_surface": &x.surface, "gdk_surface_get_display": &x.display,
		"g_type_check_instance_is_a": &x.isA, "gdk_x11_surface_get_type": &x.surfaceType,
		"gdk_x11_surface_get_xid": &x.xid, "gdk_x11_display_get_xdisplay": &x.xdisplay,
		"XInternAtom": &x.intern, "XChangeProperty": &x.change, "XDeleteProperty": &x.remove,
	} {
		addr, err := purego.Dlsym(lib, name)
		if err != nil || addr == 0 {
			_ = purego.Dlclose(lib)
			return nil
		}
		purego.RegisterFunc(fn, addr)
	}
	return x
})

func (x *x11Backdrop) set(window uintptr, enable bool, radius int) bool {
	if x == nil || window == 0 {
		return false
	}
	s := x.surface(window)
	if s == 0 || x.isA(s, x.surfaceType()) == 0 {
		return false
	}
	dpy, id := x.xdisplay(x.display(s)), x.xid(s)
	if dpy == 0 || id == 0 {
		return false
	}
	// Only request effects known to this compositor. An empty CARDINAL
	// region covers the entire window. Deleting it turns the effect off.
	atom := x.intern(dpy, blurHint, 1)
	if atom == 0 {
		return false
	}
	if enable {
		const xaCardinal = 6
		var region []uintptr
		if radius > 0 {
			scale := int(max(1, x.scale(s)))
			region = roundedBlurRegion(int(x.width(s))*scale, int(x.height(s))*scale, radius*scale)
			if len(region) == 0 {
				return false
			}
		}
		ok := x.change(dpy, id, atom, xaCardinal, 32, 0, uintptr(unsafe.Pointer(unsafe.SliceData(region))), int32(len(region))) != 0
		runtime.KeepAlive(region)
		return ok
	}
	return x.remove(dpy, id, atom) != 0
}

// Only the launcher window uses this hint. Avoid GTK lookups and X
// round trips for FlatWhite and for repeated resets on unsupported systems.
var x11BlurSet bool

func applyCoveBlur(window uintptr) bool {
	x11BlurSet = loadX11Backdrop().set(window, true, 0)
	return x11BlurSet
}

func clearSystemBlur(window uintptr) bool {
	if !x11BlurSet {
		return false
	}
	x11BlurSet = false
	return loadX11Backdrop().set(window, false, 0)
}

// XChangeProperty takes an array of C longs for format 32, including on
// LP64. Encode the two arcs as short scanlines plus one middle rectangle.
func roundedBlurRegion(width, height, radius int) []uintptr {
	if width <= 0 || height <= 0 {
		return nil
	}
	r := min(radius, width/2, height/2)
	if r <= 0 {
		return []uintptr{0, 0, uintptr(width), uintptr(height)}
	}
	out := make([]uintptr, 0, 8*r+4)
	for y := 0; y < r; y++ {
		dy := float64(r-y) - .5
		inset := int(math.Round(float64(r) - math.Sqrt(float64(r*r)-dy*dy)))
		left, w := uintptr(inset), uintptr(width-2*inset)
		if w > 0 {
			out = append(out, left, uintptr(y), w, 1, left, uintptr(height-1-y), w, 1)
		}
	}
	if height > 2*r {
		out = append(out, 0, uintptr(r), uintptr(width), uintptr(height-2*r))
	}
	return out
}

type backdropClip struct{ radius int }

func (b *backdropClip) active() bool { return b.radius > 0 }
func (b *backdropClip) enable(window uintptr, radius int) bool {
	b.radius = radius
	return b.resize(window)
}
func (b *backdropClip) resize(window uintptr) bool {
	// A stale resize after switching themes must not send a zero-radius
	// region. X11 interprets that as blur over the entire window.
	if !b.active() {
		return false
	}
	if !loadX11Backdrop().set(window, true, b.radius) {
		clearSystemBlur(window)
		return false
	}
	x11BlurSet = true
	return true
}
func (b *backdropClip) reset(_ uintptr) { b.radius = 0 }
