package taskbar

import (
	"bytes"
	"image"
	"image/png"
	"strconv"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/windows"
)

var (
	user            = windows.NewLazySystemDLL("user32.dll")
	registerClass   = user.NewProc("RegisterClassExW")
	loadCursor      = user.NewProc("LoadCursorW")
	createWindow    = user.NewProc("CreateWindowExW")
	destroyWindow   = user.NewProc("DestroyWindow")
	showWindow      = user.NewProc("ShowWindow")
	setWindowPos    = user.NewProc("SetWindowPos")
	defaultProc     = user.NewProc("DefWindowProcW")
	findWindow      = user.NewProc("FindWindowW")
	getRect         = user.NewProc("GetWindowRect")
	visible         = user.NewProc("IsWindowVisible")
	shellDesktop    = user.NewProc("GetShellWindow")
	classOf         = user.NewProc("GetClassNameW")
	foreground      = user.NewProc("GetForegroundWindow")
	metrics         = user.NewProc("GetSystemMetrics")
	setTimer        = user.NewProc("SetTimer")
	killTimer       = user.NewProc("KillTimer")
	post            = user.NewProc("PostMessageW")
	trackMouse      = user.NewProc("TrackMouseEvent")
	getCursorPos    = user.NewProc("GetCursorPos")
	setCapture      = user.NewProc("SetCapture")
	releaseCapture  = user.NewProc("ReleaseCapture")
	registerMessage = user.NewProc("RegisterWindowMessageW")
	registerShell   = user.NewProc("RegisterShellHookWindow")
	unregisterShell = user.NewProc("DeregisterShellHookWindow")
	hookEvent       = user.NewProc("SetWinEventHook")
	unhookEvent     = user.NewProc("UnhookWinEvent")
	windowProc      = windows.NewCallback(handleMessage)
	eventProc       = windows.NewCallback(handleEvent)
	className       = windows.StringToUTF16Ptr("DeziroMenu.TaskbarIcon")
	registered      bool
	current         *Icon // one launcher, accessed only by the owning GUI thread
)

type windowClass struct {
	size, style                        uint32
	proc                               uintptr
	classExtra, windowExtra            int32
	instance, icon, cursor, background uintptr
	menu, name                         *uint16
	smallIcon                          uintptr
}
type measurement struct {
	shell uintptr
	busy  []image.Rectangle
}

type Icon struct {
	fn                                                                      Callbacks
	hwnd, shell, locationHook, foregroundHook, taskbarCreated, shellMessage uintptr
	picture                                                                 image.Image
	position                                                                string
	bar, slot                                                               image.Rectangle
	busy                                                                    []image.Rectangle
	reading                                                                 chan measurement
	again, hover, down, dragging, fallback                                  bool
	misses                                                                  int
	start                                                                   image.Point
}

const (
	wmMeasured       = 0x8000 + 504
	locationChange   = 0x800B
	foregroundChange = 3
)

func (b *Icon) Native() bool { return b.hwnd == 0 || b.fallback }

func (b *Icon) Configure(pos string, pngBytes []byte, fn Callbacks) {
	if pos == "" || pos == "auto" {
		b.Close()
		return
	}
	if b.hwnd != 0 {
		b.fn = fn
		if b.position != pos {
			b.position = pos
			b.arrange()
		}
		return
	}
	img, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil || current != nil {
		return
	}
	var module windows.Handle
	if windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module) != nil {
		return
	}
	if !registered {
		cur, _, _ := loadCursor.Call(0, 32649) // IDC_HAND
		cl := windowClass{proc: windowProc, instance: uintptr(module), cursor: cur, name: className}
		cl.size = uint32(unsafe.Sizeof(cl))
		if ok, _, _ := registerClass.Call(uintptr(unsafe.Pointer(&cl))); ok == 0 {
			return
		}
		registered = true
	}
	const ex = 0x80000 | 0x80 | 0x08000000 | 0x8 // LAYERED | TOOLWINDOW | NOACTIVATE | TOPMOST
	title := windows.StringToUTF16Ptr(model.AppName)
	hwnd, _, _ := createWindow.Call(ex, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), 0x80000000, 0, 0, 1, 1, 0, 0, uintptr(module), 0)
	if hwnd == 0 {
		return
	}
	*b = Icon{hwnd: hwnd, fn: fn, position: pos, picture: img}
	current = b
	b.taskbarCreated, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	b.shellMessage, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("SHELLHOOK"))))
	registerShell.Call(hwnd)
	b.foregroundHook, _, _ = hookEvent.Call(foregroundChange, foregroundChange, 0, eventProc, 0, 0, 0)
	b.refresh()
}

