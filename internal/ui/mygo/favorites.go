package mygoui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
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

func (l *LauncherUI) renderLibraryPage(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	p := c.Theme()
	if l.libraryList == nil {
		category := ""
		if sheet := l.vm.Peek().LibrarySheet; sheet != nil && sheet.OpenPinned {
			category = "pinned"
		}
		l.libraryList = &libraryDraft{favoriteNavigation: favoriteNavigation{selected: ui.NewSignal("")}, page: "list", filter: ui.NewSignal(""), category: ui.NewSignal(category), offset: ui.NewSignal(0)}
	}
	f := l.libraryList
	if l.vm.Peek().Modal == appcore.ModalNone {
		l.libraryDraft = f
	}
	// Catalogs and body matches are immutable. A preview arriving, a
	// selection moving or a status update must not filter the whole library.
	source := ui.NewMemo(func() favoriteSource {
		vm := l.vm.Get()
		var src favoriteSource
		if vm != nil {
			src.catalog, src.busy = vm.Library, vm.LibraryBusy
			if sheet := vm.LibrarySheet; sheet != nil && sheet.Page == "list" {
				src.body = sheet.BodySearch
			}
		}
		return src
	})
	catalog := ui.NewMemo(func() *library.Catalog { return source.Get().catalog })
	f.filtered = ui.NewMemo(func() *favoriteSet {
		return filteredFavorites(source.Get(), f.category.Get(), f.filter.Get())
	})
	ui.Watch(f.filtered.Get, func(next, prev *favoriteSet) {
		reset := prev == nil || next.category != prev.category || next.query != prev.query
		if reset {
			f.navigating = false
			f.list.Reset()
		}
		if reset || next.index(f.selected.Peek()) < 0 {
			id := ""
			if len(next.rows) > 0 {
				id = next.rows[0].ID
			}
			f.selected.Set(id)
		}
	})
	ui.Row().Key("favorites-page").Style(style.Width(style.Percent(100)), style.Height(style.Percent(100)), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
		ui.Dynamic(func() {
			counts := favoriteCounts(catalog.Get())
			var sections []uikit.SettingsSection
			for _, g := range favoriteGroups() {
				sections = append(sections, uikit.SettingsSection{ID: "favorites-" + g.label, Label: fmt.Sprintf("%s  %d", loc.T(g.label), counts[g.key])})
			}
			settingsRail(c, uk, sem, "favorites-rail", loc.T("lib.title"), func() string {
				for _, g := range favoriteGroups() {
					if g.key == f.category.Get() {
						return "favorites-" + g.label
					}
				}
				return "favorites-lib.all"
			}, sections, func(id string) {
				for _, g := range favoriteGroups() {
					if id == "favorites-"+g.label {
						f.category.Set(g.key)
						if f.filterInput != nil {
							f.filterInput.Focus()
						}
						return
					}
				}
			})
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Percent(100)), style.MinHeight(0),
			style.Padding(float32(mat.Tokens.Padding), float32(mat.Tokens.Padding+6)), style.Gap(float32(mat.Tokens.Gap))).Children(func() {
			ui.Row().Key("favorites-field-wrap").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Shrink(0), style.Gap(8)).Children(func() {
				f.filterInput = themedSearchField(c, uk, loc.T("search.clear"), f.filter, controls.SearchFieldOptions{
					Label: loc.T("lib.filter"), Placeholder: loc.T("lib.filterHint"),
					OnEdit: func(composing bool) { l.composing.Store(composing) },
					OnKey:  func(k ui.TextKey) bool { return l.favoriteKey(f, k.Key, k.Mods) },
				})
				l.bindPreviewSpace(f.filterInput, f.filter)
				l.postUI(func() {
					if l.libraryList == f && l.vm.Peek().Modal == appcore.ModalNone {
						f.filterInput.Focus()
					}
				})
				ui.Dynamic(func() {
					vm := l.vm.Get()
					if vm.Library == nil || !slices.ContainsFunc(vm.Library.Entries, library.Entry.SearchableBody) {
						return
					}
					query := strings.TrimSpace(f.filter.Get())
					secondary(c, loc.T("tpl.searchBodies"), vm.LibraryBusy || vm.TemplateBusy || query == "").Key("search-snippet-bodies").OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "search_bodies", LibraryFrom: vm.LibrarySheet, Query: query})
					})
				})
			})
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
					ui.Box().Style(style.Grow(1))
					secondary(c, loc.T("guide.title"), false).Key("favorites-guide").OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "guide"}) })
				})
			})
			l.favoriteResults(c, mat, sem, loc, f)
		})
	})
}

