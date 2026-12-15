package linux

import (
	"fmt"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/unix"
)

// XI2 raw events don't grab the keyboard or interfere with the WM's own
// shortcuts. Only configured keys and modifiers enter the recognizer.
// An unrelated press (including a click) simply cancels the gesture.
const (
	xiPress   = 13
	xiRelease = 14
	xiButton  = 15
)

type xiMask struct {
	device, length int32
	bits           *byte
}
type xiHeader struct {
	kind             int32
	serial           uintptr
	synthetic        int32
	display          uintptr
	extension, event int32
}
type xiRaw struct {
	xiHeader
	stamp                         uintptr
	device, source, detail, flags int32
}
type xiCookie struct {
	xiHeader
	cookie uint32
	data   *xiRaw
}

type xiAPI struct {
	open         func(uintptr) uintptr
	close        func(uintptr) int32
	root         func(uintptr) uintptr
	fd           func(uintptr) int32
	extension    func(uintptr, string, *int32, *int32, *int32) int32
	version      func(uintptr, *int32, *int32) int32
	selectEvents func(uintptr, uintptr, *xiMask, int32) int32
	keycode      func(uintptr, uintptr) byte
	keysym       func(string) uintptr
	pending      func(uintptr) int32
	next         func(uintptr, *[24]uintptr) int32
	get          func(uintptr, *xiCookie) int32
	free         func(uintptr, *xiCookie)
	sync         func(uintptr, int32) int32
}

var loadXI = sync.OnceValues(func() (*xiAPI, error) {
	a := &xiAPI{}
	for lib, syms := range map[string]map[string]any{
		"libX11.so.6": {"XOpenDisplay": &a.open, "XCloseDisplay": &a.close, "XDefaultRootWindow": &a.root, "XConnectionNumber": &a.fd, "XQueryExtension": &a.extension, "XKeysymToKeycode": &a.keycode, "XStringToKeysym": &a.keysym, "XPending": &a.pending, "XNextEvent": &a.next, "XGetEventData": &a.get, "XFreeEventData": &a.free, "XSync": &a.sync},
		"libXi.so.6":  {"XIQueryVersion": &a.version, "XISelectEvents": &a.selectEvents},
	} {
		h, err := purego.Dlopen(lib, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			return nil, err
		}
		for name, fn := range syms {
			addr, err := purego.Dlsym(h, name)
			if err != nil {
				return nil, err
			}
			purego.RegisterFunc(fn, addr)
		}
	}
	return a, nil
})

type gestureSource struct {
	rec      *desktop.GestureRecognizer
	codes    map[byte]desktop.GestureKey
	bindings map[model.SurfaceMode]model.HotkeyBinding
	stop     int
	done     chan struct{}
}

