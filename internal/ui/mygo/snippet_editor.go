package mygoui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
)

func (l *LauncherUI) snippetEditor(c *ui.Context, uk uikit.Kit, loc i18n.Localizer, t *templateDraft) {
	p := ui.Untrack(c.Theme)
	sem := DeriveSemanticColors(p.Dark, p)
	code := ui.NewMemo(func() bool { return library.NumberedSnippet(t.body.Get()) })
	canStartCode := ui.NewMemo(func() bool { return !strings.Contains(t.body.Get(), "{") && strings.TrimSpace(t.args.Get()) == "" })
	ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
		uk.SettingsLabel(c, loc.T("tpl.body")).Style(style.Grow(1), style.FontSize(p.FontSize))
		ui.Dynamic(func() {
			on := t.preview.Get()
			l.renderCompactChip("snippet-preview", loc.T("tpl.samplePreview"), on, p, sem, func() { t.preview.Set(!on) })
		})
	})
	editor := uk.TextArea(c, t.body, loc.T("tpl.body"))
	editor.Placeholder("{date}  {arg:name}  {clipboard}").Key("snippet-body").Style(style.Width(style.Percent(100)), style.FontSize(p.FontSize), style.Height(110))
	ui.Row().Key("snippet-tools").Role(ui.RoleToolbar).Label(loc.T("tpl.snipTools")).Style(style.Width(style.Percent(100)), style.Gap(5), style.Align(style.Center), style.Wrap(true)).Children(func() {
		ui.Text(loc.T("tpl.insert")).Style(style.TextColor(p.TextMuted), style.FontSize(12))
		ui.Dynamic(func() {
			numbered := code.Get()
			add := func(id, pattern string) {
				label := id
				if id != "UUID" {
					label = loc.T("tpl." + id)
				}
				l.renderCompactChip("snippet-insert-"+id, label, false, p, sem, func() {
					if editor.Composing() {
						return
					}
					body := t.body.Peek()
					token, selection := pattern, ""
					switch id {
					case "field":
						selection = "name"
						for i := 2; strings.Contains(body, "{arg:"+selection); i++ {
							selection = fmt.Sprintf("name%d", i)
						}
						token = "{arg:" + selection + "}"
					case "slot", "choice":
						var n int
						for n = 1; n <= 24; n++ {
							if !strings.Contains(body, fmt.Sprintf("${%d", n)) && !strings.Contains(body, fmt.Sprintf("$%d", n)) {
								break
							}
						}
						if n > 24 {
							t.warning.Set("tpl.failArgs")
							return
						}
						selection = loc.T("tpl.slotValue")
						token = fmt.Sprintf("${%d:%s}", n, selection)
						if id == "choice" {
							selection = loc.T("tpl.choices")
							token = fmt.Sprintf("${%d|%s|}", n, selection)
						}
					}
					a, b := editor.TextSelection()
					editor.ReplaceText(a, b, token)
					if selection != "" {
						start := min(a, b) + utf8.RuneCountInString(token[:strings.Index(token, selection)])
						editor.SetTextSelection(start, start+utf8.RuneCountInString(selection))
					}
					editor.Focus()
				})
			}
			if numbered {
				add("slot", "")
				add("choice", "")
				add("mirror", "$1")
				add("today", "${CURRENT_YEAR}-${CURRENT_MONTH}-${CURRENT_DATE}")
				add("time", "${CURRENT_HOUR}:${CURRENT_MINUTE}")
				add("clip", "${CLIPBOARD}")
				add("UUID", "${UUID}")
				add("cursor", "$0")
			} else {
				add("field", "")
				add("today", "{date}")
				add("tomorrow", "{date:+1d}")
				add("time", "{time}")
				add("clip", "{clipboard}")
				add("UUID", "{uuid}")
				add("cursor", "{cursor}")
				if canStartCode.Get() {
					add("slot", "")
					add("choice", "")
				}
			}
		})
	})
	ui.Dynamic(func() {
		if code.Get() {
			helperText(p, loc.T("tpl.slotHelp"))
		} else {
			helperText(p, loc.T("tpl.transforms"))
		}
	})
	ui.Show(t.preview.Get, func() {
		helperText(p, loc.T("tpl.noRead"))
		ui.Dynamic(func() {
			text, ok := snippetExample(t.body.Get(), t.args.Get(), loc)
			if !ok {
				helperText(p, loc.T("tpl.failArgs"))
				return
			}
			uk.TextArea(c, ui.NewSignal(text), loc.T("tpl.samplePreview")).ReadOnly(true).Style(style.Width(style.Percent(100)), style.Height(100), style.FontSize(p.FontSize))
		})
	})
}

func snippetExample(body, args string, loc i18n.Localizer) (string, bool) {
	fields, err := library.ParseArgs(args)
	if err != nil {
		return "", false
	}
	e := library.Entry{Kind: library.Snippet, Args: fields}
	if err := e.PrepareTemplate(body); err != nil {
		return "", false
	}
	values := map[string]any{}
	for _, f := range e.Args {
		if f.Required {
			values[f.Name] = "‹" + f.Name + "›"
		}
	}
	// This local example deliberately has no desktop or clipboard port.
	text, err := e.Resolve(body, values, time.Now(), func() (string, error) { return "‹" + loc.T("tpl.clip") + "›", nil })
	return text, err == nil
}
