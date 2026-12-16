package desktop

import "context"

// PasteCaret is used only for an explicit, verified paste. The split is
// before encoding the control's native newline and UTF-16 units.
type PasteCaret struct{ Before, After string }

// A paste target represents one control captured immediately before showing
// the launcher. It is single-use. Implementations never activate a window.
type PasteTarget func(context.Context, *PasteCaret) bool
type PastePort interface {
	CapturePasteTarget() PasteTarget
	CopyForPaste(context.Context, string, bool) (func() bool, error)
}
