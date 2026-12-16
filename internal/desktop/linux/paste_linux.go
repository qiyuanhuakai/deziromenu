package linux

import (
	"context"
	"os"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

type textTarget struct {
	window xproto.Window
	owner  xproto.Window
	pid    uint32
}

func focusedX11(conn *xgb.Conn) textTarget {
	focus, e := xproto.GetInputFocus(conn).Reply()
	if e != nil || focus.Focus <= 1 {
		return textTarget{}
	}
	const name = "_NET_WM_PID"
	prop, e := xproto.InternAtom(conn, true, uint16(len(name)), name).Reply()
	if e != nil || prop.Atom == 0 {
		return textTarget{}
	}
	w := focus.Focus
	for range 10 {
		r, e := xproto.GetProperty(conn, false, w, prop.Atom, xproto.AtomCardinal, 0, 1).Reply()
		if e != nil {
			break
		}
		if r.Format == 32 && len(r.Value) == 4 {
			pid := xgb.Get32(r.Value)
			if pid == 0 || pid == uint32(os.Getpid()) {
				break
			}
			return textTarget{focus.Focus, w, pid}
		}
		tree, e := xproto.QueryTree(conn, w).Reply()
		if e != nil || tree.Parent == 0 || tree.Parent == tree.Root {
			break
		}
		w = tree.Parent
	}
	return textTarget{}
}

func (p *Port) CapturePasteTarget() desktop.PasteTarget {
	if detectSessionType() != model.SessionX11 || os.Getenv("WAYLAND_DISPLAY") != "" {
		return nil
	}
	conn, err := xgb.NewConn()
	if err != nil {
		return nil
	}
	target := focusedX11(conn)
	conn.Close()
	if target.pid == 0 {
		return nil
	}
	return func(ctx context.Context, _ *desktop.PasteCaret) bool {
		if ctx.Err() != nil || detectSessionType() != model.SessionX11 {
			return false
		}
		c, err := xgb.NewConn()
		if err != nil {
			return false
		}
		defer c.Close()
		setup := xproto.Setup(c)
		count := int(setup.MaxKeycode) - int(setup.MinKeycode) + 1
		if count < 1 || count > 255 {
			return false
		}
		m, err := xproto.GetKeyboardMapping(c, setup.MinKeycode, byte(count)).Reply()
		if err != nil || m.KeysymsPerKeycode == 0 {
			return false
		}
		var v xproto.Keycode
		for i := 0; i < len(m.Keysyms); i += int(m.KeysymsPerKeycode) {
			if m.Keysyms[i] == 'v' {
				v = setup.MinKeycode + xproto.Keycode(i/int(m.KeysymsPerKeycode))
				break
			}
		}
		if v == 0 || focusedX11(c) != target || ctx.Err() != nil {
			return false
		}
		// XSendEvent addresses the exact captured client. Never use global XTest.
		// A client is permitted to ignore these events.
		event := xproto.KeyPressEvent{Detail: v, Root: setup.DefaultScreen(c).Root, Event: target.window, SameScreen: true, State: xproto.ModMaskControl}
		if xproto.SendEventChecked(c, false, target.window, xproto.EventMaskKeyPress, string(event.Bytes())).Check() != nil {
			return false
		}
		return xproto.SendEventChecked(c, false, target.window, xproto.EventMaskKeyRelease, string(xproto.KeyReleaseEvent(event).Bytes())).Check() == nil
	}
}
