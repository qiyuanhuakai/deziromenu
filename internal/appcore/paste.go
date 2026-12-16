package appcore

import (
	"context"
	"sync"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
)

const ActionAllowPaste ActionType = "allow_snippet_paste"

type pendingPaste struct {
	caret    *desktop.PasteCaret
	target   desktop.PasteTarget
	current  func() bool
	deadline time.Time
}
type pasteState struct {
	mu      sync.Mutex
	target  desktop.PasteTarget
	pending *pendingPaste // reducer only
	cancel  context.CancelFunc
}

func (c *Core) CapturePasteTarget() {
	var target desktop.PasteTarget
	if c.latestSnap.Load().Config.Startup.AllowPaste {
		if p, ok := c.desktop.(desktop.PastePort); ok {
			target = p.CapturePasteTarget()
		}
	}
	c.paste.mu.Lock()
	c.paste.target = target
	c.paste.mu.Unlock()
}
func (c *Core) takePasteTarget() desktop.PasteTarget {
	c.paste.mu.Lock()
	defer c.paste.mu.Unlock()
	target := c.paste.target
	c.paste.target = nil
	return target
}
func (c *Core) cancelPasteLocked() {
	c.paste.pending = nil
	if c.paste.cancel != nil {
		c.paste.cancel()
		c.paste.cancel = nil
	}
}

// Triggered by the native hide acknowledgement, not by the copy request.
// Give the compositor a short period to restore focus naturally, then check
// exactly once. Losing ownership or switching targets never causes a retry.
func (c *Core) deliverPasteLocked() {
	t := c.paste.pending
	c.paste.pending = nil
	c.takePasteTarget()
	if !c.config.Startup.AllowPaste || t == nil {
		return
	}
	ctx, cancel := context.WithDeadline(c.loopCtx, t.deadline)
	c.paste.cancel = cancel
	lang := c.vm.ActiveLocale
	go func() {
		defer cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(120 * time.Millisecond):
		}
		if ctx.Err() == nil && t.current() && t.target(ctx, t.caret) {
			return
		}
		if ctx.Err() == nil {
			c.emitInternal(internalEvent{kind: evToast, toastSeverity: "info", toastMsg: i18n.T(lang, "tpl.manualPaste")})
		}
	}()
}
