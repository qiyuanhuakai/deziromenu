package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
)

func (v extView) queryPanel(open *ui.Signal[bool], opt panelOptions) {
	s := v.s
	keypad := s.Plugin.KeypadFor(s.Descriptor.ID)
	calc := s.Plugin.BuiltinKey() == "calculator" && s.Plugin.Enabled
	if calc {
		opt.title = v.t("builtin.calculator")
		opt.width = 536
	} else if s.Descriptor.Title != "" {
		opt.title = s.Descriptor.Title
	}
	v.l.dialog(v.c, open, opt, func(backdrop ui.Element) {
		v.backdrop = backdrop
		field := s.Descriptor.Args[0]
		sig := v.draft.values[field.Name]
		label := field.Title
		if label == "" {
			label = v.t("ext.query")
		}
		if calc {
			label = v.t("calc.expression")
		}
		input := v.uk.inputs().TextField(v.c, sig, label)
		input.Password(field.Sensitive).Key("ext-query").Style(style.Width(style.Percent(100)), fieldType(v.c), style.Height(controlHeight(v.palette)+5))
		type edit struct {
			text      string
			composing bool
		}
		first := true
		ui.Watch(func() edit { return edit{sig.Get(), input.Composing()} }, func(next, prev edit) {
			if first {
				first = false
				return
			}
			if next.composing || v.draft != v.l.extensionDraft {
				return
			}
			v.send(appcore.ExtensionAction{Op: "query", Args: map[string]any{field.Name: next.text}})
		})
		v.trackInput(field.Name, input, input.Element, func(a, b int) { input.SetTextSelection(a, b) }, true)
		if keypad != nil {
			v.queryKeypad(input, sig, keypad, calc)
			return
		}
		ui.Dynamic(func() {
			next, ok := v.queryResult(sig.Get())
			if !ok || input.Composing() {
				return
			}
			if next.s.Error != "" {
				next.showError(next.s.Error)
				return
			}
			if next.s.Note != "" {
				next.note(next.t(next.s.Note))
			}
			if next.busy {
				next.row(func() {
					secondary(next.c, next.t("modal.cancel"), false).OnClick(func() { next.op("cancel") })
					ui.Text(next.t("prv.busy")).Style(style.TextColor(next.palette.TextMuted))
				})
				return
			}
			if next.s.Result.Type != "" {
				next.renderPage()
			}
		})
	})
}

// Only a result bound to this sheet and the current editor text is
// actionable. A late reply must not replace a later edit or clipboard choice.
func (v extView) queryResult(text string) (extView, bool) {
	vm := v.l.vm.Get()
	if vm == nil || vm.Modal != appcore.ModalExtensions || vm.ExtensionSheet == nil || vm.ExtensionSheet.ID != v.s.ID || vm.ExtensionSheet.Page != "query" || len(vm.ExtensionSheet.Descriptor.Args) != 1 || vm.Extensions == nil || vm.Extensions.ReadOnly {
		return v, false
	}
	v.s, v.busy = vm.ExtensionSheet, vm.ExtensionBusy
	arg, _ := v.s.Args[v.s.Descriptor.Args[0].Name].(string)
	return v, arg == text
}
