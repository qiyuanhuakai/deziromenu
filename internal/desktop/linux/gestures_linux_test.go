package linux

import (
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xtest"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Only inject input in a disposable Xvfb session explicitly created by the test runner.
func TestX11Gestures(t *testing.T) {
	if os.Getenv("DEZIROMENU_XVFB_TEST") != "1" {
		t.Skip("requires isolated Xvfb")
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	conn, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err = xtest.Init(conn); err != nil {
		t.Fatal(err)
	}
	p := NewPort(desktop.PortOptions{})
	defer p.Close()
	fired := make(chan model.SurfaceMode, 8)
	register := func(surface model.SurfaceMode, key model.HotkeyBinding) {
		st, err := p.RegisterSurfaceHotkey(t.Context(), surface, key, func() { fired <- surface })
		if err != nil || !st.GestureSupported || st.State != model.HotkeyActive {
			t.Fatalf("register %s: %+v %v", surface, st, err)
		}
	}
	register(model.SurfaceSearch, model.DefaultSearchHotkey())
	register(model.SurfaceLaunchpad, model.DefaultLaunchpadHotkey())
	press := func(code, kind byte) {
		if err := xtest.FakeInputChecked(conn, kind, code, 0, 0, 0, 0, 0).Check(); err != nil {
			t.Fatal(err)
		}
	}
	tap := func(code byte) { press(code, 2); press(code, 3) }
	expect := func(want model.SurfaceMode) {
		select {
		case got := <-fired:
			if got != want {
				t.Fatalf("got %s want %s", got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("gesture %s missed", want)
		}
	}
	tap(37)
	tap(37)
	expect(model.SurfaceSearch)
	tap(64)
	tap(64)
	expect(model.SurfaceLaunchpad)
	press(37, 2)
	tap(54)
	press(37, 3)
	tap(37)
	select {
	case got := <-fired:
		t.Fatalf("chord fired %s", got)
	case <-time.After(80 * time.Millisecond):
	}
	register(model.SurfaceSearch, model.HotkeyBinding{Key: "Ctrl", Trigger: model.HotkeyTriggerLongPress, ThresholdMs: 250})
	press(37, 2)
	expect(model.SurfaceSearch)
	press(37, 3)
	if err := p.UnregisterSurfaceHotkey(t.Context(), model.SurfaceSearch); err != nil {
		t.Fatal(err)
	}
	tap(64)
	tap(64)
	expect(model.SurfaceLaunchpad)
}
