package mygoui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
)

type libraryDraft struct {
	favoriteNavigation
	template                     *templateDraft
	page, revision, kind         string
	category                     *ui.Signal[string]
	filterInput                  *ui.TextInputElement
	title, aliases, path, filter *ui.Signal[string]
	pin, update                  *ui.Signal[bool]
	offset                       *ui.Signal[int]
}

func (l *LauncherUI) libraryOp(op string, e library.Entry) {
	l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: op, Entry: e})
}
func aliases(text string) []string {
	var names []string
	for _, name := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == '，' }) {
		if s := strings.TrimSpace(name); s != "" {
			names = append(names, s)
		}
	}
	return names
}
func (l *LauncherUI) libraryDialog(c *ui.Context, uk desktopKit, loc i18n.Localizer, open *ui.Signal[bool], vm appcore.ViewModel) {
	sheet := vm.LibrarySheet
	if sheet == nil {
		return
	}
	e := sheet.Entry
	f := l.libraryDraft
	if f == nil || f.page != sheet.Page || f.revision != e.Revision || f.kind != e.Kind || len(sheet.SlotFields) > 0 && !f.template.slotsLoaded {
		f = &libraryDraft{template: newTemplateDraft(sheet), page: sheet.Page, revision: e.Revision, kind: e.Kind, title: ui.NewSignal(e.Title), aliases: ui.NewSignal(strings.Join(e.Aliases, ", ")), path: ui.NewSignal(""), pin: ui.NewSignal(e.Pinned), update: ui.NewSignal(false), filter: ui.NewSignal(""), offset: ui.NewSignal(0)}
		l.libraryDraft = f
	}
	if sheet.BodyLoaded && !f.template.loaded {
		// An existing snippet has no text area until its body arrives. Bind
		// that first mount to a new signal, without mutating reactive state
		// during layout or resetting edits on subsequent snapshots.
		f.template.body = ui.NewSignal(sheet.Body)
		if f.template.args.Peek() == library.ArgSpec(e.Args) {
			f.template.args = ui.NewSignal(templateArgSpec(e, sheet.Body))
		}
		f.template.loaded = true
	}
	palette := c.Theme()
	label := loc.T("lib.title")
	if sheet.Page == "bookmarks" {
		label = loc.T("web.import")
	}
	if e.Kind != "" {
		label = loc.T("lib." + e.Kind)
	}
	var footer func()
	if sheet.Page == "edit" && vm.Library != nil && !vm.Library.ReadOnly {
		footer = func() {
			ui.Row().Style(style.Gap(6), style.Width(style.Percent(100)), style.Wrap(true)).Children(func() {
				ui.Box().Style(style.Grow(1))
				secondary(c, loc.T("modal.cancel"), false).OnClick(func() { open.Set(false) })
				waitingForBody := e.Kind == library.Snippet && e.ID != "" && !sheet.BodyLoaded
				primary(c, loc.T("modal.save"), vm.LibraryBusy || waitingForBody).Key("library-submit").OnClick(func() {
					if vm.LibraryBusy {
						return
					}
					draft := e
					draft.Title = f.title.Peek()
					draft.Aliases = aliases(f.aliases.Peek())
					draft.Pinned = f.pin.Peek()
					if (e.Kind == library.Quicklink || e.Kind == library.Snippet) && !prepareTemplateDraft(f.template, &draft) {
						return
					}
					l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "save", Entry: draft, Body: f.template.body.Peek(), NativeRoot: f.path.Peek()})
				})
			})
		}
	}
	l.editorPanel(c, open, patterns.DialogViewOptions{Title: label, CloseLabel: loc.T("nav.close"), Layout: patterns.EditorDialog}, func() {
		ui.Column().Key("library-"+sheet.Page).Style(style.Gap(9), style.Width(style.Percent(100))).Children(func() {
			note := func(s string) {
				helperText(palette, s)
			}
			if vm.Library == nil || vm.Library.ReadOnly {
				note(loc.T("lib.readonly"))
				return
			}
			if sheet.Error != "" {
				ui.Text(loc.T(sheet.Error)).Style(style.Width(style.Percent(100)), style.TextColor(palette.Accent))
			}
			switch sheet.Page {
			case "invoke", "resolved":
				l.templateInvoke(c, uk, loc, vm, f.template, note)
			case "bookmarks":
				l.bookmarkDialog(c, uk, loc, vm, f, note, palette)
			case "edit":
				if e.ID == "" && !sheet.BodyLoaded && (e.Kind == library.Quicklink || e.Kind == library.Snippet) {
					f.example(c, loc)
				}
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(9), style.Wrap(true)).Children(func() {
					for _, field := range []struct {
						label string
						value *ui.Signal[string]
					}{{"lib.name", f.title}, {"lib.aliases", f.aliases}} {
						ui.Box().Style(style.Grow(1), style.MinWidth(0), style.Basis(220)).Children(func() {
							renderUIKitLabeledTextField(c, uk, field.value, loc.T(field.label), "")
						})
					}
				})
				if e.Kind == library.Quicklink || e.Kind == library.Snippet {
					l.templateEditor(c, uk, loc, sheet, f.template, note)
				} else if e.Preset != nil {
					note(e.Preset.Query + " · " + string(e.Preset.Scope) + " · " + string(e.Preset.Sort))
					if e.Preset.Directory != "" {
						note(e.Preset.Directory)
					}
				} else if e.Kind == library.File || e.Kind == library.Folder {
					ui.Dynamic(func() {
						p := f.path.Get()
						if p == "" {
							p = e.Target
						}
						note(p)
					})
					secondary(c, loc.T("lib.pick"), false).OnClick(func() {
						pick := l.pickFile
						if e.Kind == library.Folder {
							pick = l.pickDirectory
						}
						pick(loc.T("lib.pick"), func(s string) {
							if l.libraryDraft == f {
								f.path.Set(s)
							}
						})
					})
				} else {
					note(e.Target)
				}
				renderThemedCheckbox(c, f.pin, loc.T("lib.pin"))
				if e.ID != "" {
					ui.Row().Style(style.Gap(6), style.Wrap(true), style.Width(style.Percent(100))).Children(func() {

						if e.Kind == library.Quicklink {
							secondary(c, loc.T("tpl.duplicate"), vm.LibraryBusy).OnClick(func() { l.libraryOp("duplicate", e) })
						} else if e.Kind == library.Snippet && sheet.BodyLoaded {
							secondary(c, loc.T("tpl.copyDraft"), vm.LibraryBusy || vm.TemplateBusy).OnClick(func() {
								draft := e
								draft.Title = f.title.Peek()
								if prepareTemplateDraft(f.template, &draft) {
									l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "duplicate", Entry: draft, Body: f.template.body.Peek()})
								}
							})
						}
						destructive(c, loc.T("action.delete"), vm.LibraryBusy).OnClick(func() { l.libraryOp("confirm", e) })
						toggle := "lib.enable"
						if e.Enabled {
							toggle = "lib.disable"
						}
						secondary(c, loc.T(toggle), vm.LibraryBusy).OnClick(func() { l.libraryOp("toggle", e) })

					})
				}
			case "confirm":
				note(e.Title)
				if e.Kind == library.Quicklink || e.Kind == library.Snippet {
					note(loc.T("tpl.remove"))
				} else {
					note(loc.T("lib.remove"))
				}
				ui.Row().Style(style.Gap(8)).Children(func() {
					secondary(c, loc.T("modal.cancel"), false).OnClick(func() { l.libraryOp("edit", e) })
					destructive(c, loc.T("action.delete"), vm.LibraryBusy).Key("library-delete").OnClick(func() { l.libraryOp("delete", e) })
				})
			}
		})
	}, footer)
}
func pinnedShortcuts(vm appcore.ViewModel) []library.Entry {
	var out []library.Entry
	if vm.Library != nil {
		for _, e := range vm.Library.Entries {
			if e.Enabled && e.Pinned {
				out = append(out, e)
				if len(out) == 4 {
					break
				}
			}
		}
	}
	return out
}
func (l *LauncherUI) launchpadShortcuts(c *ui.Context, uk desktopKit, loc i18n.Localizer, vm appcore.ViewModel) {
	entries := pinnedShortcuts(vm)
	if len(entries) == 0 {
		return
	}
	p := c.Theme()
	ui.Row().Key("launchpad-shortcuts").Style(style.Width(style.Percent(100)), style.Gap(6), style.Shrink(0), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
		secondary(c, loc.T("lib.pins"), false).OnClick(func() { l.libraryOp("pinned", library.Entry{}) })
		for _, e := range entries {
			title := e.Title
			if r := []rune(title); len(r) > 10 {
				title = string(r[:9]) + "…"
			}
			ui.Text("↗ "+title).Key("shortcut-"+e.ID).Role(ui.RoleButton).Label(e.Title).Tooltip(e.Title).Style(style.TextColor(p.Accent), style.FontSize(13), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"), style.Padding(6, 8)).OnClick(func() { l.libraryOp("run", e) })
		}
	})
}

