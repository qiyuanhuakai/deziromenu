package mygoui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

var svgCommand = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="4" width="20" height="16" rx="4"/><path d="m6 9 3 3-3 3m6 0h5"/></svg>`)

// Resolve the captured ID on every activation, including keyboard activation.
// An asynchronous batch must never retarget the action sheet by row number.
func (l *LauncherUI) actionsForTarget(vm *appcore.ViewModel, loc i18n.Localizer) (model.SearchItem, []controls.ContextAction) {
	if vm != nil {
		for _, item := range vm.FlatResults {
			if item.ResultID == l.actionTarget {
				raw := l.buildItemContextActions(loc, item, l.isAppPinned(item.AppID))
				// Keyboard navigation indexes only visible, runnable commands.
				var actions []controls.ContextAction
				for _, a := range raw {
					if a.Disabled {
						continue
					}
					if a.Run != nil {
						actions = append(actions, a)
					}
					for _, child := range a.Children {
						if child.Run != nil && !child.Disabled {
							child.Label = a.Label + "  ·  " + child.Label
							actions = append(actions, child)
						}
					}
				}
				return item, actions
			}
		}
	}
	return model.SearchItem{}, nil
}
func (l *LauncherUI) actionKey(k ui.TextKey) bool {
	open := l.contextMenuSignal("actions")
	if !open.Peek() {
		return false
	}
	vm := l.vm.Peek()
	if vm == nil {
		return false
	}
	_, actions := l.actionsForTarget(vm, i18n.Localizer{Locale: vm.ActiveLocale})
	n := len(actions)
	i := l.actionIndex.Peek()
	switch k.Key {
	case ui.KeyEscape:
		open.Set(false)
	case ui.KeyDown, ui.KeyUp:
		if n > 0 {
			delta := 1
			if k.Key == ui.KeyUp {
				delta = -1
			}
			l.actionIndex.Set((i + n + delta) % n)
		}
	case ui.KeyEnter:
		open.Set(false)
		if i >= 0 && i < n && actions[i].Run != nil {
			actions[i].Run()
		}
	default:
		return false
	}
	return true
}
func (l *LauncherUI) renderActions(c *ui.Context, uk desktopKit, loc i18n.Localizer, vm appcore.ViewModel) {
	open := l.contextMenuSignal("actions")
	if !open.Get() {
		return
	}
	item, actions := l.actionsForTarget(&vm, loc)
	palette := c.Theme()
	l.editorPanel(c, open, patterns.DialogViewOptions{Title: loc.T("cmd.actions"), CloseLabel: loc.T("nav.close"), Layout: patterns.EditorDialog}, func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
			if len(actions) == 0 {
				ui.Text(loc.T("cmd.changed")).Style(style.TextColor(palette.TextMuted))
				return
			}
			ui.Text(item.DisplayName).Style(style.FontSize(15), style.FontWeight(style.Weight(600)), style.TextColor(palette.Text), style.MaxLines(1), style.Ellipsis("…"))
			if item.Kind == model.ItemKindCommand {
				if d, ok := l.core.Descriptor(item.TargetRef.OpaqueTargetID); ok {
					var names []string
					for _, field := range d.Args {
						name := field.Title
						if name == "" {
							name = field.Name
						}
						if field.Required {
							name += " *"
						}
						names = append(names, name)
					}
					if len(names) > 0 {
						ui.Text(loc.T("cmd.input") + "  " + strings.Join(names, " · ")).Style(style.TextColor(palette.TextMuted))
					}
					if len(d.Permissions) > 0 {
						ui.Text(loc.T("cmd.permissions") + "  " + strings.Join(d.Permissions, " · ")).Style(style.TextColor(palette.TextMuted))
					}
				}
			}
			for idx, act := range actions {
				ui.Dynamic(func() {
					active := idx == l.actionIndex.Get()
					btn := textButton(c, act.Label, false, active, false).Style(style.Width(style.Percent(100))).OnClick(func() {
						open.Set(false)
						act.Run()
					})
					if active {
						l.postUI(func() {
							if btn.Valid() && open.Peek() && l.actionIndex.Peek() == idx {
								btn.ScrollIntoView(ui.ScrollIntoViewOptions{})
							}
						})
					}
				})
			}
		})
	}, nil)
}

func (l *LauncherUI) ShowActionMenu() {
	l.postUI(func() { l.dispatchConfiguredShortcut(model.ShortcutActions) })
}
