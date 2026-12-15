//go:build windows

package windows

var (
	procGetFocus                 = user32.NewProc("GetFocus")
	procIsChild                  = user32.NewProc("IsChild")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procAttachThreadInput        = user32.NewProc("AttachThreadInput")
	procIsIconic                 = user32.NewProc("IsIconic")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procSetActiveWindow          = user32.NewProc("SetActiveWindow")
	procSetFocus                 = user32.NewProc("SetFocus")
)

// ForceForegroundWindow raises hwnd reliably to the front of normal windows on Windows 11
// even when triggered by a global hotkey, tray click, or second-instance IPC signal (v0.1.6).
// When keepTopmost is false, the temporary HWND_TOPMOST lift is immediately cleared to HWND_NOTOPMOST
// so the window stays on top right now without permanently locking above future windows.
func ForceForegroundWindow(hwnd uintptr, keepTopmost bool) {
	if hwnd == 0 {
		return
	}
	const (
		asfwAny       = ^uintptr(0) // ASFW_ANY (-1)
		hwndTopmost   = ^uintptr(0) // HWND_TOPMOST (-1)
		hwndNoTopmost = ^uintptr(1) // HWND_NOTOPMOST (-2)
		swShow        = 5
		swRestore     = 9
		swpNoSize     = 0x0001
		swpNoMove     = 0x0002
		swpShowWindow = 0x0040
	)

	_, _, _ = procAllowSetForegroundWindow.Call(asfwAny)

	fgHwnd, _, _ := procGetForegroundWindow.Call()
	curTid, _, _ := procGetCurrentThreadId.Call()
	if fgHwnd != 0 && fgHwnd != hwnd {
		fgTid, _, _ := procGetWindowThreadProcessId.Call(fgHwnd, 0)
		if fgTid != 0 && fgTid != curTid {
			attached, _, _ := procAttachThreadInput.Call(fgTid, curTid, 1)
			if attached != 0 {
				defer procAttachThreadInput.Call(fgTid, curTid, 0)
			}
		}
	}

	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
	}

	flags := uintptr(swpNoMove | swpNoSize | swpShowWindow)
	_, _, _ = procSetWindowPos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, flags)
	if !keepTopmost {
		_, _, _ = procSetWindowPos.Call(hwnd, hwndNoTopmost, 0, 0, 0, 0, flags)
	}
	_, _, _ = procBringWindowToTop.Call(hwnd)
	_, _, _ = procSetForegroundWindow.Call(hwnd)
	_, _, _ = procSetActiveWindow.Call(hwnd)
	_, _, _ = procSetFocus.Call(hwnd)
}

// BringWindowToFront implements desktop.DesktopPort on Windows 11.
func (p *Port) BringWindowToFront(nativeHandle uintptr, keepTopmost bool) {
	ForceForegroundWindow(nativeHandle, keepTopmost)
}

// ReleaseHiddenFocus runs on the panel's UI thread after Hide or Minimize.
// If Windows has no next focus target, the retained text field can keep
// blinking for 30 seconds. Only relinquish focus within this hidden panel.
// A dialog or another window may already have received it.
func (p *Port) ReleaseHiddenFocus(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	focus, _, _ := procGetFocus.Call()
	if focus == 0 {
		return
	}
	if focus != hwnd {
		if child, _, _ := procIsChild.Call(hwnd, focus); child == 0 {
			return
		}
	}
	if visible, _, _ := procIsWindowVisible.Call(hwnd); visible != 0 {
		if minimized, _, _ := procIsIconic.Call(hwnd); minimized == 0 {
			return
		}
	}
	procSetFocus.Call(0)
}
