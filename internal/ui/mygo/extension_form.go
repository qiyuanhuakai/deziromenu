package mygoui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func stableExtensionPage(s *appcore.ExtensionSheet) bool {
	switch s.Page {
	case "query", "invoke", "settings", "source", "edit", "workspace":
		return true
	case "result":
		return s.Result.Type == "form"
	}
	return false
}

func (d *extensionDraft) navigate(s *appcore.ExtensionSheet) *extensionDraft {
	// Retain only a live parent chain. Closing the modal or hiding the
	// window discards drafts, including any unrevealed sensitive values.
	for prior := d; prior != nil; prior = prior.parent {
		if prior.id == s.ID {
			return prior
		}
	}
	next := newExtensionDraft(s)
	if d != nil && d.id == s.ParentID() {
		next.parent = d
	}
	return next
}
func (d *extensionDraft) scroll(key string) *ui.ScrollState {
	if d == nil {
		return nil
	}
	if d.scrolls == nil {
		d.scrolls = make(map[string]*ui.ScrollState)
	}
	if d.scrolls[key] == nil {
		d.scrolls[key] = ui.NewScrollState()
	}
	return d.scrolls[key]
}

type fieldEditor interface {
	Valid() bool
	Composing() bool
	TextSelection() (int, int)
}

func (d *extensionDraft) composing() bool {
	for _, input := range d.inputs {
		if input.Valid() && input.Composing() {
			return true
		}
	}
	return false
}

func (v extView) trackInput(name string, input fieldEditor, el ui.Element, restore func(int, int), autoFocus bool) {
	d := v.draft
	if d.inputs == nil {
		d.inputs = make(map[string]fieldEditor)
		d.ranges = make(map[string][2]int)
	}
	d.inputs[name] = input
	el.Key("field-" + name)
	if selection, ok := d.ranges[name]; ok && !input.Composing() {
		restore(selection[0], selection[1])
	}
	if d.focus == name || autoFocus && d.focus == "" {
		v.l.postUI(func() {
			if v.l.extensionDraft == d && el.Valid() && !input.Composing() && (d.focus == "" || d.focus == name) {
				el.Focus()
			}
		})
	}
	ui.Watch(el.Focused, func(focused, _ bool) {
		if focused {
			d.focus = name
		}
	})
	ui.OnCleanup(func() {
		if !input.Composing() {
			a, b := input.TextSelection()
			d.ranges[name] = [2]int{a, b}
		}
		if d.inputs[name] == input {
			delete(d.inputs, name)
		}
	})
}

func (d *extensionDraft) visible(a command.Arg, reactive bool) bool {
	if a.When == "" {
		return true
	}
	if b := d.flags[a.When]; b != nil {
		if reactive {
			return a.VisibleWhen(b.Get())
		}
		return a.VisibleWhen(b.Peek())
	}
	if s := d.values[a.When]; s != nil {
		if reactive {
			return a.VisibleWhen(s.Get())
		}
		return a.VisibleWhen(s.Peek())
	}
	return false
}

func (v extView) formPanel(open *ui.Signal[bool], opt panelOptions) {
	s, d := v.s, v.draft
	opt.title = s.Descriptor.Title
	if s.Plugin.BuiltinKey() != "" {
		opt.title = pluginDisplayName(s.Plugin, v.loc)
	}
	if s.Page == "settings" {
		opt.title = v.t("nav.settings")
	}
	// Action buttons and error messages can change independently of inputs.
	current := func() (extView, bool) {
		vm := v.l.vm.Get()
		if vm == nil || vm.ExtensionSheet == nil || vm.ExtensionSheet.ID != s.ID {
			return v, false
		}
		next := v
		next.s, next.busy = vm.ExtensionSheet, vm.ExtensionBusy
		return next, true
	}
	controls := func() {
		ui.Dynamic(func() {
			next, ok := current()
			if !ok {
				return
			}
			if next.busy {
				next.row(func() {
					ui.Text(next.t("prv.busy")).Style(style.TextColor(v.palette.TextMuted))
					secondary(next.c, next.t("modal.cancel"), false).Key("cancel").OnClick(func() { next.op("cancel") })
				})
				return
			}
			if s.Page == "result" {
				next.choices("", s.Result.Actions)
				return
			}
			label := v.t("ext.run")
			if s.Page == "settings" {
				label = v.t("modal.save")
			}
			next.primary("submit", label, func() { next.submit("", "") })
		})
	}
	fixed := s.Page != "result" || len(s.Result.Actions) <= 1
	if fixed {
		opt.footer = controls
	}
	v.l.dialog(v.c, open, opt, func(backdrop ui.Element) {
		v.backdrop = backdrop
		label := pluginDisplayName(s.Plugin, v.loc)
		if label == opt.title {
			label = ""
		}
		if s.TargetCount() > 0 {
			if label != "" {
				label += "   ·   "
			}
			label += fmt.Sprintf("%s  %d", v.t("ext.selection"), s.TargetCount())
		}
		v.note(label)
		if s.Page == "result" {
			if s.Result.Title != "" && s.Result.Title != opt.title {
				ui.Text(s.Result.Title).Style(style.FontWeight(style.Weight(600)))
			}
			if s.Result.Text != "" {
				v.note(s.Result.Text)
			}
		} else if s.Descriptor.Subtitle != "" {
			v.note(s.Descriptor.Subtitle)
		}
		ui.Dynamic(func() {
			next, ok := current()
			if !ok {
				return
			}
			if text := next.s.Error; text != "" {
				next.showError(text)
			}
			if note := next.s.Note; note != "" {
				next.note(next.t(note))
			}
			if key := d.warning.Get(); key != "" {
				v.note(v.t(key))
			}
		})
		v.form()
		if !fixed {
			controls()
		}
	})
}

func (v extView) showError(text string) {
	switch text {
	case "TIMEOUT":
		text = v.t("ext.timeout")
	case "TARGET_CHANGED":
		text = v.t("ext.changed")
	case "CANCELLED":
		text = v.t("ext.cancelled")
	case "PROJECT_UNAVAILABLE":
		text = v.t("ext.projectMissing")
	case "COPY_EXISTS":
		text = v.t("ext.exists")
	case "BAD_IMAGE":
		text = v.t("ext.badImage")
	case "BUDGET_EXCEEDED":
		text = v.t("ext.limit")
	case "TOOL_UNAVAILABLE":
		text = v.t("ext.toolMissing")
	case command.ErrDenied.Error():
		text += " · " + v.t("ext.permissions")
	}
	ui.Text(text).Selectable().Style(style.Width(style.Percent(100)), style.TextColor(v.palette.Danger), style.BreakAll(true))
}

func (d *extensionDraft) firstTextField() int {
	return slices.IndexFunc(d.fields, func(a command.Arg) bool {
		return a.When == "" && (a.Type == "text" || a.Type == "number" || a.Type == "string")
	})
}
