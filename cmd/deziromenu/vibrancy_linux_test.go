//go:build linux

package main

import (
	"os"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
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
	var clip backdropClip
	if !clip.apply(win, model.MaterialCove, true, false) {
		t.Fatal("set rounded blur")
	}
	syncDisplay(x.display(s))
	rounded, err := xproto.GetProperty(c, false, id, a.Atom, xproto.GetPropertyTypeAny, 0, 1024).Reply()
	if err != nil {
		t.Fatal(err)
	}
	scale := int(max(1, x.scale(s)))
	want := roundedBlurRegion(int(x.width(s))*scale, int(x.height(s))*scale, 16*scale)
	if len(want) == 0 || int(rounded.ValueLen) != len(want) {
		t.Fatalf("blur region %d values, want %d", rounded.ValueLen, len(want))
	}
	for i, v := range want {
		if got := xgb.Get32(rounded.Value[4*i:]); got != uint32(v) {
			t.Fatalf("blur item %d: %d, want %d", i, got, v)
		}
	}
	for _, on := range []bool{false, true, false, true, false} {
		mat := model.MaterialLiquidGlass
		if on {
			mat = model.MaterialCove
		}
		if clip.apply(win, mat, true, true) != on || clip.active() {
			t.Fatalf("unexpected native blur or clip on %s", mat)
		}
		if !on && clip.resize(win) {
			t.Fatal("delayed resize re-enabled native blur on liquid glass")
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

func TestRoundedBlurRegion(t *testing.T) {
	for _, scale := range []int{1, 2, 3} {
		w, h, r := 780*scale, 130*scale, 16*scale
		region := roundedBlurRegion(w, h, r)
		if len(region) != 8*r+4 || region[0] == 0 {
			t.Fatalf("bad arc length %d", len(region))
		}
		rows := make([]int, h)
		for i := 0; i < len(region); i += 4 {
			left, y, width, height := int(region[i]), int(region[i+1]), int(region[i+2]), int(region[i+3])
			if left*2+width != w || y+height > h || width < 1 || height < 1 {
				t.Fatalf("bad rectangle %v", region[i:i+4])
			}
			for j := y; j < y+height; j++ {
				rows[j] += width
			}
		}
		for y, width := range rows {
			if width == 0 || width > w || width != rows[h-1-y] || y >= r && y < h-r && width != w {
				t.Fatalf("bad width %d on line %d", width, y)
			}
		}
	}
}
