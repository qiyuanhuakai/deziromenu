package mygoui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
)

type templateDraft struct {
	icon                                         *ui.Signal[string]
	usage                                        *ui.Signal[bool]
	url, body, args, description, group, warning *ui.Signal[string]
	sensitive                                    *ui.Signal[bool]
	values                                       map[string]*ui.Signal[string]
	loaded, slotsLoaded                          bool
	preview                                      *ui.Signal[bool]
}

// Leave an implicit schema implicit when editing. The user can rename
// or remove a field in the body without cleaning up a second input.
// Any custom order, optional value or private field remains explicit.
func templateArgSpec(e library.Entry, body string) string {
	if e.HasSlots() {
		return ""
	}
	spec := library.ArgSpec(e.Args)
	if e.Kind == library.Snippet && spec != "" && body != "" {
		implicit := library.Entry{Kind: library.Snippet}
		if implicit.PrepareTemplate(body) == nil && library.ArgSpec(implicit.Args) == spec {
			return ""
		}
	}
	return spec
}

func newTemplateDraft(s *appcore.LibrarySheet) *templateDraft {
	e := s.Entry
	icon := e.IconRef
	if icon == "" {
		icon = "link"
	}
	t := &templateDraft{icon: ui.NewSignal(icon), usage: ui.NewSignal(e.RecordHistory), url: ui.NewSignal(e.Template), args: ui.NewSignal(templateArgSpec(e, s.Body)), body: ui.NewSignal(s.Body), description: ui.NewSignal(e.Description), group: ui.NewSignal(e.Group), warning: ui.NewSignal(""), sensitive: ui.NewSignal(e.Sensitive), loaded: s.BodyLoaded, values: map[string]*ui.Signal[string]{}}
	t.preview = ui.NewSignal(false)
	fields := e.Args
	if len(s.SlotFields) > 0 {
		fields = s.SlotFields
		t.slotsLoaded = true
	}
	for _, a := range fields {
		v, _ := a.Default.(string)
		if supplied, ok := s.Input[a.Name].(string); ok {
			v = supplied
		}
		t.values[a.Name] = ui.NewSignal(v)
	}
	return t
}
func (l *LauncherUI) templateEditor(c *ui.Context, uk desktopKit, loc i18n.Localizer, s *appcore.LibrarySheet, t *templateDraft, note func(string)) {
	e := s.Entry
	if e.Kind == library.Quicklink {
		renderUIKitLabeledTextField(c, uk, t.url, loc.T("tpl.url"), "https://example.org/?q={query}")
		ui.Dynamic(func() {
			if strings.HasPrefix(t.url.Get(), "http://") {
				note(loc.T("tpl.http"))
			}
		})
		renderUIKitLabeledTextField(c, uk, t.description, loc.T("tpl.note"), "")
		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center), style.Wrap(true)).Children(func() {
			uk.form().Label(c, loc.T("ext.symbol"))
			renderThemedSelect(c, uk, t.icon, loc.T("ext.symbol"), []patterns.SelectOption{
				{Value: "link", Label: loc.T("lib.quicklink")},
				{Value: "search", Label: loc.T("tpl.searchIcon")},
				{Value: "apps", Label: loc.T("search.scope.apps")},
				{Value: "command", Label: loc.T("cmd.title")},
			}, 180, false)
		})
		ui.Dynamic(func() {
			if !strings.Contains(t.args.Get(), "!") && !e.Sensitive {
				renderThemedCheckbox(c, t.usage, loc.T("tpl.rank"))
			}
		})
	} else {
		renderUIKitLabeledTextField(c, uk, t.group, loc.T("tpl.group"), "")
		if e.ID != "" && !s.BodyLoaded {
			if e.Private() {
				secondary(c, loc.T("tpl.show"), false).Key("template-load").OnClick(func() { l.libraryOp("body", e) })
			} else {
				note(loc.T("prv.busy"))
			}
		} else {
			l.snippetEditor(c, uk, loc, t)
		}
		renderThemedCheckbox(c, t.sensitive, loc.T("tpl.private"))
		ui.Dynamic(func() {
			if t.sensitive.Get() {
				note(loc.T("tpl.warning"))
			}
		})
	}
	ui.Show(func() bool {
		return e.Kind == library.Quicklink || !library.NumberedSnippet(t.body.Get()) || t.args.Get() != ""
	}, func() {
		renderUIKitLabeledTextField(c, uk, t.args, loc.T("tpl.args"), "query, lang?=zh, !token")
	})
	ui.Dynamic(func() {
		if msg := t.warning.Get(); msg != "" {
			note(loc.T(msg))
		}
	})
}

func prepareTemplateDraft(t *templateDraft, e *library.Entry) bool {
	args, err := library.ParseArgs(t.args.Peek())
	if err != nil {
		t.warning.Set("tpl.failArgs")
		return false
	}
	e.Args = args
	source := t.url.Peek()
	if e.Kind == library.Quicklink {
		e.Description = t.description.Peek()
		e.IconRef = t.icon.Peek()
		e.RecordHistory = t.usage.Peek() && !e.Private()
	} else {
		if e.ID != "" && !t.loaded {
			return false
		}
		e.Sensitive = t.sensitive.Peek()
		e.Group = t.group.Peek()
		source = t.body.Peek()
	}
	if e.PrepareTemplate(source) != nil {
		t.warning.Set("tpl.failArgs")
		return false
	}
	t.warning.Set("")
	return true
}

