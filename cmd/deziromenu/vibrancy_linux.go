//go:build linux

package main

import (
	"os"
	"sync"

	"github.com/ebitengine/purego"
)

const blurHint = "_KDE_NET_WM_BLUR_BEHIND_REGION"

// MyGo's Linux window handle is a GtkWindow. Use the realized surface
// and its own X connection on the GTK thread. Never open a second display
// or assume that DISPLAY implies an X11 surface (notably on Wayland).
type x11Backdrop struct {
	surface     func(uintptr) uintptr
	display     func(uintptr) uintptr
	isA         func(uintptr, uintptr) int32
	surfaceType func() uintptr
	xid         func(uintptr) uintptr
	xdisplay    func(uintptr) uintptr
	intern      func(uintptr, string, int32) uintptr
	change      func(uintptr, uintptr, uintptr, uintptr, int32, int32, uintptr, int32) int32
	remove      func(uintptr, uintptr, uintptr) int32
}

// Bind optional X11 symbols only when using glass. GTK builds without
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

func (x *x11Backdrop) set(window uintptr, enable bool) bool {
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
		return x.change(dpy, id, atom, xaCardinal, 32, 0, 0, 0) != 0
	}
	return x.remove(dpy, id, atom) != 0
}

// Only the launcher window uses this hint. Avoid GTK lookups and X
// round trips for FlatWhite and for repeated resets on unsupported systems.
var x11GlassSet bool

func applyLiquidGlassBackdrop(window uintptr) bool {
	x11GlassSet = loadX11Backdrop().set(window, true)
	return x11GlassSet
}

func clearLiquidGlassBackdrop(window uintptr) bool {
	if !x11GlassSet {
		return false
	}
	x11GlassSet = false
	return loadX11Backdrop().set(window, false)
}
