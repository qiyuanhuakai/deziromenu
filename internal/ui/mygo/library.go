package mygoui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
)

type libraryDraft struct {
	template                     *templateDraft
	page, revision, kind         string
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
func (l *LauncherUI) libraryDialog(c *ui.Context, uk uikit.Kit, loc i18n.Localizer, open *ui.Signal[bool], vm appcore.ViewModel) {
	sheet := vm.LibrarySheet
	if sheet == nil {
		return
	}
	e := sheet.Entry
	f := l.libraryDraft
	if f == nil || f.page != sheet.Page || f.revision != e.Revision || f.kind != e.Kind {
		f = &libraryDraft{template: newTemplateDraft(sheet), page: sheet.Page, revision: e.Revision, kind: e.Kind, title: ui.NewSignal(e.Title), aliases: ui.NewSignal(strings.Join(e.Aliases, ", ")), path: ui.NewSignal(""), pin: ui.NewSignal(e.Pinned), update: ui.NewSignal(false), filter: ui.NewSignal(""), offset: ui.NewSignal(0)}
		l.libraryDraft = f
	}
	if sheet.BodyLoaded && !f.template.loaded {
		f.template.body.Set(sheet.Body)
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
	uk.DialogView(c, open, uikit.DialogViewOptions{Title: label, CloseLabel: loc.T("nav.close"), Layout: uikit.EditorDialog}, func() {
		ui.Column().Key("library-"+sheet.Page).Style(style.Gap(9), style.Width(style.Percent(100))).Children(func() {
			note := func(s string) {
				ui.Text(s).Tooltip(s).Style(style.Width(style.Percent(100)), style.MaxLines(3), style.Ellipsis("…"), style.FontSize(13), style.TextColor(palette.TextMuted))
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
			case "list":
				ui.Row().Style(style.Gap(6), style.Wrap(true), style.Width(style.Percent(100))).Children(func() {
					renderSecondaryButton(c, uk, loc.T("tpl.newLink"), 31, false).Key("library-new-link").OnClick(func() { l.libraryOp("new_link", library.Entry{}) })
					renderSecondaryButton(c, uk, loc.T("tpl.newSnippet"), 31, false).Key("library-new-snippet").OnClick(func() { l.libraryOp("new_snippet", library.Entry{}) })
					renderSecondaryButton(c, uk, loc.T("web.import"), 31, vm.LibraryBusy).Key("library-import").OnClick(func() {
						l.pickFile(loc.T("web.choose"), func(p string) {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "review_bookmarks", LibraryFrom: sheet, ImportPath: p})
						})
					})
					renderSecondaryButton(c, uk, loc.T("ext.title"), 31, false).Key("library-extensions").OnClick(func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionExtension}) })
					if !vm.CommandMode && (!vm.IsEmptyInput || !vm.FilterChips.IsEmpty()) && vm.QueryError == nil {
						renderSecondaryButton(c, uk, loc.T("lib.saveQuery"), 31, false).Key("library-save-query").OnClick(func() { l.libraryOp("save_query", library.Entry{}) })
					}
				})
				if len(vm.Library.Entries) == 0 {
					note(loc.T("lib.empty"))
					return
				}
				ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
						uk.TextField(c, f.filter, loc.T("lib.filter")).Placeholder(loc.T("lib.filter")).Style(style.Width(style.Percent(100)))
					})
					if slices.ContainsFunc(vm.Library.Entries, library.Entry.SearchableBody) {
						ui.Dynamic(func() {
							query := strings.TrimSpace(f.filter.Get())
							renderSecondaryButton(c, uk, loc.T("tpl.searchBodies"), 31, vm.LibraryBusy || vm.TemplateBusy || query == "").Key("search-snippet-bodies").OnClick(func() {
								f.offset.Set(0)
								l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "search_bodies", LibraryFrom: sheet, Query: query})
							})
						})
					}
				})
				ui.Dynamic(func() {
					q := strings.ToLower(strings.TrimSpace(f.filter.Get()))
					body := sheet.BodySearch
					if !body.For(q) {
						body = nil
					}
					if vm.TemplateBusy {
						note(loc.T("tpl.bodySearching"))
					} else if body != nil {
						if body.Skipped {
							note(loc.T("tpl.bodySkipped"))
						} else {
							note(loc.T("tpl.bodyIncluded"))
						}
					}
					rows := make([]library.Entry, 0, 24)
					for _, item := range vm.Library.Entries {
						if q == "" || body.Matches(item) || strings.Contains(strings.ToLower(item.Title+" "+item.Group+" "+strings.Join(item.Aliases, " ")), q) {
							rows = append(rows, item)
						}
					}
					const batch = 24
					ix := max(0, min((len(rows)-1)/batch, f.offset.Get()))
					if len(rows) > batch {
						ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
							renderSecondaryButton(c, uk, "‹", 25, ix == 0).OnClick(func() { f.offset.Set(max(0, ix-1)) })
							ui.Text(fmt.Sprintf("%d / %d", ix+1, (len(rows)+batch-1)/batch)).Style(style.TextColor(palette.TextMuted))
							renderSecondaryButton(c, uk, "›", 25, (ix+1)*batch >= len(rows)).OnClick(func() { f.offset.Set(ix + 1) })
						})
					}
					if len(rows) == 0 {
						note(loc.T("lib.empty"))
						return
					}
					ui.ScrollView().Key(fmt.Sprintf("favorites-%d", ix)).Style(style.Height(float32(min(258, 56*len(rows)))), style.Width(style.Percent(100))).Children(func() {
						ui.Column().Style(style.Gap(4), style.Width(style.Percent(100))).Children(func() {
							for _, item := range rows[ix*batch : min((ix+1)*batch, len(rows))] {
								ui.Row().Key(item.ID).Style(style.Align(style.Center), style.Height(52), style.Gap(6), style.Width(style.Percent(100))).Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
										caption := loc.T("lib." + item.Kind)
										if body.Matches(item) {
											caption += " · " + loc.T("tpl.body")
										}
										if item.Group != "" {
											caption += " · " + item.Group
										}
										if item.Private() {
											caption += " · ◉"
										}
										if item.Pinned {
											caption += " · " + loc.T("action.pin")
										}
										if !item.Enabled {
											caption += " · " + loc.T("lib.disable")
										}
										ui.Text(item.Title).Tooltip(item.Title).Style(style.TextColor(palette.Text), style.MaxLines(1), style.Ellipsis("…"), style.FontSize(14))
										ui.Text(caption).Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.MaxLines(1))
									})
									renderSecondaryButton(c, uk, loc.T("action.open"), 30, !item.Enabled || vm.LibraryBusy).Key("run-" + item.ID).OnClick(func() { l.libraryOp("run", item) })
									renderSecondaryButton(c, uk, loc.T("action.edit"), 30, vm.LibraryBusy).Key("edit-" + item.ID).OnClick(func() { l.libraryOp("edit", item) })
								})
							}
						})
					})
				})
			case "edit":
				renderUIKitLabeledTextField(c, uk, f.title, loc.T("lib.name"), "")
				renderUIKitLabeledTextField(c, uk, f.aliases, loc.T("lib.aliases"), "")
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
					renderSecondaryButton(c, uk, loc.T("lib.pick"), 29, false).OnClick(func() {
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
				ui.Row().Style(style.Gap(6), style.Width(style.Percent(100)), style.Wrap(true)).Children(func() {
					if e.ID != "" {
						if e.Kind == library.Quicklink {
							renderSecondaryButton(c, uk, loc.T("tpl.duplicate"), 30, vm.LibraryBusy).OnClick(func() { l.libraryOp("duplicate", e) })
						}
						renderSecondaryButton(c, uk, loc.T("action.delete"), 30, vm.LibraryBusy).OnClick(func() { l.libraryOp("confirm", e) })
						toggle := "lib.enable"
						if e.Enabled {
							toggle = "lib.disable"
						}
						renderSecondaryButton(c, uk, loc.T(toggle), 30, vm.LibraryBusy).OnClick(func() { l.libraryOp("toggle", e) })
					}
					ui.Box().Style(style.Grow(1))
					renderSecondaryButton(c, uk, loc.T("nav.back"), 30, false).OnClick(func() { l.libraryOp("list", library.Entry{}) })
					uk.Button(c, uikit.ButtonOptions{Label: loc.T("modal.save"), Primary: true}).Key("library-submit").OnClick(func() {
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
			case "confirm":
				note(e.Title)
				if e.Kind == library.Quicklink || e.Kind == library.Snippet {
					note(loc.T("tpl.remove"))
				} else {
					note(loc.T("lib.remove"))
				}
				ui.Row().Style(style.Gap(8)).Children(func() {
					renderSecondaryButton(c, uk, loc.T("modal.cancel"), 30, false).OnClick(func() { l.libraryOp("edit", e) })
					renderSecondaryButton(c, uk, loc.T("action.delete"), 30, vm.LibraryBusy).Key("library-delete").OnClick(func() { l.libraryOp("delete", e) })
				})
			}
		})
	}, nil)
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
func (l *LauncherUI) launchpadShortcuts(c *ui.Context, uk uikit.Kit, loc i18n.Localizer, vm appcore.ViewModel) {
	entries := pinnedShortcuts(vm)
	if len(entries) == 0 {
		return
	}
	p := c.Theme()
	ui.Row().Key("launchpad-shortcuts").Style(style.Width(style.Percent(100)), style.Gap(6), style.Shrink(0), style.Align(style.Center), style.Overflow(style.Clip)).Children(func() {
		renderSecondaryButton(c, uk, loc.T("lib.pins"), 30, false).OnClick(func() { l.libraryOp("list", library.Entry{}) })
		for _, e := range entries {
			title := e.Title
			if r := []rune(title); len(r) > 10 {
				title = string(r[:9]) + "…"
			}
			ui.Text("↗ "+title).Key("shortcut-"+e.ID).Role(ui.RoleButton).Label(e.Title).Tooltip(e.Title).Style(style.TextColor(p.Accent), style.FontSize(13), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"), style.Padding(6, 8)).OnClick(func() { l.libraryOp("run", e) })
		}
	})
}

func (l *LauncherUI) bookmarkDialog(c *ui.Context, uk uikit.Kit, loc i18n.Localizer, vm appcore.ViewModel, f *libraryDraft, note func(string), theme *ui.Theme) {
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
				renderSecondaryButton(c, uk, "‹", 25, page == 0).Key("bookmark-previous").OnClick(func() { f.offset.Set(page - 1) })
				ui.Text(fmt.Sprintf("%d / %d", page+1, (len(items)+size-1)/size)).Style(style.TextColor(theme.TextMuted))
				renderSecondaryButton(c, uk, "›", 25, (page+1)*size >= len(items)).Key("bookmark-next").OnClick(func() { f.offset.Set(page + 1) })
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
		renderSecondaryButton(c, uk, loc.T("modal.cancel"), 30, vm.LibraryBusy).Key("bookmark-cancel").OnClick(func() { l.libraryOp("list", library.Entry{}) })
		ui.Box().Style(style.Grow(1))
		ui.Dynamic(func() {
			disabled := vm.LibraryBusy || plan.Added == 0 && !(plan.Existing > 0 && f.update.Get())
			if disabled {
				renderSecondaryButton(c, uk, loc.T("web.confirm"), 30, true)
				return
			}
			uk.Button(c, uikit.ButtonOptions{Label: loc.T("web.confirm"), Primary: true}).Key("bookmark-confirm").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "import_bookmarks", LibraryFrom: sheet, Enabled: f.update.Peek()})
			})
		})
	})
}
