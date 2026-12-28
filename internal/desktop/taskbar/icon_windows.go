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
	user              = windows.NewLazySystemDLL("user32.dll")
	registerClass     = user.NewProc("RegisterClassExW")
	loadCursor        = user.NewProc("LoadCursorW")
	createWindow      = user.NewProc("CreateWindowExW")
	destroyWindow     = user.NewProc("DestroyWindow")
	showWindow        = user.NewProc("ShowWindow")
	setWindowPos      = user.NewProc("SetWindowPos")
	defaultProc       = user.NewProc("DefWindowProcW")
	findWindow        = user.NewProc("FindWindowW")
	getRect           = user.NewProc("GetWindowRect")
	visible           = user.NewProc("IsWindowVisible")
	shellDesktop      = user.NewProc("GetShellWindow")
	classOf           = user.NewProc("GetClassNameW")
	foreground        = user.NewProc("GetForegroundWindow")
	findNext          = user.NewProc("FindWindowExW")
	monitorFromWindow = user.NewProc("MonitorFromWindow")
	getMonitorInfo    = user.NewProc("GetMonitorInfoW")
	setTimer          = user.NewProc("SetTimer")
	killTimer         = user.NewProc("KillTimer")
	post              = user.NewProc("PostMessageW")
	trackMouse        = user.NewProc("TrackMouseEvent")
	getCursorPos      = user.NewProc("GetCursorPos")
	setCapture        = user.NewProc("SetCapture")
	releaseCapture    = user.NewProc("ReleaseCapture")
	registerMessage   = user.NewProc("RegisterWindowMessageW")
	registerShell     = user.NewProc("RegisterShellHookWindow")
	unregisterShell   = user.NewProc("DeregisterShellHookWindow")
	hookEvent         = user.NewProc("SetWinEventHook")
	unhookEvent       = user.NewProc("UnhookWinEvent")
	windowProc        = windows.NewCallback(handleMessage)
	eventProc         uintptr
	className         = windows.StringToUTF16Ptr("DeziroMenu.TaskbarIcon")
	registered        bool
	current           *Icon // one launcher, accessed only by the owning GUI thread
)

func init() { eventProc = windows.NewCallback(handleEvent) }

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
	shellChanges                                                            shellChanges
	secondary                                                               map[uintptr]*Icon // keyed by Explorer taskbar HWND, owned by the primary icon
	activeHook, activeWindow                                                uintptr
	fn                                                                      Callbacks
	hwnd, shell, locationHook, foregroundHook, taskbarCreated, shellMessage uintptr
	picture                                                                 image.Image
	position                                                                string
	bar, slot                                                               image.Rectangle
	busy                                                                    []image.Rectangle
	reading                                                                 chan measurement
	again, hover, down, dragging, fallback, syncPending                     bool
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
		for _, other := range b.secondary {
			other.fn = fn
			if other.position != pos {
				other.position = pos
				other.arrange()
			}
		}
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
	hwnd := newButton(module)
	if hwnd == 0 {
		return
	}
	*b = Icon{hwnd: hwnd, fn: fn, position: pos, picture: img, secondary: make(map[uintptr]*Icon)}
	current = b
	b.taskbarCreated, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	b.shellMessage, _, _ = registerMessage.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("SHELLHOOK"))))
	registerShell.Call(hwnd)
	b.foregroundHook, _, _ = hookEvent.Call(foregroundChange, foregroundChange, 0, eventProc, 0, 0, 0)
	b.refresh()
	fg, _, _ := foreground.Call()
	handleEvent(0, foregroundChange, fg, 0, 0, 0, 0)
}

func newButton(module windows.Handle) uintptr {
	const ex = 0x80000 | 0x80 | 0x08000000 | 0x8 // LAYERED | TOOLWINDOW | NOACTIVATE | TOPMOST
	title := windows.StringToUTF16Ptr(model.AppName)
	hwnd, _, _ := createWindow.Call(ex, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(title)), 0x80000000, 0, 0, 1, 1, 0, 0, uintptr(module), 0)
	return hwnd
}

// Explorer creates and destroys secondary taskbars independently of the
// primary one. Keep one lightweight layered window per existing taskbar.
func (b *Icon) refresh() {
	if b != current {
		b.measure(b.shell)
		return
	}
	b.measure(shellWindow())
	class := windows.StringToUTF16Ptr("Shell_SecondaryTrayWnd")
	seen := make(map[uintptr]bool)
	var module windows.Handle
	var h uintptr
	for {
		h, _, _ = findNext.Call(0, h, uintptr(unsafe.Pointer(class)), 0)
		if h == 0 || seen[h] {
			break
		}
		seen[h] = true
		other := b.secondary[h]
		if other == nil {
			if windows.GetModuleHandleEx(windows.GET_MODULE_HANDLE_EX_FLAG_UNCHANGED_REFCOUNT, nil, &module) != nil {
				continue
			}
			hwnd := newButton(module)
			if hwnd == 0 {
				continue
			}
			other = &Icon{hwnd: hwnd, picture: b.picture, position: b.position, fn: b.fn}
			b.secondary[h] = other
		}
		other.measure(h)
	}
	for shell, other := range b.secondary {
		if !seen[shell] {
			delete(b.secondary, shell)
			other.destroy()
		}
	}
}