type favoriteNavigation struct {
	list       patterns.VirtualListState
	filtered   *ui.Memo[*favoriteSet]
	selected   *ui.Signal[string]
	navigating bool
}
type favoriteSource struct {
	catalog *library.Catalog
	body    *library.BodySearch
	busy    bool
}

func favoriteCounts(catalog *library.Catalog) map[string]int {
	counts := make(map[string]int)
	if catalog == nil || catalog.ReadOnly {
		return counts
	}
	counts[""] = len(catalog.Entries)
	for i := range catalog.Entries {
		e := &catalog.Entries[i]
		counts[favoriteType(*e)]++
		if e.Pinned {
			counts["pinned"]++
		}
	}
	return counts
}

type favoriteSet struct {
	rows            []*library.Entry
	keys            []any
	body            *library.BodySearch
	category, query string
}

func (v *favoriteSet) index(id string) int {
	return slices.IndexFunc(v.rows, func(e *library.Entry) bool { return e.ID == id })
}
func filteredFavorites(src favoriteSource, category, query string) *favoriteSet {
	q := strings.ToLower(strings.TrimSpace(query))
	view := &favoriteSet{category: category, query: q}
	if src.catalog == nil || src.catalog.ReadOnly {
		return view
	}
	if src.body.For(q) {
		view.body = src.body
	}
	for i := range src.catalog.Entries {
		e := &src.catalog.Entries[i]
		group := favoriteType(*e)
		if category != "" && category != group && !(category == "pinned" && e.Pinned) {
			continue
		}
		hit := view.body.Matches(*e)
		if q != "" && !hit && !strings.Contains(strings.ToLower(e.Title+" "+e.Group+" "+strings.Join(e.Aliases, " ")), q) {
			continue
		}
		view.rows = append(view.rows, e)
		view.keys = append(view.keys, struct {
			ID, Rev   string
			Hit, Busy bool
		}{e.ID, e.Revision, hit, src.busy})
	}
	return view
}

func (l *LauncherUI) favoriteResults(c *ui.Context, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, f *libraryDraft) {
	p := c.Theme()
	ui.Dynamic(func() {
		vm := l.vm.Get()
		if vm.Library == nil || vm.Library.ReadOnly {
			return
		}
		if sheet := vm.LibrarySheet; sheet != nil && sheet.Error != "" {
			helperText(p, loc.T(sheet.Error))
		}
		if vm.TemplateBusy && vm.Modal == appcore.ModalNone {
			helperText(p, loc.T("tpl.bodySearching"))
		} else if body := f.filtered.Get().body; body != nil {
			if body.Skipped {
				helperText(p, loc.T("tpl.bodySkipped"))
			} else {
				helperText(p, loc.T("tpl.bodyIncluded"))
			}
		}
	})
	patterns.VirtualList(&f.list, patterns.VirtualListOptions{
		Label: loc.T("lib.title"), Gap: float32(mat.Tokens.Gap - 2),
		Items: func() []any { return f.filtered.Get().keys },
		Empty: func() {
			ui.Dynamic(func() {
				vm := l.vm.Get()
				if vm.Library == nil || vm.Library.ReadOnly {
					return
				}
				v := f.filtered.Get()
				q, category := v.query, v.category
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
			})
		},
		Row: func(row ui.ListRow) {
			view := ui.Untrack(f.filtered.Get)
			i := ui.Untrack(row.Index)
			if i < 0 || i >= len(view.rows) {
				return
			}
			l.favoriteRow(c, mat, sem, loc, f, *view.rows[i], view.body.Matches(*view.rows[i]))
		},
	}).Key("favorites-vlist").Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0))
}

