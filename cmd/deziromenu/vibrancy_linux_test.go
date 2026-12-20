//go:build linux

package main

import (
	"os"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

// Run in a separate Xvfb process. Check the property on the real native
// window from an independent client, without requiring a specific WM.
func TestX11GlassWindowHint(t *testing.T) {
	if os.Getenv("DEZIROMENU_XVFB_TEST") != "1" {
		t.Skip("requires isolated Xvfb")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	x := loadX11Backdrop()
	if x == nil {
		t.Fatal("GTK X11 bindings unavailable")
	}
	lib, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		t.Fatal(err)
	}
	defer purego.Dlclose(lib)
	var initGTK func() int32
	var create func() uintptr
	var realize, destroy, syncDisplay func(uintptr)
	purego.RegisterLibFunc(&initGTK, lib, "gtk_init_check")
	purego.RegisterLibFunc(&create, lib, "gtk_window_new")
	purego.RegisterLibFunc(&realize, lib, "gtk_widget_realize")
	purego.RegisterLibFunc(&destroy, lib, "gtk_window_destroy")
	purego.RegisterLibFunc(&syncDisplay, lib, "gdk_display_sync")
	if initGTK() == 0 {
		t.Fatal("GTK initialization failed")
	}
	win := create()
	defer destroy(win)
	realize(win)
	s := x.surface(win)
	if s == 0 || x.isA(s, x.surfaceType()) == 0 {
		t.Fatal("missing X11 surface")
	}
	id := xproto.Window(x.xid(s))
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a, err := xproto.InternAtom(c, false, uint16(len(blurHint)), blurHint).Reply()
	if err != nil {
		t.Fatal(err)
	}
	for _, on := range []bool{true, false, true, false} {
		if on && !applyLiquidGlassBackdrop(win) || !on && !clearLiquidGlassBackdrop(win) {
			t.Fatalf("could not set blur to %t", on)
		}
		syncDisplay(x.display(s))
		v, err := xproto.GetProperty(c, false, id, a.Atom, xproto.GetPropertyTypeAny, 0, 4).Reply()
		if err != nil {
			t.Fatal(err)
		}
		if on && (v.Type != xproto.AtomCardinal || v.Format != 32 || v.ValueLen != 0) || !on && v.Type != xproto.AtomNone {
			t.Fatalf("blur=%t: unexpected region %+v", on, v)
		}
	}
}