func (b *Icon) Close() {
	if b.hwnd == 0 {
		return
	}
	current = nil
	for _, hook := range []uintptr{b.locationHook, b.foregroundHook} {
		if hook != 0 {
			unhookEvent.Call(hook)
		}
	}
	unregisterShell.Call(b.hwnd)
	killTimer.Call(b.hwnd, 1)
	killTimer.Call(b.hwnd, 2)
	destroyWindow.Call(b.hwnd)
	*b = Icon{}
}

func shellWindow() uintptr {
	h, _, _ := findWindow.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("Shell_TrayWnd"))), 0)
	return h
}
func windowRect(h uintptr) image.Rectangle {
	var r windows.Rect
	if ok, _, _ := getRect.Call(h, uintptr(unsafe.Pointer(&r))); ok == 0 {
		return image.Rectangle{}
	}
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

func (b *Icon) refresh() {
	if b.reading != nil {
		b.again = true
		return
	}
	h := shellWindow()
	if b.shell != h {
		if b.locationHook != 0 {
			unhookEvent.Call(b.locationHook)
			b.locationHook = 0
		}
		b.shell = h
		b.busy = nil
		b.misses = 0
		if h != 0 {
			var pid uint32
			if _, err := windows.GetWindowThreadProcessId(windows.HWND(h), &pid); err == nil && pid != 0 {
				b.locationHook, _, _ = hookEvent.Call(locationChange, locationChange, 0, eventProc, uintptr(pid), 0, 0)
			}
		}
	}
	if h == 0 {
		b.arrange()
		return
	}
	out := make(chan measurement, 1)
	b.reading = out
	var awareness uintptr
	if dpi := user.NewProc("GetThreadDpiAwarenessContext"); dpi.Find() == nil {
		awareness, _, _ = dpi.Call()
	}
	go func(hwnd uintptr) {
		out <- measurement{h, occupied(h, awareness)}
		post.Call(hwnd, wmMeasured, 0, 0)
	}(b.hwnd)
}

func (b *Icon) arrange() {
	b.bar = windowRect(b.shell)
	controls := 0
	for _, r := range b.busy {
		if r.Overlaps(b.bar) {
			controls++
		}
	}
	b.slot = place(b.bar, b.busy, model.TaskbarPermille(b.position))
	fallback := controls == 0 || b.slot.Empty() || !paint(b.hwnd, b.picture, b.slot, b.hover)
	changed := fallback != b.fallback
	b.fallback = fallback
	b.syncVisibility()
	if changed && b.fn.Changed != nil {
		b.fn.Changed()
	}
}

// Explorer can focus a full-screen WorkerW while activating the taskbar.
// Only a foreground application should displace the launcher button.
func shellSurface(hwnd uintptr) bool {
	var name [64]uint16
	classOf.Call(hwnd, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
	switch windows.UTF16ToString(name[:]) {
	case "WorkerW", "Progman", "Shell_TrayWnd", "Shell_SecondaryTrayWnd":
		return true
	}
	return false
}

func (b *Icon) syncVisibility() {
	if b.hwnd == 0 {
		return
	}
	on, _, _ := visible.Call(b.shell)
	w, _, _ := metrics.Call(0)
	h, _, _ := metrics.Call(1)
	screen := image.Rect(0, 0, int(w), int(h))
	fg, _, _ := foreground.Call()
	desktop, _, _ := shellDesktop.Call()
	full := fg != 0 && fg != desktop && fg != b.shell && screen.In(windowRect(fg)) && !shellSurface(fg)
	if b.fallback || on == 0 || full || b.slot.Empty() || !b.slot.In(screen) || !b.slot.In(windowRect(b.shell)) {
		showWindow.Call(b.hwnd, 0)
		return
	}
	// HWND_TOPMOST, SWP_NOACTIVATE | NOSIZE | NOMOVE | SHOWWINDOW
	setWindowPos.Call(b.hwnd, ^uintptr(0), 0, 0, 0, 0, 0x53)
}

func handleEvent(hook, event, hwnd, object, child, thread, when uintptr) uintptr {
	b := current
	if b == nil {
		return 0
	}
	switch event {
	case foregroundChange:
		b.syncVisibility()
		if hwnd == b.shell {
			setTimer.Call(b.hwnd, 2, 32, 0)
		}
	case locationChange:
		if hwnd == b.shell && int32(object) == 0 {
			// Hide while Explorer is auto-hiding, then measure once it settles.
			b.syncVisibility()
			if windowRect(b.shell) != b.bar {
				setTimer.Call(b.hwnd, 1, 200, 0)
			}
		}
	}
	return 0
}

func cursorPoint() image.Point {
	var p point
	getCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return image.Pt(int(p.x), int(p.y))
}

func handleMessage(h, msg, w, l uintptr) uintptr {
	if b := current; b != nil && h == b.hwnd {
		switch msg {
		case wmMeasured:
			select {
			case m := <-b.reading:
				b.reading = nil
				if m.shell == b.shell {
					// During an Explorer activation UI Automation can briefly
					// return an empty tree. Keep a still-valid slot for two retries.
					if len(m.busy) == 0 && !b.slot.Empty() && !b.fallback && windowRect(b.shell) == b.bar && b.misses < 2 {
						b.misses++
						b.syncVisibility()
						setTimer.Call(h, 1, 120, 0)
					} else {
						b.misses = 0
						b.busy = m.busy
						b.arrange()
					}
				}
				if b.again {
					b.again = false
					b.refresh()
				}
			default:
			}
			return 0
		case b.taskbarCreated, 0x7e, 0x1a, 0x02e0: // Explorer restart, display, settings or DPI change
			setTimer.Call(h, 1, 350, 0)
		case b.shellMessage:
			// Explorer can raise its own topmost window after foreground
			// change. Reassert Z order without an expensive UIA rescan.
			if w == 4 || w == 0x8004 {
				b.syncVisibility()
				setTimer.Call(h, 2, 32, 0)
			}
			if w == 1 || w == 2 || w == 13 {
				setTimer.Call(h, 1, 450, 0)
			} // new/removed/replaced task button
		case 0x113: // WM_TIMER, one-shot and coalesced
			if w == 2 {
				killTimer.Call(h, 2)
				b.syncVisibility()
				return 0
			}
			killTimer.Call(h, 1)
			b.refresh()
			return 0
		case 0x21:
			return 3 // MA_NOACTIVATE
		case 0x201: // WM_LBUTTONDOWN
			b.down = true
			b.start = cursorPoint()
			setCapture.Call(h)
			return 0
		case 0x200: // WM_MOUSEMOVE
			if b.down {
				p := cursorPoint()
				if d := p.Sub(b.start); b.dragging || d.X*d.X+d.Y*d.Y >= 36 {
					b.dragging = true
					r := place(b.bar, b.busy, dropPosition(b.bar, p))
					if !r.Empty() && r != b.slot {
						b.slot = r
						paint(h, b.picture, b.slot, true)
					}
				}
			}
			if !b.hover {
				b.hover = true
				track := struct {
					size, flags uint32
					hwnd        uintptr
					delay       uint32
				}{flags: 2, hwnd: h}
				track.size = uint32(unsafe.Sizeof(track))
				trackMouse.Call(uintptr(unsafe.Pointer(&track)))
				paint(h, b.picture, b.slot, true)
			}
			return 0
		case 0x2a3: // WM_MOUSELEAVE
			b.hover = false
			paint(h, b.picture, b.slot, false)
			return 0
		case 0x215: // WM_CAPTURECHANGED
			if b.down {
				b.down, b.dragging = false, false
				b.arrange()
			}
			return 0
		case 0x202: // WM_LBUTTONUP
			if !b.down {
				return 0
			}
			dragged := b.dragging
			b.down, b.dragging = false, false
			releaseCapture.Call()
			if dragged {
				b.position = "at:" + strconv.Itoa(dropPosition(b.bar, cursorPoint()))
				b.arrange()
				if b.fn.Moved != nil {
					b.fn.Moved(b.position)
				}
			} else if b.fn.Activate != nil {
				b.fn.Activate(false)
			}
			return 0
		case 0x205: // WM_RBUTTONUP
			if b.fn.Activate != nil {
				b.fn.Activate(true)
			}
			return 0
		}
	}
	r, _, _ := defaultProc.Call(h, msg, w, l)
	return r
}
