package appcore

import (
	"context"
	"errors"
	"maps"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
)

type templateReply struct {
	search     *library.BodySearch
	paste      *pendingPaste
	sheet      *LibrarySheet
	slots      []command.Arg
	input      map[string]any
	caret      int
	op, text   string
	seq        uint64
	usageEpoch uint64
}

func (c *Core) clearTemplateLocked() {
	c.templateSeq++
	if c.templateCancel != nil {
		c.templateCancel()
		c.templateCancel = nil
	}
	c.resolvedText = ""
	c.resolvedCaret = -1
	c.vm.TemplateBusy = false
}

// Share the lifetime of template work so hiding, changing pages or
// closing the dialog cancels the scan and discards late results.
func (c *Core) searchSnippetBodiesLocked(a Action) error {
	vm := &c.vm
	s := vm.LibrarySheet
	if !vm.ownsLibrarySheet(a.LibraryFrom) || s.Page != "list" {
		return command.ErrStale
	}
	if vm.LibraryBusy || vm.TemplateBusy {
		return command.ErrLimit
	}
	if strings.TrimSpace(a.Query) == "" || !command.ValidText(a.Query, 512) {
		return command.ErrInvalid
	}
	c.clearTemplateLocked()
	ctx, cancel := context.WithTimeout(c.loopCtx, 5*time.Second)
	c.templateCancel = cancel
	vm.TemplateBusy = true
	catalog, seq := vm.Library, c.templateSeq
	go func() {
		defer cancel()
		found, err := catalog.SearchBodies(ctx, c.opts.Paths.StateDir, a.Query)
		c.emitInternal(internalEvent{kind: evTemplate, template: &templateReply{op: "search_bodies", sheet: s, search: found, seq: seq}, err: err})
	}()
	return nil
}

func (c *Core) startTemplateLocked(e library.Entry, req command.Request) error {
	c.showLibraryLocked("invoke", e, "")
	c.vm.LibrarySheet.Input = req.Args
	if e.Private() && c.vm.CommandMode {
		c.vm.RawQuery = "> "
		c.recomputeQueryLocked()
	}
	// Opening the form never reads the clipboard or visits a web address.
	if e.Kind == library.Snippet && !e.Private() {
		if e.HasSlots() {
			return c.templateActionLocked(Action{LibraryOp: "slots"}, e)
		}
		if len(e.Args) == 0 && !e.UsesClipboard {
			return c.templateActionLocked(Action{LibraryOp: "expand"}, e)
		}
	}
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
	case "slots":
		if !e.Enabled || s.Page != "invoke" || !e.HasSlots() || len(s.SlotFields) != 0 {
			return command.ErrDenied
		}
	case "body":
		if s.Page != "edit" || e.Kind != library.Snippet || e.ID == "" {
			return command.ErrDenied
		}
	case "expand":
		if !e.Enabled || s.Page != "invoke" {
			return command.ErrDenied
		}
		fields := e.Args
		if e.HasSlots() {
			if len(s.SlotFields) == 0 {
				return command.ErrDenied
			}
			fields = s.SlotFields
		}
		if _, err := command.ValidateArgs(fields, a.Input); err != nil {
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
	text, caret := c.resolvedText, c.resolvedCaret
	ctx, cancel := context.WithTimeout(c.loopCtx, 4*time.Second)
	c.templateCancel = cancel
	c.vm.TemplateBusy = true
	seq := c.templateSeq
	now := c.opts.Now()
	var usageEpoch uint64
	if op == "visit" && e.RecordHistory && !e.Private() && c.config.History.Enabled && !c.vm.Incognito {
		usageEpoch = c.history.Epoch()
	}
	port, _ := c.desktop.(desktop.TextActions)
	paste, _ := c.desktop.(desktop.PastePort)
	var target desktop.PasteTarget
	if op == "paste" && paste != nil && c.config.Startup.AllowPaste && !c.vm.WindowPinned {
		target = c.takePasteTarget()
	}
	go func() {
		defer cancel()
		result := &templateReply{sheet: s, op: op, seq: seq, usageEpoch: usageEpoch}
		var err error
		switch op {
		case "body", "expand", "slots":
			var body string
			if e.Kind == library.Snippet {
				body, err = library.ReadBody(c.opts.Paths.StateDir, e)
			}
			if op == "body" {
				result.text = body
				break
			}
			if err != nil {
				break
			}
			if op == "slots" {
				result.slots, err = e.SlotFields(body)
				break
			}
			result.input = maps.Clone(a.Input)
			result.caret = -1
			if e.Kind == library.Quicklink {
				result.text, err = e.Resolve("", a.Input, now, nil)
			} else {
				var expanded library.Expansion
				expanded, err = e.ExpandSnippet(body, a.Input, now, func() (string, error) {
					if !e.UsesClipboard || port == nil || ctx.Err() != nil {
						return "", library.ErrClipboard
					}
					return port.ReadPlainText(ctx, library.MaxBody)
				})
				result.text, result.caret = expanded.Text, expanded.Caret
				if err == nil && result.text == "" {
					err = command.ErrInvalid
				}
			}
		case "copy", "paste":
			if target != nil {
				var current func() bool
				current, err = paste.CopyForPaste(ctx, text, e.Private() || e.UsesClipboard)
				if err == nil && current != nil {
					result.paste = &pendingPaste{target: target, current: current, deadline: time.Now().Add(time.Second)}
					if caret >= 0 && caret < len(text) {
						result.paste.caret = &desktop.PasteCaret{Before: text[:caret], After: text[caret:]}
					}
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
	if !c.vm.ownsLibrarySheet(t.sheet) {
		return
	}
	cp := *t.sheet
	cp.Error = ""
	if t.op == "search_bodies" {
		cp.BodySearch = t.search
		if ev.err != nil {
			cp.Error = "tpl.bodyFailed"
		}
		c.vm.LibrarySheet = &cp
		return
	}
	if ev.err != nil {
		cp.Error = "tpl.failed"
		if errors.Is(ev.err, library.ErrClipboard) {
			cp.Error = "tpl.clipboardError"
		}
		c.vm.LibrarySheet = &cp
		return
	}
	switch t.op {
	case "slots":
		cp.SlotFields = t.slots
	case "body":
		cp.Body = t.text
		cp.BodyLoaded = true
	case "expand":
		c.resolvedText, c.resolvedCaret = t.text, t.caret
		cp.Input = t.input
		cp.Page = "resolved"
		if !cp.Entry.Private() {
			cp.Preview = t.text
		}
	case "copy", "visit", "paste":
		key := "tpl.copied"
		if t.op == "visit" {
			key = "tpl.opened"
			if t.usageEpoch != 0 && c.config.History.Enabled && !c.vm.Incognito {
				// Store only the local entry ID and the bounded usage counter.
				// Never send a URL, title or argument through query history.
				_, _ = c.history.RecordUsage(t.usageEpoch, "quicklink:"+cp.Entry.ID, c.opts.Now())
			}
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
