package mygoui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (l *LauncherUI) openFilterSettings() {
	l.settingsTab.Set("filters")
	l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
}

// Hide the empty row and its disclosure together. A restored or active
// search still needs the row until the last condition has been cleared.
func showFilterBar(vm *appcore.ViewModel) bool {
	if vm.Scope == model.ScopeApps {
		return false
	}
	if !vm.FilterChips.IsEmpty() || vm.Sort != "" && vm.Sort != model.SortRelevance {
		return true
	}
	for _, key := range extension.FilterKeys() {
		if vm.Scope == model.ScopeContent {
			switch key {
			case "kind-file", "kind-dir", "type-image", "type-archive", "type-audio", "type-video":
				continue
			}
		}
		if vm.FilterVisible(key) {
			return true
		}
	}
	return slices.ContainsFunc(vm.FilterBar.Buttons, func(b extension.FilterButton) bool {
		return b.Applies(vm.Scope) && vm.FilterVisible(b.Key)
	})
}

func filterLabel(k string, loc i18n.Localizer) string {
	switch {
	case strings.HasPrefix(k, "type-"):
		return TypeGroupLabelLoc(loc, model.TypeGroup(strings.TrimPrefix(k, "type-")))
	case strings.HasPrefix(k, "mod-"):
		return loc.T("filter.modified." + strings.TrimPrefix(k, "mod-"))
	case k == "kind-file":
		return loc.T("filter.kind.file")
	case k == "kind-dir":
		return loc.T("filter.kind.folder")
	case k == "sort":
		return loc.T("filter.sort")
	case k == "size-10m":
		return ">10MiB"
	}
	return k
}

type filterChoice struct {
	title    string
	selected bool
	click    func()
}

func (l *LauncherUI) filterMenu(p *ui.Theme, sem SemanticColors, key, label string, choices []filterChoice, active bool) {
	m := ui.MenuBase(l.contextMenuSignal(key))
	bg, fg := sem.SurfaceAlt, p.TextMuted
	if active {
		bg, fg = sem.AccentSoft, p.Accent
	}
	m.Trigger.Key(key).Label(label).FocusRing(true).Style(
		style.Height(23), style.Padding(0, 8), style.Radius(999),
		style.Background(bg), style.BorderWidth(1), style.BorderColor(sem.Divider),
		style.Align(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(p.SurfaceHover)),
	).Children(func() { ui.Text(label+" ▾").Style(style.FontSize(11), style.TextColor(fg)).PassThrough(true) })
	m.Popup(func(panel ui.Element) {
		panel.Style(style.MinWidth(190), style.Radius(10), style.Padding(5), style.Background(p.Surface), style.BorderWidth(1), style.BorderColor(p.Border), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Color: style.RGBA(0, 0, 0, .17)}))
		body := func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(2)).Children(func() {
				for _, choice := range choices {
					ink := p.Text
					fill := style.Transparent
					if choice.selected {
						ink = p.Accent
						fill = sem.AccentSoft
					}
					m.Item().Label(choice.title).Style(style.Width(style.Percent(100)), style.Padding(5, 10), style.MinHeight(30), style.Radius(7), style.Background(fill), style.Align(style.Center), style.Hover(style.Background(p.Selection)), style.Focused(style.Background(p.Selection)), style.Cursor(style.CursorPointer)).OnClick(choice.click).Children(func() {
						ui.Text(choice.title).Style(style.TextColor(ink), style.FontSize(13), style.MaxLines(1), style.Ellipsis("…")).PassThrough(true)
					})
				}
			})
		}
		if len(choices) > 8 {
			ui.ScrollView().Style(style.Width(290), style.Height(240)).Children(body)
		} else {
			body()
		}
	}, ui.Placement{Offset: 4, EdgeMargin: 6})
}

func (l *LauncherUI) renderSortPicker(p *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm *appcore.ViewModel) {
	orders := []model.SortOrder{model.SortRelevance, model.SortNameAsc, model.SortNameDesc}
	if vm.Scope != model.ScopeApps {
		orders = append(orders, model.SortModifiedDesc, model.SortModifiedAsc, model.SortSizeDesc, model.SortSizeAsc)
	}
	current := vm.Sort
	if !current.ValidFor(vm.Scope) {
		current = model.SortRelevance
	}
	choices := make([]filterChoice, 0, len(orders))
	for _, order := range orders {
		choices = append(choices, filterChoice{SortOrderLabelLoc(loc, order), order == current, func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionSetSort, Sort: order}) }})
	}
	l.filterMenu(p, sem, "sort-picker", loc.T("filter.sort")+" · "+SortOrderLabelLoc(loc, current), choices, current != model.SortRelevance)
}

func (l *LauncherUI) renderExtensionFilters(p *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm *appcore.ViewModel) {
	var extra []filterChoice
	shown := 0
	for _, button := range vm.FilterBar.Buttons {
		if !button.Applies(vm.Scope) || !vm.FilterVisible(button.Key) {
			continue
		}
		active := button.Active(vm.FilterChips, vm.Sort)
		key, rev := button.Key, button.Revision
		run := func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionToggleFilterButton, FilterKey: key, FilterRevision: rev})
		}
		if shown < 5 {
			l.renderCompactChip("filter-"+key, button.Title, active, p, sem, run)
		} else {
			extra = append(extra, filterChoice{button.Title, active, run})
		}
		shown++
	}
	if len(extra) > 0 {
		l.filterMenu(p, sem, "plugin-filter-picker", loc.T("filter.extra"), extra, false)
	}
}

