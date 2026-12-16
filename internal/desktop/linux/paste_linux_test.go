package linux

import (
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func TestX11PasteTarget(t *testing.T) {
	if os.Getenv("DEZIROMENU_XVFB_TEST") != "1" {
		t.Skip("isolated Xvfb only")
	}
	t.Setenv("XDG_SESSION_TYPE", "x11")
	t.Setenv("WAYLAND_DISPLAY", "")
	conn, err := xgb.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	focus := func(w xproto.Window) {
		if err := xproto.SetInputFocusChecked(conn, xproto.InputFocusParent, w, xproto.TimeCurrentTime).Check(); err != nil {
			t.Fatal(err)
		}
	}
	if s := os.Getenv("DEZIROMENU_PASTE_RECEIVER"); s != "" {
		id, err := strconv.Atoi(s)
		if err != nil {
			t.Fatal(err)
		}
		p := &Port{}
		target := p.CapturePasteTarget()
		if target == nil {
			t.Fatal("no input target")
		}
		focus(xproto.Setup(conn).DefaultScreen(conn).Root)
		if target(t.Context(), nil) {
			t.Fatal("paste went to a different window")
		}
		focus(xproto.Window(id))
		if !target(t.Context(), nil) {
			t.Fatal("same target rejected")
		}
		t.Setenv("XDG_SESSION_TYPE", "wayland")
		if p.CapturePasteTarget() != nil || target(t.Context(), nil) {
			t.Fatal("Wayland must decline")
		}
		return
	}
	screen := xproto.Setup(conn).DefaultScreen(conn)
	w, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatal(err)
	}
	if err = xproto.CreateWindowChecked(conn, screen.RootDepth, w, screen.Root, 10, 10, 200, 100, 0, xproto.WindowClassInputOutput, screen.RootVisual, xproto.CwEventMask, []uint32{xproto.EventMaskKeyPress | xproto.EventMaskKeyRelease}).Check(); err != nil {
		t.Fatal(err)
	}
	const prop = "_NET_WM_PID"
	a, err := xproto.InternAtom(conn, false, uint16(len(prop)), prop).Reply()
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, 4)
	xgb.Put32(data, uint32(os.Getpid()))
	if err = xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, w, a.Atom, xproto.AtomCardinal, 32, 1, data).Check(); err != nil {
		t.Fatal(err)
	}
	if err = xproto.MapWindowChecked(conn, w).Check(); err != nil {
		t.Fatal(err)
	}
	focus(w)
	sender := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestX11PasteTarget$", "-test.timeout=6s")
	sender.Env = append(os.Environ(), "DEZIROMENU_PASTE_RECEIVER="+strconv.Itoa(int(w)))
	if b, err := sender.CombinedOutput(); err != nil {
		t.Fatal(err, string(b))
	}
	expires := time.Now().Add(time.Second)
	var events []xgb.Event
	for time.Now().Before(expires) && len(events) < 2 {
		event, err := conn.PollForEvent()
		if err != nil {
			t.Fatal(err)
		}
		if event != nil {
			events = append(events, event)
		} else {
			time.Sleep(time.Millisecond)
		}
	}
	if len(events) != 2 {
		t.Fatal(len(events))
	}
	down, ok := events[0].(xproto.KeyPressEvent)
	up, ok2 := events[1].(xproto.KeyReleaseEvent)
	if !ok || !ok2 || down.Event != w || down.State != xproto.ModMaskControl || down.Detail != up.Detail {
		t.Fatal("invalid targeted sequence")
	}
}
