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
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

type favoriteGroup struct {
	key, label string
	icon       *ui.SVG
}

func favoriteGroups() []favoriteGroup {
	return []favoriteGroup{
		{"", "lib.all", svgStar}, {"pinned", "lib.pinned", svgPin},
		{library.Quicklink, "lib.quicklink", svgLinkURI}, {library.Snippet, "lib.snippet", svgQuoteCopy},
		{library.Search, "lib.search", svgSearch}, {"paths", "lib.locations", svgFile},
		{library.Favorite, "lib.command", svgCommand},
	}
}

func favoriteType(e library.Entry) string {
	if e.Kind == library.File || e.Kind == library.Folder {
		return "paths"
	}
	return e.Kind
}

func (l *LauncherUI) renderLibraryPage(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer) {
	p := c.Theme()
	if l.libraryList == nil {
		category := ""
		if sheet := l.vm.Peek().LibrarySheet; sheet != nil && sheet.OpenPinned {
			category = "pinned"
		}
		l.libraryList = &libraryDraft{page: "list", filter: ui.NewSignal(""), category: ui.NewSignal(category), offset: ui.NewSignal(0)}
	}
	f := l.libraryList
	if l.vm.Peek().Modal == appcore.ModalNone {
		l.libraryDraft = f
	}
	ui.Watch(f.filter.Get, func(_, _ string) { f.offset.Set(0) })
	ui.Row().Key("favorites-page").Style(style.Width(style.Percent(100)), style.Height(style.Percent(100)), style.Padding(14, 16), style.Gap(16), style.MinHeight(0)).Children(func() {
		ui.ScrollView().Key("favorites-rail").Style(style.Width(style.Percent(23)), style.MaxWidth(218), style.MinWidth(132), style.Height(style.Percent(100)), style.Shrink(0)).Children(func() {
			ui.Column().Style(style.Gap(5), style.Width(style.Percent(100)), style.Padding(1, 5, 3, 1)).Children(func() {
				ui.Dynamic(func() {
					vm := l.vm.Get()
					counts := make(map[string]int)
					if vm.Library != nil {
						for _, e := range vm.Library.Entries {
							counts[""]++
							counts[favoriteType(e)]++
							if e.Pinned {
								counts["pinned"]++
							}
						}
					}
					for _, g := range favoriteGroups() {
						selected := f.category.Get() == g.key
						text, bg, onHover := p.Text, style.Transparent, p.SurfaceHover
						if selected {
							text, bg, onHover = p.Accent, sem.AccentSoft, sem.AccentSoft
						}
						title := loc.T(g.label)
						ui.ButtonBase().Label(title).Key("favorites-"+g.label).AccessSelected(selected).FocusRing(true).Style(
							style.Width(style.Percent(100)), style.MinHeight(controlHeight(p)+5), style.Padding(7, 9), style.Gap(7),
							style.Align(style.Center), style.Radius(9), style.Background(bg), style.TextColor(text),
							style.Cursor(style.CursorPointer), style.Hover(style.Background(onHover)),
						).OnClick(func() { f.category.Set(g.key); f.offset.Set(0) }).Children(func() {
							ui.Icon(g.icon).PassThrough(true).Style(style.Width(16), style.Height(16), style.Shrink(0), style.TextColor(text))
							ui.Text(title).PassThrough(true).Style(style.Grow(1), style.MinWidth(0), style.FontSize(p.FontSize), style.TextColor(text))
							ui.Text(fmt.Sprint(counts[g.key])).PassThrough(true).Style(style.FontSize(12), style.TextColor(p.TextMuted), style.Shrink(0))
						})
					}
				})
				ui.Box().Style(style.Height(1), style.Background(sem.Divider), style.Margin(6, 4))
				secondary(c, loc.T("guide.title"), false).Key("favorites-guide").Style(style.Width(style.Percent(100))).OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "guide"}) })
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Height(style.Percent(100)), style.Gap(10)).Children(func() {
			ui.Dynamic(func() {
				vm := l.vm.Get()
				if vm.Library == nil || vm.Library.ReadOnly {
					helperText(p, loc.T("lib.readonly"))
					return
				}
				sheet := vm.LibrarySheet
				ui.Row().Key("favorites-create").Role(ui.RoleToolbar).Label(loc.T("lib.title")).Style(style.Width(style.Percent(100)), style.Gap(7), style.Wrap(true), style.Shrink(0)).Children(func() {
					secondary(c, loc.T("tpl.newLink"), vm.LibraryBusy).Key("library-new-link").OnClick(func() { l.libraryOp("new_link", library.Entry{}) })
					secondary(c, loc.T("tpl.newSnippet"), vm.LibraryBusy).Key("library-new-snippet").OnClick(func() { l.libraryOp("new_snippet", library.Entry{}) })
					secondary(c, loc.T("web.import"), vm.LibraryBusy).Key("library-import").OnClick(func() {
						l.pickFile(loc.T("web.choose"), func(path string) {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "review_bookmarks", LibraryFrom: sheet, ImportPath: path})
						})
					})
				})
			})
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Align(style.Center), style.Shrink(0)).Children(func() {
				ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					f.filterInput = uk.TextField(c, f.filter, loc.T("lib.filter"))
					f.filterInput.Placeholder(loc.T("lib.filterHint")).Style(style.Width(style.Percent(100)), style.Height(controlHeight(p)+2), style.FontSize(p.FontSize))
					l.postUI(func() {
						if l.libraryList == f && l.vm.Peek().Modal == appcore.ModalNone {
							f.filterInput.Focus()
						}
					})
				})
				ui.Dynamic(func() {
					vm := l.vm.Get()
					if vm.Library == nil || !slices.ContainsFunc(vm.Library.Entries, library.Entry.SearchableBody) {
						return
					}
					query := strings.TrimSpace(f.filter.Get())
					secondary(c, loc.T("tpl.searchBodies"), vm.LibraryBusy || vm.TemplateBusy || query == "").Key("search-snippet-bodies").OnClick(func() {
						f.offset.Set(0)
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "search_bodies", LibraryFrom: vm.LibrarySheet, Query: query})
					})
				})
			})
			ui.Dynamic(func() {
				vm := l.vm.Get()
				if vm.Library != nil && !vm.Library.ReadOnly {
					l.favoriteResults(c, sem, loc, vm, f)
				}
			})
		})
	})
}

