package appcore

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
)

type templateReply struct {
	paste    *pendingPaste
	sheet    *LibrarySheet
	op, text string
	seq      uint64
}

func (c *Core) clearTemplateLocked() {
	c.templateSeq++
	if c.templateCancel != nil {
		c.templateCancel()
		c.templateCancel = nil
	}
	c.resolvedText = ""
	c.vm.TemplateBusy = false
}
func (c *Core) startTemplateLocked(e library.Entry, req command.Request) error {
	c.showLibraryLocked("invoke", e, "")
	c.vm.LibrarySheet.Input = req.Args
	if e.Private() && c.vm.CommandMode {
		c.vm.RawQuery = "> "
		c.recomputeQueryLocked()
	}
	// Opening the form never reads the clipboard or visits a web address.
	if e.Kind == library.Quicklink && len(e.Args) == 0 {
		text, err := e.Resolve("", nil, c.opts.Now(), nil)
		if err != nil {
			return err
		}
		c.resolvedText = text
		c.vm.LibrarySheet.Page = "resolved"
		c.vm.LibrarySheet.Preview = text
	}
	return nil
}

func (c *Core) templateActionLocked(a Action, e library.Entry) error {
	s := c.vm.LibrarySheet
	op := a.LibraryOp
	if c.vm.TemplateBusy || c.vm.LibraryBusy || c.vm.Modal != ModalLibrary || s == nil || s.Entry.ID != e.ID || s.Entry.Revision != e.Revision || e.Kind != library.Quicklink && e.Kind != library.Snippet {
		return command.ErrStale
	}
	switch op {
	case "body":
		if s.Page != "edit" || e.Kind != library.Snippet || e.ID == "" {
			return command.ErrDenied
		}
	case "expand":
		if !e.Enabled || s.Page != "invoke" {
			return command.ErrDenied
		}
		if _, err := command.ValidateArgs(e.Args, a.Input); err != nil {
			cp := *s
			cp.Error = "tpl.required"
			c.vm.LibrarySheet = &cp
			return err
		}
	case "back":
		if s.Page != "resolved" {
			return command.ErrDenied
		}
		c.clearTemplateLocked()
		cp := *s
		cp.Page = "invoke"
		cp.Preview = ""
		cp.Error = ""
		c.vm.LibrarySheet = &cp
		return nil
	case "reveal":
		if s.Page != "resolved" || !e.Private() {
			return command.ErrDenied
		}
		cp := *s
		cp.Preview = c.resolvedText
		c.vm.LibrarySheet = &cp
		return nil
	case "copy", "paste", "visit":
		if !e.Enabled || s.Page != "resolved" || c.resolvedText == "" || op == "visit" && e.Kind != library.Quicklink || op == "paste" && e.Kind != library.Snippet {
			return command.ErrDenied
		}
	default:
		return command.ErrUnsupported
	}
	text := c.resolvedText
	ctx, cancel := context.WithTimeout(c.loopCtx, 4*time.Second)
	c.templateCancel = cancel
	c.vm.TemplateBusy = true
	seq := c.templateSeq
	now := c.opts.Now()
	port, _ := c.desktop.(desktop.TextActions)
	paste, _ := c.desktop.(desktop.PastePort)
	var target desktop.PasteTarget
	if op == "paste" && paste != nil && c.config.Startup.AllowPaste && !c.vm.WindowPinned {
		target = c.takePasteTarget()
	}
	go func() {
		defer cancel()
		result := &templateReply{sheet: s, op: op, seq: seq}
		var err error
		switch op {
		case "body", "expand":
			var body string
			if e.Kind == library.Snippet {
				body, err = library.ReadBody(c.opts.Paths.StateDir, e)
			}
			if op == "body" {
				result.text = body
				break
			}
			if err == nil {
				result.text, err = e.Resolve(body, a.Input, now, func() (string, error) {
					if port == nil || ctx.Err() != nil {
						return "", library.ErrClipboard
					}
					return port.ReadPlainText(ctx, library.MaxBody)
				})
			}
		case "copy", "paste":
			if target != nil {
				var current func() bool
				current, err = paste.CopyForPaste(ctx, text, e.Private() || e.UsesClipboard)
				if err == nil && current != nil {
					result.paste = &pendingPaste{target: target, current: current, deadline: time.Now().Add(time.Second)}
				}
			} else if port == nil {
				err = command.ErrUnsupported
			} else {
				err = port.WritePlainText(ctx, text, e.Private() || e.UsesClipboard)
			}
		case "visit":
			if port == nil {
				err = command.ErrUnsupported
			} else {
				err = port.OpenWeb(ctx, text)
			}
		}
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		c.emitInternal(internalEvent{kind: evTemplate, template: result, err: err})
	}()
	return nil
}

func (c *Core) finishTemplateLocked(ev internalEvent) {
	t := ev.template
	if t.seq != c.templateSeq {
		return
	}
	c.vm.TemplateBusy = false
	c.templateCancel = nil
	if c.vm.Modal != ModalLibrary || t.sheet != c.vm.LibrarySheet {
		return
	}
	cp := *t.sheet
	cp.Error = ""
	if ev.err != nil {
		cp.Error = "tpl.failed"
		if errors.Is(ev.err, library.ErrClipboard) {
			cp.Error = "tpl.clipboardError"
		}
		c.vm.LibrarySheet = &cp
		return
	}
	switch t.op {
	case "body":
		cp.Body = t.text
		cp.BodyLoaded = true
	case "expand":
		c.resolvedText = t.text
		cp.Page = "resolved"
		if !cp.Entry.Private() {
			cp.Preview = t.text
		}
	case "copy", "visit", "paste":
		key := "tpl.copied"
		if t.op == "visit" {
			key = "tpl.opened"
		}
		if t.op == "paste" {
			key = "tpl.manualPaste"
			if t.paste != nil && c.config.Startup.AllowPaste && !c.vm.WindowPinned {
				key = "tpl.pasteTry"
				c.paste.pending = t.paste
				c.vm.PanelHideSeq++
			}
		}
		c.setToastLocked("success", i18n.T(c.vm.ActiveLocale, key))
		c.clearTemplateLocked()
		c.vm.LibrarySheet = nil
		c.vm.Modal = ModalNone
		if c.vm.CommandMode && strings.TrimSpace(c.vm.RawQuery) != "" {
			c.vm.RawQuery = "> "
			c.recomputeQueryLocked()
		}
		return
	}
	c.vm.LibrarySheet = &cp
}
