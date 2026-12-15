package windows

import (
	"context"
	"os"
	"strings"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"golang.org/x/sys/windows"
)

var (
	pasteMessage     = user32.NewProc("SendMessageTimeoutW")
	pasteWindowStyle = user32.NewProc("GetWindowLongW")
)

type textTarget struct {
	window, edit windows.HWND
	pid, tid     uint32
}

func currentEdit() textTarget {
	var out textTarget
	var g windows.GUIThreadInfo
	g.Size = uint32(unsafe.Sizeof(g))
	if windows.GetGUIThreadInfo(0, &g) != nil || g.Active == 0 || g.Focus == 0 || g.Flags != 0 && g.Flags != 1 {
		return out
	}
	var pid, owner uint32
	tid, err := windows.GetWindowThreadProcessId(g.Focus, &pid)
	if err != nil || tid == 0 || pid == 0 || pid == uint32(os.Getpid()) {
		return out
	}
	if _, err := windows.GetWindowThreadProcessId(g.Active, &owner); err != nil || pid != owner {
		return out
	}
	var class [128]uint16
	if n, _ := windows.GetClassName(g.Focus, &class[0], int32(len(class))); n < 1 {
		return out
	}
	name := strings.ToLower(windows.UTF16ToString(class[:]))
	switch name {
	case "edit", "richedit20w", "richedit50w", "richeditd2dpt":
	default:
		return out
	}
	style, _, _ := pasteWindowStyle.Call(uintptr(g.Focus), ^uintptr(15))
	// ES_PASSWORD or ES_READONLY
	if style == 0 || style&0x820 != 0 {
		return out
	}
	return textTarget{g.Active, g.Focus, pid, tid}
}
func (p *Port) CapturePasteTarget() desktop.PasteTarget {
	original := currentEdit()
	if original.edit == 0 {
		return nil
	}
	return func(ctx context.Context) bool {
		if ctx.Err() != nil || original != currentEdit() {
			return false
		}
		var result uintptr
		// Address only the verified edit control. No keyboard injection or focus change.
		ok, _, _ := pasteMessage.Call(uintptr(original.edit), 0x302, 0, 0, 0x02|0x20, 180, uintptr(unsafe.Pointer(&result)))
		return ok != 0
	}
}