func (l *LauncherUI) favoriteResults(c *ui.Context, sem SemanticColors, loc i18n.Localizer, vm *appcore.ViewModel, f *libraryDraft) {
	p, sheet := c.Theme(), vm.LibrarySheet
	q, category := strings.ToLower(strings.TrimSpace(f.filter.Get())), f.category.Get()
	var body *library.BodySearch
	if sheet != nil && sheet.Page == "list" {
		if sheet.Error != "" {
			helperText(p, loc.T(sheet.Error))
		}
		if sheet.BodySearch.For(q) {
			body = sheet.BodySearch
		}
	}
	if vm.TemplateBusy && vm.Modal == appcore.ModalNone {
		helperText(p, loc.T("tpl.bodySearching"))
	} else if body != nil {
		if body.Skipped {
			helperText(p, loc.T("tpl.bodySkipped"))
		} else {
			helperText(p, loc.T("tpl.bodyIncluded"))
		}
	}
	const batch = 24
	rows := make([]*library.Entry, 0, batch)
	for i := range vm.Library.Entries {
		e := &vm.Library.Entries[i]
		if category != "" && category != favoriteType(*e) && !(category == "pinned" && e.Pinned) {
			continue
		}
		if q == "" || body.Matches(*e) || strings.Contains(strings.ToLower(e.Title+" "+e.Group+" "+strings.Join(e.Aliases, " ")), q) {
			rows = append(rows, e)
		}
	}
	if len(rows) == 0 {
		ui.Column().Key("favorites-empty").Style(style.Grow(1), style.Width(style.Percent(100)), style.Padding(12), style.Gap(10), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Icon(svgStar).Style(style.Width(28), style.Height(28), style.TextColor(p.Accent))
			title := loc.T("lib.none")
			if len(vm.Library.Entries) == 0 && q == "" {
				title = loc.T("lib.title")
			}
			ui.Text(title).Style(style.TextColor(p.Text), style.FontSize(p.FontSize+2), style.FontWeight(style.Weight(600)))
			if q == "" {
				keys := model.NormalizeActionShortcuts(vm.ActionShortcuts)
				hint := loc.Tf("lib.start", keys[model.ShortcutActions].Combo)
				if category != "" {
					hint = loc.T("lib.hint." + category)
				} else if keys[model.ShortcutActions].Combo == "" {
					hint = loc.T("lib.empty")
				}
				ui.Text(hint).Style(style.TextColor(p.TextMuted), style.FontSize(p.FontSize), style.MaxWidth(420))
			}
		})
		return
	}
	ix := max(0, min((len(rows)-1)/batch, f.offset.Get()))
	if len(rows) > batch {
		ui.Row().Style(style.Gap(7), style.Align(style.Center), style.Shrink(0)).Children(func() {
			secondary(c, "‹", ix == 0).OnClick(func() { f.offset.Set(ix - 1) })
			ui.Text(fmt.Sprintf("%d / %d", ix+1, (len(rows)+batch-1)/batch)).Style(style.TextColor(p.TextMuted))
			secondary(c, "›", (ix+1)*batch >= len(rows)).OnClick(func() { f.offset.Set(ix + 1) })
		})
	}
	ui.ScrollView().Key(fmt.Sprintf("favorites-%s-%d-%s", category, ix, rows[ix*batch].ID)).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100))).Children(func() {
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(4), style.Padding(0, 6, 3, 0)).Children(func() {
			for _, row := range rows[ix*batch : min((ix+1)*batch, len(rows))] {
				e := *row
				caption := loc.T("lib." + e.Kind)
				if body.Matches(e) {
					caption += " · " + loc.T("tpl.body")
				}
				if e.Group != "" {
					caption += " · " + e.Group
				}
				if !e.Private() && len(e.Aliases) > 0 {
					caption += " · " + strings.Join(e.Aliases, " / ")
				}
				if !e.Enabled {
					caption += " · " + loc.T("lib.disable")
				}
				glyph := svgFile
				for _, g := range favoriteGroups() {
					if g.key == favoriteType(e) {
						glyph = g.icon
						break
					}
				}
				ui.Row().Key(e.ID).Style(style.Width(style.Percent(100)), style.MinHeight(55), style.Padding(6, 9), style.Align(style.Center), style.Gap(6), style.Background(sem.SurfaceAlt), style.Radius(10)).Children(func() {
					ui.ButtonBase().Key("run-"+e.ID).Label(e.Title).Disabled(!e.Enabled || vm.LibraryBusy).FocusRing(true).Style(style.Grow(1), style.MinWidth(0), style.Gap(10), style.Padding(4), style.Align(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(p.SurfaceHover)), style.Radius(7), style.Disabled(style.Opacity(.55))).OnClick(func() { l.libraryOp("run", e) }).Children(func() {
						ui.Icon(glyph).PassThrough(true).Style(style.Width(20), style.Height(20), style.Shrink(0), style.TextColor(p.Accent))
						ui.Column().PassThrough(true).Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
							ui.Text(e.Title).PassThrough(true).Style(style.TextColor(p.Text), style.MaxLines(1), style.Ellipsis("…"), style.FontSize(p.FontSize), style.FontWeight(style.Weight(550)))
							ui.Text(caption).PassThrough(true).Style(style.TextColor(p.TextMuted), style.FontSize(max(11, p.FontSize-2)), style.MaxLines(1), style.Ellipsis("…"))
						})
					})
					icon, label := svgPin, loc.T("lib.pin")
					if e.Pinned {
						icon, label = svgUnpin, loc.T("action.unpin")
					}
					renderIconBtn("pin-"+e.ID, icon, label, controlHeight(p), p, sem, e.Pinned, false, vm.LibraryBusy, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "pin", LibraryFrom: sheet, Entry: e})
					})
					secondary(c, loc.T("action.edit"), vm.LibraryBusy).Key("edit-" + e.ID).OnClick(func() { l.libraryOp("edit", e) })
				})
			}
		})
	})
}
