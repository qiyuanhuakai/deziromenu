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

// Windows owns the event for the lifetime of this callback. Read the
// virtual key in place and do not allocate or retain a copy for each key.
func lowLevelKeyboardProc(nCode int32, wParam uintptr, kb *kbdLLHookStruct) uintptr {
	if nCode >= 0 && kb != nil {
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
				gKey, keyName := mapVKToGestureKeyAndName(kb.vkCode)
				ev := desktop.KeyEvent{
					Key:     gKey,
					KeyName: keyName,
					Down:    down,
				}
				active.recognizer.ProcessEvent(ev)
			}
		}
	}
	// CRITICAL: NEVER swallow or block normal keyboard events; always chain to CallNextHookEx!
	ret, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, uintptr(unsafe.Pointer(kb)))
	return ret
}

var functionKeyNames = [...]string{
	"F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12",
	"F13", "F14", "F15", "F16", "F17", "F18", "F19", "F20", "F21", "F22", "F23", "F24",
}

func mapVKToGestureKeyAndName(vk uint32) (desktop.GestureKey, string) {
	switch vk {
	case vkControl, vkLControl, vkRControl:
		return desktop.GestureKeyCtrl, "Ctrl"
	case vkMenu, vkLMenu, vkRMenu:
		return desktop.GestureKeyAlt, "Alt"
	case vkShift, vkLShift, vkRShift:
		return desktop.GestureKeyShift, "Shift"
	case vkLWin, vkRWin:
		return desktop.GestureKeySuper, "Super"
	case 0x1B:
		return desktop.GestureKeyOther, "Escape"
	case 0x20:
		return desktop.GestureKey("Space"), "Space"
	case 0x14:
		return desktop.GestureKey("CapsLock"), "CapsLock"
	case 0x09:
		return desktop.GestureKeyOther, "Tab"
	case 0x0D:
		return desktop.GestureKeyOther, "Enter"
	case 0x08:
		return desktop.GestureKeyOther, "Backspace"
	case 0x2E:
		return desktop.GestureKeyOther, "Delete"
	case 0x2D:
		return desktop.GestureKeyOther, "Insert"
	case 0x24:
		return desktop.GestureKeyOther, "Home"
	case 0x23:
		return desktop.GestureKeyOther, "End"
	case 0x21:
		return desktop.GestureKeyOther, "PageUp"
	case 0x22:
		return desktop.GestureKeyOther, "PageDown"
	case 0x25:
		return desktop.GestureKeyOther, "Left"
	case 0x26:
		return desktop.GestureKeyOther, "Up"
	case 0x27:
		return desktop.GestureKeyOther, "Right"
	case 0x28:
		return desktop.GestureKeyOther, "Down"
	}
	if vk >= 0x70 && vk <= 0x87 { // F1..F24
		name := functionKeyNames[vk-0x70]
		return desktop.GestureKey(name), name
	}
	const digits, letters = "0123456789", "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if vk >= '0' && vk <= '9' {
		i := vk - '0'
		return desktop.GestureKeyOther, digits[i : i+1]
	}
	if vk >= 'A' && vk <= 'Z' {
		i := vk - 'A'
		return desktop.GestureKeyOther, letters[i : i+1]
	}
	return desktop.GestureKeyOther, ""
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
