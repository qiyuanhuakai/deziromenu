package windows

import (
	"context"
	"os"
	"strings"
	"unicode/utf16"
	"unsafe"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"golang.org/x/sys/windows"
)

var (
	pasteMessage     = user32.NewProc("SendMessageTimeoutW")
	pasteWindowStyle = user32.NewProc("GetWindowLongW")
)

type textTarget struct {
	rich         bool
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
	return textTarget{rich: name != "edit", window: g.Active, edit: g.Focus, pid: pid, tid: tid}
}
func (p *Port) CapturePasteTarget() desktop.PasteTarget {
	original := currentEdit()
	if original.edit == 0 {
		return nil
	}
	return func(ctx context.Context, caret *desktop.PasteCaret) bool {
		send := func(msg, w, l uintptr) (uint32, bool) {
			if ctx.Err() != nil || original != currentEdit() {
				return 0, false
			}
			var result uintptr
			ok, _, _ := pasteMessage.Call(uintptr(original.edit), msg, w, l, 0x02|0x20, 180, uintptr(unsafe.Pointer(&result)))
			return uint32(result), ok != 0
		}
		const wmPaste, emGetSel, emSetSel = 0x302, 0xb0, 0xb1
		var start uint32
		var known bool
		if caret != nil {
			start, known = send(emGetSel, 0, 0)
			known = known && start != 0xffffffff
			start &= 0xffff
		}
		// Address only the verified control. Never send synthetic keys,
		// change focus or retry the paste if adjustment is unsupported.
		if _, ok := send(wmPaste, 0, 0); !ok {
			return false
		}
		if known {
			if end, ok := send(emGetSel, 0, 0); ok {
				if pos, ok := pasteInsertionPoint(original.rich, caret, start, end); ok {
					send(emSetSel, pos, pos)
				}
			}
		}
		return true
	}
}

func pasteInsertionPoint(rich bool, caret *desktop.PasteCaret, start, end uint32) (uintptr, bool) {
	// EM_GETSEL packs two 16-bit offsets. Longer edits, partial pastes,
	// controls that transform text or changed selections keep their caret.
	if caret == nil || end == 0xffffffff || end>>16 != end&0xffff {
		return 0, false
	}
	units := func(text string) uint32 {
		n := 0
		text = strings.ReplaceAll(text, "\r\n", "\n")
		for _, r := range text {
			n += utf16.RuneLen(r)
			if !rich && r == '\n' {
				n++
			}
		}
		return uint32(n)
	}
	pos := start + units(caret.Before)
	return uintptr(pos), pos+units(caret.After) == end&0xffff
}
