package taskbar

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
	"github.com/jezek/xgb/xtest"
)

func TestX11Taskbar(t *testing.T) {
	if os.Getenv("DEZIROMENU_XVFB_TEST") != "1" {
		t.Skip("requires an isolated Xvfb server")
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	c, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := xtest.Init(c); err != nil {
		t.Fatal(err)
	}
	s := x.Setup(c).DefaultScreen(c)
	const key = "_NET_WORKAREA"
	a, err := x.InternAtom(c, false, uint16(len(key)), key).Reply()
	if err != nil {
		t.Fatal(err)
	}
	setBar := func(height uint16) {
		v := make([]byte, 16)
		xgb.Put32(v[8:], uint32(s.WidthInPixels))
		xgb.Put32(v[12:], uint32(s.HeightInPixels-height))
		if err := x.ChangePropertyChecked(c, x.PropModeReplace, s.Root, a.Atom, x.AtomCardinal, 32, 4, v).Check(); err != nil {
			t.Fatal(err)
		}
	}
	setBar(48)
	var pic bytes.Buffer
	bmp := image.NewRGBA(image.Rect(0, 0, 1, 1))
	bmp.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&pic, bmp); err != nil {
		t.Fatal(err)
	}
	var b Icon
	defer b.Close()
	opened, moved, changed := make(chan bool, 4), make(chan string, 4), make(chan bool, 4)
	cb := Callbacks{Activate: func(v bool) { opened <- v }, Moved: func(v string) { moved <- v }, Changed: func() { changed <- b.Native() }}
	position := func(pos string) (int16, int16) {
		b.Configure(pos, pic.Bytes(), cb)
		if b.Native() {
			t.Fatal("missing panel button")
		}
		b.mu.Lock()
		p := b.button
		p.c.Sync()
		b.mu.Unlock()
		g, err := x.GetGeometry(c, x.Drawable(p.w)).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return g.X + int16(g.Width)/2, g.Y + int16(g.Height)/2
	}
	for range 3 {
		position("left")
		b.Configure("auto", pic.Bytes(), cb)
		if !b.Native() {
			t.Fatal("auto placement failed")
		}
	}
	center, _ := position("center")
	right, _ := position("right")
	left, y := position("left")
	if center != int16(s.WidthInPixels)/2 || left >= center || right <= center {
		t.Fatal(left, center, right)
	}
	input := func(kind, button byte, at int16) {
		if err := xtest.FakeInputChecked(c, kind, button, 0, s.Root, at, y, 0).Check(); err != nil {
			t.Fatal(err)
		}
	}
	input(6, 0, left)
	for _, btn := range []byte{1, 3} {
		input(4, btn, 0)
		input(5, btn, 0)
		select {
		case v := <-opened:
			if v != (btn == 3) {
				t.Fatal(v)
			}
		case <-time.After(time.Second):
			t.Fatal("no activation", btn)
		}
	}
	input(4, 1, 0)
	input(6, 0, center)
	input(5, 1, 0)
	select {
	case pos := <-moved:
		if !strings.HasPrefix(pos, "at:") {
			t.Fatal(pos)
		}
		position("right")
		if cur, _ := position(pos); cur != center {
			t.Fatal(cur, center)
		}
	case <-time.After(time.Second):
		t.Fatal("no drag")
	}
	for _, h := range []uint16{0, 48} {
		setBar(h)
		select {
		case native := <-changed:
			if native != (h == 0) {
				t.Fatal(native)
			}
		case <-time.After(time.Second):
			t.Fatal("work area change ignored")
		}
	}
}