func (l *LauncherUI) templateInvoke(c *ui.Context, uk desktopKit, loc i18n.Localizer, vm appcore.ViewModel, t *templateDraft, note func(string)) {
	s := vm.LibrarySheet
	e := s.Entry
	link := e.Kind == library.Quicklink
	note(e.Title)
	if e.Private() {
		note(loc.T("tpl.warning"))
	}
	if link && strings.HasPrefix(e.Template, "http://") {
		note(loc.T("tpl.http"))
	}
	if s.Page == "invoke" {
		if link {
			note(e.Template)
		}
		if e.HasSlots() && !t.slotsLoaded {
			if vm.TemplateBusy {
				note(loc.T("prv.busy"))
			} else {
				secondary(c, loc.T("tpl.form"), false).Key("snippet-form").OnClick(func() { l.libraryOp("slots", e) })
			}
			return
		}
		if e.UsesClipboard {
			note(loc.T("tpl.read"))
		}
		submit := func() {
			if vm.TemplateBusy {
				return
			}
			args := map[string]any{}
			for k, sig := range t.values {
				args[k] = sig.Peek()
			}
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "expand", Entry: e, Input: args})
		}
		fields := e.Args
		if t.slotsLoaded {
			fields = s.SlotFields
		}
		l.renderTemplateFields(c, uk, loc, fields, t, submit)
		primary(c, loc.T("tpl.expand"), vm.TemplateBusy).Key("template-expand").OnClick(submit)
		return
	}
	if e.Private() && s.Preview == "" {
		secondary(c, loc.T("tpl.show"), false).Key("template-reveal").OnClick(func() { l.libraryOp("reveal", e) })
	} else {
		// Display literal text in a read-only editor. No rich content, link or HTML renderer.
		uk.inputs().TextArea(c, ui.NewSignal(s.Preview), loc.T("shortcut.preview")).ReadOnly(true).Style(style.Width(style.Percent(100)), style.FontSize(func() float32 { return c.Theme().FontSize }), style.Height(134))
	}
	ui.Row().Style(style.Gap(6), style.Width(style.Percent(100)), style.Wrap(true)).Children(func() {
		if len(e.Args) > 0 || e.UsesClipboard {
			secondary(c, loc.T("tpl.editArgs"), vm.TemplateBusy).OnClick(func() { l.libraryOp("back", e) })
		}
		ui.Box().Style(style.Grow(1))
		if link {
			secondary(c, loc.T("tpl.copyURL"), vm.TemplateBusy).OnClick(func() { l.libraryOp("copy", e) })
			primary(c, loc.T("action.open"), false).Key("template-open").OnClick(func() { l.libraryOp("visit", e) })
		} else {
			if vm.Config.Startup.AllowPaste {
				secondary(c, loc.T("tpl.paste"), vm.TemplateBusy).Key("template-paste").OnClick(func() { l.libraryOp("paste", e) })
			}
			primary(c, loc.T("tpl.copy"), false).Key("template-copy").OnClick(func() { l.libraryOp("copy", e) })
		}
	})
}

func (l *LauncherUI) renderTemplateFields(c *ui.Context, uk desktopKit, loc i18n.Localizer, fields []command.Arg, t *templateDraft, submit func()) {
	var first *ui.TextInputElement
	for i, field := range fields {
		label := field.Name
		if t.slotsLoaded {
			label = loc.Tf("tpl.slotLabel", strings.TrimPrefix(field.Title, "$"))
		}
		if field.Required {
			label += " *"
		}
		uk.form().Label(c, label).Style(style.FontSize(func() float32 { return c.Theme().FontSize }))
		value := t.values[field.Name]
		if field.Type == "choice" {
			var options []patterns.SelectOption
			for _, opt := range field.Options {
				options = append(options, patterns.SelectOption{Value: opt, Label: opt})
			}
			uk.inputs().SearchSelect(c, patterns.SearchSelectOptions{Label: label, Value: value, Choices: options, Placeholder: label})
		} else {
			input := uk.inputs().TextField(c, value, label)
			input.Password(field.Sensitive).OnSubmit(submit).Style(style.Width(style.Percent(100)), fieldType(c), style.MinHeight(func() float32 { return controlHeight(c.Theme()) }))
			if i == 0 {
				first = input
			}
		}
	}
	if first != nil {
		l.postUI(func() {
			if l.libraryDraft != nil && l.libraryDraft.template == t && l.vm.Peek().Modal == appcore.ModalLibrary && !l.vm.Peek().TemplateBusy {
				first.Focus()
				first.SetTextSelection(0, len([]rune(t.values[fields[0].Name].Peek())))
			}
		})
	}
}