func (b *Icon) syncAll() {
	b.syncVisibility()
	for _, other := range b.secondary {
		other.syncVisibility()
	}
}

func (b *Icon) Close() {
	if b.hwnd == 0 {
		return
	}
	current = nil
	for _, other := range b.secondary {
		other.destroy()
	}
	unregisterShell.Call(b.hwnd)
	b.destroy()
}

func (b *Icon) destroy() {
	for _, hook := range []uintptr{b.locationHook, b.foregroundHook, b.activeHook} {
		if hook != 0 {
			unhookEvent.Call(hook)
		}
	}
	killTimer.Call(b.hwnd, 1)
	killTimer.Call(b.hwnd, 2)
	killTimer.Call(b.hwnd, 3)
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

func (b *Icon) measuring() bool {
	for _, other := range b.secondary {
		if other.reading != nil {
			return true
		}
	}
	return b.reading != nil
}

func (b *Icon) measure(h uintptr) {
	if b.reading != nil {
		b.again = true
		return
	}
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
			// Explorer also hosts folder windows. Restrict callbacks to this
			// taskbar's owner thread, including independently owned other bars.
			if thread, err := windows.GetWindowThreadProcessId(windows.HWND(h), &pid); err == nil && pid != 0 && thread != 0 {
				b.locationHook, _, _ = hookEvent.Call(locationChange, locationChange, 0, eventProc, uintptr(pid), uintptr(thread), 0)
			}
		}
	}
	if h == 0 {
		if b.misses < 4 {
			b.misses++
			setTimer.Call(b.hwnd, 1, 1500, 0)
		}
		b.arrange()
		return
	}
	// A scan started for another reason may observe a pending button.
	// Its removal must refresh the layout even if the button was short-lived.
	if current != nil {
		current.shellChanges.scanning()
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
	prev := b.slot
	b.bar = windowRect(b.shell)
	b.slot = place(b.bar, b.busy, model.TaskbarPermille(b.position))
	fallback := !hasControls(b.busy, b.bar) || b.slot.Empty()
	// A shell notification often leaves the icon untouched. Reuse the
	// layered bitmap instead of uploading it on every event.
	if !fallback && (b.fallback || prev != b.slot) {
		fallback = !paint(b.hwnd, b.picture, b.slot, b.hover)
	}
	changed := fallback != b.fallback
	b.fallback = fallback
	b.syncVisibility()
	if changed && b == current {
		for _, other := range b.secondary {
			other.syncVisibility()
		}
	}
	if changed && b == current && b.fn.Changed != nil {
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

func monitorBounds(shell uintptr) image.Rectangle {
	mon, _, _ := monitorFromWindow.Call(shell, 2)
	var info struct {
		size         uint32
		screen, work windows.Rect
		flags        uint32
	}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, _ := getMonitorInfo.Call(mon, uintptr(unsafe.Pointer(&info))); ok == 0 {
		return image.Rectangle{}
	}
	r := info.screen
	return image.Rect(int(r.Left), int(r.Top), int(r.Right), int(r.Bottom))
}

func (b *Icon) syncVisibility() {
	if b.hwnd == 0 {
		return
	}
	on, _, _ := visible.Call(b.shell)
	screen := monitorBounds(b.shell)
	fg, _, _ := foreground.Call()
	desktop, _, _ := shellDesktop.Call()
	full := fg != 0 && fg != desktop && fg != b.shell && screen.In(windowRect(fg)) && !shellSurface(fg)
	if b.fallback || current == nil || current.fallback || on == 0 || full || !slotVisible(screen, windowRect(b.shell), b.slot) {
		showWindow.Call(b.hwnd, 0)
		return
	}
	// HWND_TOPMOST, SWP_NOACTIVATE | NOSIZE | NOMOVE | SHOWWINDOW
	setWindowPos.Call(b.hwnd, ^uintptr(0), 0, 0, 0, 0, 0x53)
}

// Both the foreground hook and the shell often announce the same change.
// Keep the immediate Z-order repair and one trailing check, even while a
// window is being dragged and keeps delivering location notifications.
func (b *Icon) scheduleVisibilitySync() {
	if !b.syncPending {
		id, _, _ := setTimer.Call(b.hwnd, 2, 48, 0)
		b.syncPending = id != 0
	}
}

func handleEvent(hook, event, hwnd, object, child, thread, when uintptr) uintptr {
	b := current
	if b == nil {
		return 0
	}
	switch event {
	case foregroundChange:
		// A fullscreen window can move to another monitor without
		// activation. Follow its owning thread, not every window and
		// background UI thread in the foreground process.
		if hwnd != b.activeWindow || b.activeHook == 0 {
			if b.activeHook != 0 {
				unhookEvent.Call(b.activeHook)
				b.activeHook = 0
			}
			b.activeWindow = hwnd
			if hwnd != 0 && !shellSurface(hwnd) {
				var pid uint32
				if thread, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), &pid); err == nil && pid != 0 && thread != 0 {
					b.activeHook, _, _ = hookEvent.Call(locationChange, locationChange, 0, eventProc, uintptr(pid), uintptr(thread), 0)
				}
			}
		}
		b.syncAll()
		b.scheduleVisibilitySync()
	case locationChange:
		if int32(object) != 0 || child != 0 || hwnd == 0 {
			return 0
		}
		if hwnd == b.activeWindow && hook == b.activeHook {
			b.scheduleVisibilitySync()
		}
		target := b
		if hwnd != b.shell {
			target = b.secondary[hwnd]
		}
		if target != nil && (hook == target.locationHook || hook == 0) {
			target.syncVisibility()
			if windowRect(hwnd) != target.bar {
				setTimer.Call(b.hwnd, 1, 160, 0)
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

// A short-lived window often closes before Explorer has finished adding
// its button. Pair only creates and destroys in this pending burst. Losing
// an older button or a replacement always requires fresh geometry.
type shellChanges struct {
	newWindows map[uintptr]bool
	dirty      bool
}

func (s *shellChanges) scanning() {
	if len(s.newWindows) > 0 {
		s.newWindows = nil
		s.dirty = true
	}
}

func (s *shellChanges) observe(event, hwnd uintptr) bool {
	switch {
	case s.dirty:
		return true
	case event == 1 && hwnd != 0 && len(s.newWindows) < 64:
		if s.newWindows == nil {
			s.newWindows = make(map[uintptr]bool)
		}
		s.newWindows[hwnd] = true
	case event == 2 && s.newWindows[hwnd]:
		delete(s.newWindows, hwnd)
	default:
		s.dirty = true
		s.newWindows = nil
	}
	return s.dirty || len(s.newWindows) != 0
}

func handleMessage(h, msg, w, l uintptr) uintptr {
	b := current
	if b != nil && b.hwnd != h {
		for _, other := range b.secondary {
			if other.hwnd == h {
				b = other
				break
			}
		}
	}
	if b != nil && h == b.hwnd {
		switch msg {
		case wmMeasured:
			select {
			case m := <-b.reading:
				b.reading = nil
				if m.shell == b.shell && (b != current || b.shell == shellWindow()) {
					// During an Explorer activation UI Automation can briefly
					// return stale coordinates or an empty tree. Retry after layout settles.
					if !hasControls(m.busy, windowRect(b.shell)) && b.misses < 3 && !b.fallback {
						b.misses++
						b.syncVisibility()
						setTimer.Call(h, 1, 120, 0)
					} else {
						b.busy = m.busy
						b.arrange()
						if hasControls(b.busy, b.bar) {
							b.misses = 0
						} else if b.misses < 5 && !b.bar.Empty() && b.bar.In(monitorBounds(b.shell)) {
							b.misses++
							// Reconnect after Explorer or a display has taken longer to initialize.
							setTimer.Call(h, 1, 5000, 0)
						}
					}
				}
				if b.again {
					b.again = false
					b.refresh()
				} else if m.shell != 0 && b.fn.Measured != nil {
					b.fn.Measured()
				}
			default:
			}
			return 0
		case current.taskbarCreated, 0x7e, 0x1a, 0x02e0: // Explorer restart, display, settings or DPI change
			b.misses = 0
			setTimer.Call(current.hwnd, 1, 350, 0)
		case current.shellMessage:
			// Explorer can raise its own topmost window after foreground
			// change. Reassert Z order without an expensive UIA rescan.
			if w == 4 || w == 0x8004 {
				b.syncAll()
				b.scheduleVisibilitySync()
			}
			if w == 1 || w == 2 || w == 13 {
				// Separate timer: a matched pair must never cancel a DPI,
				// monitor, accessibility retry or Explorer restart refresh.
				if b.shellChanges.observe(w, l) {
					if current.measuring() {
						b.shellChanges.scanning()
					}
					setTimer.Call(h, 3, 450, 0)
				} else {
					killTimer.Call(h, 3)
				}
			}
		case 0x113: // WM_TIMER, one-shot and coalesced
			if w == 2 {
				killTimer.Call(h, 2)
				b.syncPending = false
				b.syncAll()
				return 0
			}
			if w == 3 {
				killTimer.Call(h, 3)
				changed := b.shellChanges.dirty || len(b.shellChanges.newWindows) > 0
				b.shellChanges = shellChanges{}
				if changed {
					b.refresh()
				}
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
				if current.position != b.position {
					current.position = b.position
					current.arrange()
				}
				for _, other := range current.secondary {
					if other.position != b.position {
						other.position = b.position
						other.arrange()
					}
				}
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