func (l *LauncherUI) renderSettingsFilters(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer) {
	p := c.Theme()
	uk.SettingsSectionCard(c, loc.T("filter.bar"), nil, func() {
		settingsStack(func() {
			helperText(p, loc.T("filter.manageHint"))
			ui.Dynamic(func() {
				vm := l.vm.Get()
				if vm == nil {
					return
				}
				button := func(key, label string) {
					visible := vm.FilterVisible(key)
					l.renderCompactChip("visibility-"+key, label, visible, p, sem, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionFilterVisibility, FilterKey: key, Enabled: !visible})
					})
				}
				row := func(children func()) {
					ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8), style.Align(style.Center)).Children(children)
				}
				row(func() {
					for _, key := range extension.FilterKeys() {
						button(key, filterLabel(key, loc))
					}
				})
				if len(vm.FilterBar.Buttons) > 0 {
					helperText(p, loc.T("filter.fromExtensions"))
					row(func() {
						for _, f := range vm.FilterBar.Buttons {
							button(f.Key, f.Title+" · "+truncateLabelRunes(f.Owner, 14))
						}
					})
				}
				row(func() {
					secondary(c, loc.T("filter.hideAll"), false).Key("filter-hide-all").OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionHideAllFilters})
					})
					secondary(c, loc.T("filter.reset"), len(vm.Config.FilterVisibility) == 0).Key("filter-reset").OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionResetFilterVisibility})
					})
					secondary(c, loc.T("ext.title"), false).Key("filter-plugins").OnClick(l.openPluginSettings)
				})
			})
		})
	})
	uk.SettingsSectionCard(c, loc.T("filter.luaTitle"), nil, func() {
		settingsStack(func() {
			helperText(p, loc.T("filter.luaExample"))
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Radius(9), style.Background(sem.SurfaceAlt)).Children(func() {
				ui.Text(`-- @filter {"id":"md","title":"Markdown","query":"ext:md,markdown"}
-- @hide-filter type-video`).Selectable().Style(style.Width(style.Percent(100)), style.FontSize(p.FontSize), style.TextColor(p.Text), style.BreakAll(true))
			})
			ui.Row().Style(style.Align(style.Center)).Children(func() {
				secondary(c, loc.T("ext.new"), false).Key("filters-new-lua").OnClick(func() {
					l.extensionOp(nil, appcore.ExtensionAction{Op: "new"})
				})
			})
		})
	})
}

func (l *LauncherUI) renderActiveSort(p *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm *appcore.ViewModel) {
	if vm.FilterVisible("sort") {
		l.renderSortPicker(p, sem, loc, vm)
	} else if vm.Sort.ValidFor(vm.Scope) && vm.Sort != model.SortRelevance {
		l.renderCompactChip("remove-sort", SortOrderLabelLoc(loc, vm.Sort)+" ×", true, p, sem, func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetSort, Sort: model.SortRelevance})
		})
	}
}

// Active filters must remain discoverable and removable when their controls
// are hidden, when a plugin disappears or when restoring a saved search.
func (l *LauncherUI) renderResidualFilters(p *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm *appcore.ViewModel, types []model.TypeGroup, sizePreset bool) {
	chips := vm.FilterChips
	remove := func(key, label string, clear func(*model.QueryFilters)) {
		l.renderCompactChip("remove-"+key, truncateLabelRunes(label, 32)+" ×", true, p, sem, func() {
			v := cloneFilters(chips)
			clear(&v)
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: v})
		})
	}
	for _, t := range chips.Types {
		k := "type-" + string(t)
		if !slices.Contains(types, t) || !vm.FilterVisible(k) {
			remove(k, filterLabel(k, loc), func(v *model.QueryFilters) { v.Types = removeSliceItem(v.Types, t) })
		}
	}
	for _, kind := range chips.Kinds {
		k := "kind-file"
		if kind == model.EntryKindFolder {
			k = "kind-dir"
		}
		if vm.Scope == model.ScopeContent || !vm.FilterVisible(k) {
			remove(k, filterLabel(k, loc), func(v *model.QueryFilters) { v.Kinds = removeSliceItem(v.Kinds, kind) })
		}
	}
	if len(chips.Extensions) > 0 {
		remove("extensions", "ext:"+strings.Join(chips.Extensions, ","), func(v *model.QueryFilters) { v.Extensions = nil })
	}
	if len(chips.Sizes) > 0 && (!sizePreset || !vm.FilterVisible("size-10m")) {
		label := "size:" + chips.Sizes[0].RawExpr
		if sizePreset {
			label = filterLabel("size-10m", loc)
		}
		remove("size", label, func(v *model.QueryFilters) { v.Sizes = nil })
	}
	if len(chips.Modified) > 0 {
		raw := strings.ToLower(chips.Modified[0].RawExpr)
		k := "mod-" + raw
		preset := raw == "today" || raw == "7d" || raw == "30d"
		if !preset || !vm.FilterVisible(k) {
			label := "modified:" + raw
			if preset {
				label = filterLabel(k, loc)
			}
			remove("modified", label, func(v *model.QueryFilters) { v.Modified = nil })
		}
	}
}