func startGestures(bindings map[model.SurfaceMode]model.HotkeyBinding, callbacks map[model.SurfaceMode]func()) (*gestureSource, error) {
	api, err := loadXI()
	if err != nil {
		return nil, err
	}
	d := api.open(0)
	if d == 0 {
		return nil, fmt.Errorf("cannot open X display")
	}
	var opcode, event, xe int32
	major, minor := int32(2), int32(0)
	if api.extension(d, "XInputExtension", &opcode, &event, &xe) == 0 || api.version(d, &major, &minor) != 0 || major < 2 {
		api.close(d)
		return nil, fmt.Errorf("XInput 2 unavailable")
	}
	g := &gestureSource{rec: desktop.NewGestureRecognizer(nil, true), codes: map[byte]desktop.GestureKey{}, bindings: bindings, done: make(chan struct{})}
	add := func(key desktop.GestureKey, sym uintptr) bool {
		if code := api.keycode(d, sym); code != 0 {
			g.codes[code] = key
			return true
		}
		return false
	}
	for k, sym := range map[desktop.GestureKey]uintptr{desktop.GestureKeyCtrl: 0xffe3, desktop.GestureKeyAlt: 0xffe9, desktop.GestureKeyShift: 0xffe1, desktop.GestureKeySuper: 0xffeb} {
		add(k, sym)
		add(k, sym+1)
	}
	for surface, b := range bindings {
		key := desktop.NormalizeGestureKey(b.Key)
		found := false
		for _, v := range g.codes {
			if v == key {
				found = true
				break
			}
		}
		if !found {
			name := string(key)
			if name == "Space" {
				name = "space"
			}
			sym := api.keysym(name)
			if sym == 0 || !add(key, sym) {
				api.close(d)
				return nil, fmt.Errorf("unmapped X11 key %s", key)
			}
		}
		g.rec.SetSlot(string(surface), b, callbacks[surface])
	}
	// XIAllMasterDevices. Subscribe once on a separate connection shared
	// by both surfaces. No timer or repeated keyboard state query.
	mask := [2]byte{0, 1<<(xiPress-8) | 1<<(xiRelease-8) | 1<<(xiButton-8)}
	if api.selectEvents(d, api.root(d), &xiMask{1, 2, &mask[0]}, 1) != 0 {
		api.close(d)
		return nil, fmt.Errorf("XISelectEvents failed")
	}
	api.sync(d, 0)
	g.stop, err = unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
	if err != nil {
		api.close(d)
		return nil, err
	}
	go g.loop(api, d, opcode)
	return g, nil
}

func (g *gestureSource) loop(api *xiAPI, d uintptr, opcode int32) {
	defer close(g.done)
	defer api.close(d)
	defer g.rec.Reset()
	fds := []unix.PollFd{{Fd: api.fd(d), Events: unix.POLLIN}, {Fd: int32(g.stop), Events: unix.POLLIN}}
	var data [24]uintptr
	cookie := (*xiCookie)(unsafe.Pointer(&data[0]))
	for {
		for api.pending(d) > 0 {
			api.next(d, &data)
			if cookie.kind != 35 || cookie.extension != opcode || api.get(d, cookie) == 0 {
				continue
			}
			kind := cookie.event
			code := byte(cookie.data.detail)
			api.free(d, cookie)
			if kind == xiButton {
				g.rec.ProcessEvent(desktop.KeyEvent{NonTargetInput: true})
				continue
			}
			if kind != xiPress && kind != xiRelease {
				continue
			}
			key, ok := g.codes[code]
			if !ok {
				key = desktop.GestureKeyOther
			}
			g.rec.ProcessEvent(desktop.KeyEvent{Key: key, Down: kind == xiPress})
		}
		_, err := unix.Poll(fds, -1)
		if err == unix.EINTR {
			continue
		}
		if err != nil || fds[1].Revents != 0 || fds[0].Revents&(unix.POLLHUP|unix.POLLERR) != 0 {
			return
		}
	}
}
func (g *gestureSource) close() {
	if g == nil {
		return
	}
	_, _ = unix.Write(g.stop, []byte{1, 0, 0, 0, 0, 0, 0, 0})
	<-g.done
	unix.Close(g.stop)
}

// Serialise rebinding with teardown. No UI work runs on the XI event loop.
func (p *Port) bindGesture(surface model.SurfaceMode, b *model.HotkeyBinding, fn func()) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if b == nil && (p.gestures == nil || p.gestures.bindings[surface].Key == "") {
		return nil
	}
	bindings := map[model.SurfaceMode]model.HotkeyBinding{}
	callbacks := map[model.SurfaceMode]func(){}
	if p.gestures != nil {
		for k, v := range p.gestures.bindings {
			if k != surface {
				bindings[k] = v
				callbacks[k] = p.gestureActions[k]
			}
		}
	}
	if b != nil {
		bindings[surface] = *b
		callbacks[surface] = fn
	}
	var g *gestureSource
	if len(bindings) > 0 {
		var err error
		g, err = startGestures(bindings, callbacks)
		if err != nil {
			return err
		}
	}
	p.gestures.close()
	p.gestures = g
	p.gestureActions = callbacks
	return nil
}
