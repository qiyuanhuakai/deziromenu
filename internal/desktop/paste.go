package desktop

import "context"

// A paste target represents one control captured immediately before showing
// the launcher. It is single-use. Implementations never activate a window.
type PasteTarget func(context.Context) bool
type PastePort interface {
	CapturePasteTarget() PasteTarget
	CopyForPaste(context.Context, string, bool) (func() bool, error)
}
