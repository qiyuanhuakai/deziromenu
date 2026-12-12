//go:build windows

package windows

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
)

const (
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmKeyUp      = 0x0101
	wmSysKeyDown = 0x0104
	wmSysKeyUp   = 0x0105
	wmQuit       = 0x0012

	vkControl  = 0x11
	vkLControl = 0xA2
	vkRControl = 0xA3
	vkMenu     = 0x12
	vkLMenu    = 0xA4
	vkRMenu    = 0xA5
	vkShift    = 0x10
	vkLShift   = 0xA0
	vkRShift   = 0xA1
	vkLWin     = 0x5B
	vkRWin     = 0x5C
)

var (
	procSetWindowsHookExW   = user32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = user32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = user32.NewProc("CallNextHookEx")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procPostThreadMessageW  = user32.NewProc("PostThreadMessageW")
	procGetCurrentThreadId  = kernel32.NewProc("GetCurrentThreadId")
)

type kbdLLHookStruct struct {
	vkCode      uint32
	scanCode    uint32
	flags       uint32
	time        uint32
	dwExtraInfo uintptr
}

type win32Point struct {
	x int32
	y int32
}

type win32Msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      win32Point
}

// Active low-level keyboard hook singleton dispatcher (Win32 WH_KEYBOARD_LL callbacks
// do not carry a user-data pointer, so we dispatch to the active hook instance).
var (
	llHookGlobalMu sync.RWMutex
	llHookActive   *keyboardHook
	llHookProcOnce sync.Once
	llHookCallback uintptr
)

type keyboardHook struct {
	recognizer *desktop.GestureRecognizer

	mu       sync.Mutex
	running  bool
	threadID uint32
	doneCh   chan struct{}
}

func newKeyboardHook(rec *desktop.GestureRecognizer) *keyboardHook {
	return &keyboardHook{recognizer: rec}
}

func getLLHookCallback() uintptr {
	llHookProcOnce.Do(func() {
		llHookCallback = syscall.NewCallback(lowLevelKeyboardProc)
	})
	return llHookCallback
}

func lowLevelKeyboardProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && lParam != 0 {
		var kb kbdLLHookStruct
		procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&kb)), lParam, unsafe.Sizeof(kb))

		var down bool
		var isKeyEvent bool
		switch wParam {
		case wmKeyDown, wmSysKeyDown:
			down = true
			isKeyEvent = true
		case wmKeyUp, wmSysKeyUp:
			down = false
			isKeyEvent = true
		}

		if isKeyEvent {
			llHookGlobalMu.RLock()
			active := llHookActive
			llHookGlobalMu.RUnlock()
			if active != nil && active.recognizer != nil {
				ev := desktop.KeyEvent{
					Key:  mapVKToGestureKey(kb.vkCode),
					Down: down,
					At:   time.Now(),
				}
				active.recognizer.ProcessEvent(ev)
			}
		}
	}
	// CRITICAL: NEVER swallow or block normal keyboard events; always chain to CallNextHookEx!
	ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
	return ret
}

func mapVKToGestureKey(vk uint32) desktop.GestureKey {
	switch vk {
	case vkControl, vkLControl, vkRControl:
		return desktop.GestureKeyCtrl
	case vkMenu, vkLMenu, vkRMenu:
		return desktop.GestureKeyAlt
	case vkShift, vkLShift, vkRShift:
		return desktop.GestureKeyShift
	case vkLWin, vkRWin:
		return desktop.GestureKeySuper
	default:
		return desktop.GestureKeyOther
	}
}

// Start installs the WH_KEYBOARD_LL hook on a dedicated OS-locked message-loop goroutine.
func (h *keyboardHook) Start() error {
	h.mu.Lock()
	if h.running {
		h.mu.Unlock()
		return nil
	}
	readyCh := make(chan error, 1)
	doneCh := make(chan struct{})
	h.doneCh = doneCh
	h.mu.Unlock()

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(doneCh)

		tid, _, _ := procGetCurrentThreadId.Call()

		llHookGlobalMu.Lock()
		llHookActive = h
		llHookGlobalMu.Unlock()

		hhook, _, err := procSetWindowsHookExW.Call(whKeyboardLL, getLLHookCallback(), 0, 0)
		if hhook == 0 {
			llHookGlobalMu.Lock()
			if llHookActive == h {
				llHookActive = nil
			}
			llHookGlobalMu.Unlock()
			readyCh <- fmt.Errorf("SetWindowsHookExW(WH_KEYBOARD_LL) failed: %w", err)
			return
		}

		h.mu.Lock()
		h.running = true
		h.threadID = uint32(tid)
		h.mu.Unlock()
		readyCh <- nil

		var msg win32Msg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
		}

		procUnhookWindowsHookEx.Call(hhook)
		llHookGlobalMu.Lock()
		if llHookActive == h {
			llHookActive = nil
		}
		llHookGlobalMu.Unlock()

		h.mu.Lock()
		h.running = false
		h.threadID = 0
		h.mu.Unlock()
	}()

	return <-readyCh
}

// Stop posts WM_QUIT to the hook thread and waits cleanly for UnhookWindowsHookEx.
func (h *keyboardHook) Stop() {
	h.mu.Lock()
	if !h.running || h.threadID == 0 {
		h.mu.Unlock()
		return
	}
	tid := h.threadID
	doneCh := h.doneCh
	h.mu.Unlock()

	procPostThreadMessageW.Call(uintptr(tid), wmQuit, 0, 0)
	if doneCh != nil {
		select {
		case <-doneCh:
		case <-time.After(2 * time.Second):
		}
	}
}