func (l *LauncherUI) bookmarkDialog(c *ui.Context, uk desktopKit, loc i18n.Localizer, vm appcore.ViewModel, f *libraryDraft, note func(string), theme *ui.Theme) {
	sheet := vm.LibrarySheet
	plan := sheet.Bookmarks
	if plan == nil {
		return
	}
	note(loc.Tf("web.count", plan.Added, plan.Existing, plan.Repeated, plan.Rejected))
	note(loc.T("web.explain"))
	if plan.Existing > 0 {
		renderThemedCheckbox(c, f.update, loc.T("web.update"))
	}
	ui.Dynamic(func() {
		const size = 20
		items := plan.Rows
		page := max(0, min((len(items)-1)/size, f.offset.Get()))
		if len(items) > size {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				secondary(c, "‹", page == 0).Key("bookmark-previous").OnClick(func() { f.offset.Set(page - 1) })
				ui.Text(fmt.Sprintf("%d / %d", page+1, (len(items)+size-1)/size)).Style(style.TextColor(theme.TextMuted))
				secondary(c, "›", (page+1)*size >= len(items)).Key("bookmark-next").OnClick(func() { f.offset.Set(page + 1) })
			})
		}
		if len(items) == 0 {
			return
		}
		ui.ScrollView().Key(fmt.Sprintf("bookmark-page-%d", page)).Style(style.Height(float32(min(220, len(items)*46))), style.Width(style.Percent(100))).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100))).Children(func() {
				for i, row := range items[page*size : min((page+1)*size, len(items))] {
					ui.Column().Key(fmt.Sprintf("bookmark-row-%d", i+page*size)).Style(style.Height(46), style.Width(style.Percent(100))).Children(func() {
						label := loc.T("web.new")
						if row.Existing {
							label = loc.T("web.old")
						}
						if row.Private {
							label += " ◉"
						}
						line := label + " · " + row.Origin
						if row.Group != "" {
							line += " · " + row.Group
						}
						ui.Text(row.Title).Tooltip(row.Title).Style(style.MaxLines(1), style.Ellipsis("…"), style.TextColor(theme.Text), style.FontSize(14))
						ui.Text(line).Tooltip(line).Style(style.MaxLines(1), style.Ellipsis("…"), style.TextColor(theme.TextMuted), style.FontSize(12))
					})
				}
			})
		})
	})
	ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
		secondary(c, loc.T("modal.cancel"), vm.LibraryBusy).Key("bookmark-cancel").OnClick(func() { l.libraryOp("list", library.Entry{}) })
		ui.Box().Style(style.Grow(1))
		ui.Dynamic(func() {
			disabled := vm.LibraryBusy || plan.Added == 0 && !(plan.Existing > 0 && f.update.Get())
			if disabled {
				secondary(c, loc.T("web.confirm"), true)
				return
			}
			primary(c, loc.T("web.confirm"), false).Key("bookmark-confirm").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "import_bookmarks", LibraryFrom: sheet, Enabled: f.update.Peek()})
			})
		})
	})
}