func (l *LauncherUI) favoriteRow(c *ui.Context, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, f *libraryDraft, e library.Entry, bodyHit bool) {
	p := ui.Untrack(c.Theme)
	glyph := svgFile
	for _, g := range favoriteGroups() {
		if g.key == favoriteType(e) {
			glyph = g.icon
			break
		}
	}
	if e.Kind == library.Folder {
		glyph = svgReveal
	}
	caption := []string{}
	if bodyHit {
		caption = append(caption, loc.T("tpl.body"))
	}
	if e.Group != "" {
		caption = append(caption, e.Group)
	}
	if !e.Private() {
		if len(e.Aliases) > 0 {
			caption = append(caption, strings.Join(e.Aliases, " / "))
		}
		switch {
		case e.Description != "":
			caption = append(caption, e.Description)
		case e.Kind == library.File || e.Kind == library.Folder:
			caption = append(caption, e.Target)
		case e.Kind == library.Search && e.Preset != nil:
			caption = append(caption, e.Preset.Query)
		}
	}
	if !e.Enabled {
		caption = append(caption, loc.T("ext.disabled"))
	}
	isSelected := func() bool { return f.selected.Get() == e.ID }
	busy := l.vm.Peek().LibraryBusy
	ui.Box().Key("row-wrap-"+e.ID).Style(style.Width(style.Percent(100)), style.Padding(1, 2)).Children(func() {
		resultRow("favorite-"+e.ID, e.Title, p, mat, sem, isSelected).OnClick(func() {
			f.selected.Set(e.ID)
			f.navigating = true
			f.filterInput.Focus()
		}).Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.ButtonBase().Key("run-"+e.ID).Label(e.Title).Disabled(!e.Enabled || busy).FocusRing(true).Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(10), style.Cursor(style.CursorPointer), style.Disabled(style.Opacity(.55))).OnClick(func() {
					f.selected.Set(e.ID)
					l.libraryOp("run", e)
				}).Children(func() {
					ui.Box().PassThrough(true).Style(style.Width(32), style.Height(32), style.Justify(style.Center), style.Align(style.Center), style.Shrink(0)).Children(func() {
						ui.Icon(glyph).PassThrough(true).Style(style.Width(20), style.Height(20), style.TextColor(p.Accent))
					})
					ui.Column().PassThrough(true).Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Row().PassThrough(true).Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
							l.renderMiniTag(loc.T("lib."+e.Kind), sem.BadgeBg, p.TextMuted)
							ui.Text(e.Title).PassThrough(true).Style(style.TextColor(p.Text), style.MaxLines(1), style.MinWidth(0), style.Shrink(1), style.Ellipsis("…"), style.FontSize(float32(mat.Tokens.FontSize)), style.FontWeight(style.Weight(600)))
						})
						if len(caption) > 0 {
							ui.Text(strings.Join(caption, " · ")).PassThrough(true).Style(style.TextColor(p.TextMuted), style.FontSize(float32(max(10, mat.Tokens.FontSize-2))), style.MaxLines(1), style.Ellipsis("…"))
						}
					})
				})
				icon, label := svgPin, loc.T("lib.pin")
				if e.Pinned {
					icon, label = svgUnpin, loc.T("action.unpin")
				}
				renderIconBtn("pin-"+e.ID, icon, label, controlHeight(p), p, sem, e.Pinned, false, busy, func() {
					f.selected.Set(e.ID)
					l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "pin", LibraryFrom: l.vm.Peek().LibrarySheet, Entry: e})
				})
				renderIconBtn("edit-"+e.ID, svgEdit, loc.T("action.edit"), controlHeight(p), p, sem, false, false, busy, func() {
					f.selected.Set(e.ID)
					l.libraryOp("edit", e)
				})
			})
		})
	})
}

func (l *LauncherUI) favoriteKey(f *libraryDraft, key ui.Key, mods ui.Modifiers) bool {
	vm := l.vm.Peek()
	if mods != 0 || vm == nil || vm.ActiveView != appcore.ViewLibrary || vm.Modal != appcore.ModalNone || l.HasOpenContextMenu() || f.filterInput == nil || f.filterInput.Composing() || l.composing.Load() {
		return false
	}
	v := ui.Untrack(f.filtered.Get)
	if len(v.rows) == 0 {
		return false
	}
	i := max(0, v.index(f.selected.Peek()))
	e := *v.rows[i]
	if (key == ui.KeyLeft || key == ui.KeyRight) && !f.navigating && f.filter.Peek() != "" && vm.Preview == nil {
		return false
	}
	switch key {
	case ui.KeyUp, ui.KeyLeft:
		i--
	case ui.KeyDown, ui.KeyRight:
		i++
	case ui.KeyPageUp:
		i -= 6
	case ui.KeyPageDown:
		i += 6
	case ui.KeyEnter:
		if e.Enabled && !vm.LibraryBusy {
			l.libraryOp("run", e)
		}
		return true
	case ui.KeySpace:
		l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Entry: e, Enabled: vm.Preview == nil, ItemAction: model.ActionOpen})
		return true
	default:
		return false
	}
	i = max(0, min(len(v.rows)-1, i))
	f.navigating = true
	f.selected.Set(v.rows[i].ID)
	if list := f.list.List; list != nil {
		first, last := list.Visible()
		if i <= first {
			list.ScrollTo(i, style.Start)
		} else if i >= last {
			list.ScrollTo(i, style.End)
		}
	}
	if vm.Preview != nil {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Entry: *v.rows[i], Enabled: true})
	}
	return true
}
