package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
)

func (v extView) queryPage() {
	field := v.s.Descriptor.Args[0]
	sig := v.draft.values[field.Name]
	label := field.Title
	if label == "" {
		label = v.t("ext.query")
	}
	first := true
	ui.Watch(sig.Get, func(text, _ string) {
		if first {
			first = false
			return
		}
		if v.draft != v.l.extensionDraft {
			return
		}
		v.send(appcore.ExtensionAction{Op: "query", Args: map[string]any{field.Name: text}})
	})
	v.uk.TextField(v.c, sig, label).Password(field.Sensitive).Key("ext-query").Style(style.Width(style.Percent(100)))
	if v.busy {
		v.note(v.t("prv.busy"))
		return
	}
	if v.s.Result.Type != "" {
		v.renderPage()
	}
}
