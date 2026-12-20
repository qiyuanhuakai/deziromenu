package mygoui

import (
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// The drop target uses stable IDs so a delayed event cannot move a
// neighboring tile after the grid was resized or a discovery finished.
type lpDragApp struct {
	AppID, FolderID string
}

func toggleSelection(selected *ui.Signal[*map[string]bool], id string) {
	cur := *selected.Peek()
	next := make(map[string]bool, len(cur)+1)
	for k, v := range cur {
		next[k] = v
	}
	if next[id] {
		delete(next, id)
	} else {
		next[id] = true
	}
	selected.Set(&next)
}

func (l *LauncherUI) gridDrop(tile ui.Element, target lpDragApp, key string, loc i18n.Localizer) {
	if l.lpMultiSelect.Peek() {
		return
	}
	tile.Drag(target).OnDragOver(func(d lpDragApp, over bool) {
		if d == target {
			return
		}
		if over {
			l.lpHoverDropKey.Set(key)
		} else if l.lpHoverDropKey.Peek() == key {
			l.lpHoverDropKey.Set("")
		}
	}).OnDrop(func(d lpDragApp, at ui.Point) {
		l.lpHoverDropKey.Set("")
		if d == target {
			return
		}
		b := tile.Bounds()
		x := (at.X - b.X) / max(1, b.W)
		if d.FolderID != "" || x < 0.22 || x > 0.78 {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadReorderApp, AppID: d.AppID, FolderID: d.FolderID, DropTarget: key, DropAfter: x >= 0.5})
		} else if target.FolderID != "" {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionAddAppToFolder, FolderID: target.FolderID, AppID: d.AppID})
		} else {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCreateLaunchpadFolder, TargetAppID: target.AppID, DraggedAppID: d.AppID, Name: loc.T("folder.default_name")})
		}
	})
}

func (l *LauncherUI) pageDrop(el ui.Element, lp appcore.LaunchpadViewModel, page int) {
	if page < 0 || page >= lp.TotalPages || page == lp.Page || l.lpMultiSelect.Peek() || lp.FilterQuery != "" {
		return
	}
	key := fmt.Sprintf("page:%d", page)
	el.OnDragOver(func(_ lpDragApp, over bool) {
		if over {
			l.lpHoverDropKey.Set(key)
		} else if l.lpHoverDropKey.Peek() == key {
			l.lpHoverDropKey.Set("")
		}
	}).OnDrop(func(d lpDragApp, _ ui.Point) {
		l.lpHoverDropKey.Set("")
		for _, g := range lp.AllGridItems {
			if g.Page == page {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadReorderApp, AppID: d.AppID, FolderID: d.FolderID, DropTarget: g.Key(), DropAfter: lp.Page < page})
				return
			}
		}
	})
}

// Grid capacity uses the shell (44), padding (20), search (42), gaps (16),
// pager (32) and frame (4). Positions below are relative to the measured
// viewport, so a partial row of spare height never accumulates at the bottom.
const launchpadChrome = 44 + 20 + 42 + 16 + 32 + 4

func configuredGridDims(w, h int, vm appcore.ViewModel) (int, int, float32, float32) {
	if len(pinnedShortcuts(vm)) > 0 {
		h -= 44
	}
	a := vm.Config.Appearance
	if a.FontSize <= 13 && a.Density != "compact" {
		return launchpadGridDims(w, h, vm.LaunchpadIconSize, vm.LaunchpadLabelMaxChars)
	}
	return gridWithAppearance(w, h, vm.LaunchpadIconSize, vm.LaunchpadLabelMaxChars, a.FontSize, a.Density == "compact")
}

// launchpadGridDims dynamically computes (cols, rows, tileW, tileH) from window dimensions (winW, winH),
// LaunchpadIconSize, AND LaunchpadLabelMaxChars (v0.1.6 REG-028 & REG-039):
// - Stretching the window taller dynamically grows rows (e.g. 640 -> 960 grows 4 -> 7 rows)!
// - Shortening/lengthening LaunchpadLabelMaxChars dynamically resizes tileW & cols!
func launchpadGridDims(winW, winH, iconSize, labelMaxChars int) (cols, rows int, tileW, tileH float32) {
	return gridWithAppearance(winW, winH, iconSize, labelMaxChars, 13, false)
}

func gridWithAppearance(winW, winH, iconSize, labelMaxChars, fontSize int, compact bool) (cols, rows int, tileW, tileH float32) {
	if winW < 400 {
		winW = 920
	}
	if winH < 320 {
		winH = 640
	}
	if iconSize < 28 || iconSize > 64 {
		iconSize = 40
	}
	if labelMaxChars < 6 || labelMaxChars > 28 {
		labelMaxChars = 12
	}
	minIconW := float32(iconSize) + 44
	labelW := float32(labelMaxChars)*8.5 + 24
	tileW = minIconW
	if labelW > tileW {
		tileW = labelW
	}
	if tileW < 78 {
		tileW = 78
	}
	if tileW > 240 {
		tileW = 240
	}
	tileH = float32(iconSize) + 54
	if tileH < 82 {
		tileH = 82
	}

	delta := float32(max(0, fontSize-13))
	tileW += delta * float32(labelMaxChars) * 0.55
	tileH += delta
	if compact {
		tileW = max(float32(iconSize+18), tileW-14)
		tileH -= 14
	}
	usableW := float32(winW) - 36
	if usableW < 400 {
		usableW = 400
	}
	usableH := float32(winH - launchpadChrome)
	if usableH < 200 {
		usableH = 200
	}
	const gap float32 = 6
	cols = int((usableW + gap) / (tileW + gap))
	if cols < 3 {
		cols = 3
	}
	if cols > 12 {
		cols = 12
	}
	tileW = min(tileW, (usableW-gap*float32(cols-1))/float32(cols))
	rows = int((usableH + gap) / (tileH + gap))
	if rows < 2 {
		rows = 2
	}
	if rows > 10 {
		rows = 10
	}
	return cols, rows, tileW, tileH
}

// truncateLabelRunes trims s to at most maxRunes Unicode runes with a clean "…" ellipsis (Fix #2).
func truncateLabelRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		maxRunes = 12
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 2 {
		return string(r[:maxRunes])
	}
	return strings.TrimSpace(string(r[:maxRunes-1])) + "…"
}

func (l *LauncherUI) syncLPFilterSignalFromVM(vm appcore.ViewModel) {
	want := vm.Launchpad.UnifiedFilter
	if want == "" {
		lp := vm.Launchpad
		switch {
		case lp.ActiveCategoryID == "__pinned__":
			want = "pinned"
		case lp.OriginFilter != "":
			want = "origin:" + string(lp.OriginFilter)
		case lp.ActiveCategoryID != "":
			want = "cat:" + lp.ActiveCategoryID
		default:
			want = "all"
		}
	}
	if l.lpFilterModeSig.Peek() != want {
		l.syncingLPFilter = true
		l.lpFilterModeSig.Set(want)
		l.syncingLPFilter = false
	}
}

// applyLPFilterSelection dispatches ONE SINGLE atomic ActionLaunchpadSetUnifiedFilter (Fix #4 Image 6:
// eliminates split Category+Origin race that caused dropdown ping-pong bounce!).
func (l *LauncherUI) applyLPFilterSelection(val string) {
	if l.syncingLPFilter {
		return
	}
	if val == "" {
		val = "all"
	}
	if snap := l.vm.Peek(); snap != nil && snap.Launchpad.UnifiedFilter == val {
		return
	}
	l.core.Dispatch(appcore.Action{
		Type:          appcore.ActionLaunchpadSetUnifiedFilter,
		UnifiedFilter: val,
	})
}

// Keep the editor mounted through selection, icon loads, page changes
// and previews. Replacing it underneath a dialog loses the caret and
// breaks the toolkit's focus restoration when the dialog closes.
func (l *LauncherUI) renderLaunchpadView(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	ui.Column().Key("launchpad-surface").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(10, 18),
			style.Gap(8),
			style.Overflow(style.Clip),
		).Children(func() {
		// 1. SINGLE clean horizontal control row: wide auto-focused Search + atomic Unified Select + 4 uniform 32x32 bordered icons!
		ui.Row().Key("lp-toolbar").
			Style(
				style.Width(style.Percent(100)),
				style.Align(style.Center),
				style.Gap(8),
				style.Shrink(0),
			).Children(func() {
			ui.Box().Key("lp-filter-wrap").Style(style.Grow(1), style.MinWidth(240)).Children(func() {
				l.lpInput = themedSearchField(c, uk, loc.T("search.clear"), l.lpFilterText, controls.SearchFieldOptions{
					Label:       loc.T("launchpad.search"),
					Placeholder: loc.T("launchpad.search"),
					Focus:       l.focusLP,
					OnEdit: func(composing bool) {
						l.composing.Store(composing)
						if composing || l.syncingLP {
							return
						}
						l.editQuery(appcore.ActionLaunchpadFilter, l.lpFilterText.Peek())
					},
					OnKey: l.handleLaunchpadTextKey,
				})
				l.bindPreviewSpace(l.lpInput, l.lpFilterText)
			})

			ui.Dynamic(func() {
				vm := l.vm.Get()
				if vm == nil {
					return
				}
				multiSelect := l.lpMultiSelect.Get()
				hasWSL := runtime.GOOS == "windows"
				if !hasWSL {
					for _, a := range vm.CatalogApps {
						if a.Entry.Origin == model.AppOriginWSL {
							hasWSL = true
							break
						}
					}
				}

				// Build ONE unified filter dropdown options list (v0.1.5 REG-029: NO separate "手动" tab —
				// manual apps live naturally inside Windows or WSL based on their target!).
				filterOpts := []patterns.SelectOption{
					{Value: "all", Label: loc.T("launchpad.category.all")},
					{Value: "pinned", Label: loc.T("launchpad.category.pinned")},
				}
				if hasWSL {
					filterOpts = append(filterOpts,
						patterns.SelectOption{Value: "origin:" + string(model.AppOriginWindows), Label: loc.T("category.windows")},
						patterns.SelectOption{Value: "origin:" + string(model.AppOriginWSL), Label: loc.T("category.wsl")},
					)
				}
				for _, cat := range vm.Categories {
					filterOpts = append(filterOpts, patterns.SelectOption{
						Value: "cat:" + cat.ID,
						Label: cat.Name,
					})
				}

				ui.Box().Key("lp-unified-filter").Style(style.Shrink(0)).Children(func() {
					renderThemedSelect(c, uk, l.lpFilterModeSig, loc.T("launchpad.category.all"), filterOpts, 185, false)
				})

				// Authentic deziro-ui Liquid Glass IconButton toolbar controls (v0.1.5 REG-026: ZERO flat white boxes!)
				ui.Row().Key("lp-toolbar-icons").Style(style.Align(style.Center), style.Gap(5), style.Shrink(0)).Children(func() {
					uk.toolbar().IconButton(c, svgMore, loc.T("launchpad.multiselect.toggle"), multiSelect, false).Key("lp-multi-toggle").OnClick(func() {
						l.ToggleLaunchpadMultiSelect(!multiSelect)
					})
					uk.toolbar().IconButton(c, svgRestoreEye, loc.T("hidden.title"), false, false).Key("lp-hidden-mgr").OnClick(func() {
						l.hiddenFilterText.Set("")
						l.hiddenOriginFilt.Set("")
						empty := make(map[string]bool)
						l.hiddenSelectedIDs.Set(&empty)
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalHiddenApps})
					})
					uk.toolbar().IconButton(c, svgTags, loc.T("launchpad.manage_categories"), false, false).Key("lp-manage-cats").OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalManageCategories})
					})
					uk.toolbar().IconButton(c, svgAdd, loc.T("launchpad.add_app"), false, false).Key("lp-add-app").OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp})
					})
				})
			})
		})
		ui.Dynamic(func() {
			if vm := l.vm.Get(); vm != nil {
				l.renderLaunchpadPage(c, uk, mat, sem, loc, *vm)
			}
		})
	})
}

func (l *LauncherUI) renderLaunchpadPage(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	lp := vm.Launchpad
	iconSize := vm.LaunchpadIconSize
	if iconSize < 28 || iconSize > 64 {
		iconSize = 40
	}
	labelMaxChars := vm.LaunchpadLabelMaxChars
	if labelMaxChars < 6 || labelMaxChars > 28 {
		labelMaxChars = 12
	}
	curW := l.winWidth.Get()
	curH := l.winHeight.Get()
	cols, maxRows, tileW, tileH := configuredGridDims(curW, curH, vm)
	multiSelect := l.lpMultiSelect.Get()
	selMap := *l.lpSelectedIDs.Get()

	// Unified top-level grid items (folders + ungrouped apps, already alphabetically sorted by AppCore!)
	gridItems := lp.GridItems
	if lp.Columns >= 3 && lp.Rows >= 2 {
		// While a resize is in flight, never combine the old page with a
		// new row count. AppCore publishes page and coordinates atomically.
		cols, maxRows = lp.Columns, lp.Rows
	}
	// Keep page membership stable when selecting. Only the previews in
	// multi-cell folders need a pixel estimate for their inner buttons.
	heightBudget := curH - launchpadChrome
	if multiSelect {
		heightBudget -= 56
	} else if len(pinnedShortcuts(vm)) > 0 {
		heightBudget -= 44
	}
	tileH = max(float32(iconSize)+24, float32(heightBudget)/float32(maxRows)-6)

	if !multiSelect {
		l.launchpadShortcuts(c, uk, loc, vm)
	}
	// 2. Slim Multi-Select Batch Action Bar (v0.1.5 REG-026: authentic deziro-ui Liquid Glass secondary buttons, uniform 32px!)
	if multiSelect {
		count := len(selMap)
		ui.Row().Key("lp-multiselect-bar").
			Style(
				style.Width(style.Percent(100)),
				style.Padding(6, 10),
				style.Radius(8),
				style.Background(sem.SurfaceAlt),
				style.BorderWidth(1),
				style.BorderColor(sem.Divider),
				style.Align(style.Center),
				style.Gap(8),
				style.Shrink(0),
			).Children(func() {
			ui.Text(loc.T("launchpad.multiselect.toggle")).Style(
				style.TextColor(palette.TextMuted),
				style.FontSize(12),
				style.FontWeight(style.Weight(500)),
			)
			ui.Box().Style(style.Grow(1))
			secondary(c, loc.T("launchpad.multiselect.select_page"), false).Key("lp-batch-select-page").OnClick(func() {
				next := make(map[string]bool, len(selMap)+len(lp.PageApps))
				for k, v := range selMap {
					next[k] = v
				}
				for _, a := range lp.PageApps {
					next[a.Entry.AppID] = true
				}
				l.lpSelectedIDs.Set(&next)
			})
			if count > 0 {
				primary(c, loc.Tf("launchpad.multiselect.hide_selected", count), false).Key("lp-batch-hide-selected").OnClick(func() {
					ids := make([]string, 0, len(selMap))
					for id, ok := range selMap {
						if ok {
							ids = append(ids, id)
						}
					}
					if len(ids) > 0 {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionBatchHideApps, AppIDs: ids})
					}
					l.ToggleLaunchpadMultiSelect(false)
				})
			} else {
				secondary(c, loc.Tf("launchpad.multiselect.hide_selected", count), true).Key("lp-batch-hide-selected")
			}
			secondary(c, loc.T("launchpad.multiselect.cancel"), false).Key("lp-batch-cancel").OnClick(func() {
				l.ToggleLaunchpadMultiSelect(false)
			})
		})
	}

	// 3. Fixed Non-Scrolling Viewport Grid (supports Apps + 1x1/2x1/2x2 Drag-and-Drop Folders + Wheel paging!)
	pageBody := func() {
		if vm.Modal == appcore.ModalHiddenApps {
			ui.Box().Style(style.Grow(1))
			return
		}
		if len(gridItems) == 0 {
			ui.Column().Key("lp-empty").
				Style(
					style.Grow(1),
					style.Width(style.Percent(100)),
					style.Justify(style.Center),
					style.Align(style.Center),
					style.Gap(10),
				).Children(func() {
				ui.Icon(svgLaunchpad).Style(style.Width(32), style.Height(32), style.TextColor(palette.TextMuted.Alpha(0.5)))
				ui.Text(loc.T("launchpad.empty")).Style(
					style.TextColor(palette.TextMuted),
					style.FontSize(13),
					style.FontWeight(style.Weight(500)),
				)
				primary(c, loc.T("launchpad.add_app"), false).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp})
				})
			})
			return
		}

		gridW := float32(cols)*(tileW+6) - 6
		rowPercent := float32(100) / float32(maxRows)
		ui.Column().Key(fmt.Sprintf("lp-grid-p%d-s%d-l%d-c%d-r%d", lp.Page, iconSize, labelMaxChars, cols, maxRows)).
			Role(ui.RoleList).Label(loc.T("launchpad.title")).
			OnDrop(func(d lpDragApp, _ ui.Point) {
				for _, f := range lp.Folders {
					for _, member := range f.Apps {
						if member.Entry.AppID == d.AppID {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveAppFromFolder, FolderID: f.Folder.ID, AppID: d.AppID})
							return
						}
					}
				}
			}).
			Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0), style.Align(style.Center), style.Justify(style.Start)).
			Children(func() {
				ui.Box().Key("lp-grid-cells").Style(style.Width(gridW), style.Grow(1), style.MinHeight(0)).Children(func() {
					for _, gi := range gridItems {
						w := float32(gi.ColumnSpan)*(tileW+6) - 6
						h := style.Percent(float32(gi.RowSpan) * rowPercent)
						key := gi.Key()
						if key == "" {
							continue
						}
						ui.Box().Key("lp-cell-"+key).Style(
							style.Position(style.Absolute), style.Left(float32(gi.Column)*(tileW+6)), style.Top(style.Percent(float32(gi.Row)*rowPercent)),
							style.Width(w), style.Height(h), style.Padding(3, 0), style.Shrink(0),
						).Children(func() {
							if gi.Folder != nil {
								l.renderLaunchpadFolderTile(c, uk, mat, sem, loc, *gi.Folder, iconSize, labelMaxChars, gi.ColumnSpan, tileW, tileH)
							} else {
								l.renderLaunchpadTile(c, uk, mat, sem, loc, *gi.App, iconSize, labelMaxChars, tileW, multiSelect, selMap[gi.App.Entry.AppID])
							}
						})
					}
				})
			})
		// The next page has lower priority than all currently visible tiles.
		if !vm.Config.ReduceEffects() && lp.Page+1 < lp.TotalPages && lp.OpenFolderID == "" {
			l.prefetchPage(lp)
		}
	}

	controls.WheelHotZone(c, func(ev ui.ScrollEvent) {
		if l.HasOpenContextMenu() || vm.Modal != appcore.ModalNone || lp.OpenFolderID != "" {
			return
		}
		delta := ev.DY
		if delta == 0 {
			delta = ev.DX
		}
		if delta > 0 && lp.Page+1 < lp.TotalPages {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: lp.Page + 1})
		} else if delta < 0 && lp.Page > 0 {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: lp.Page - 1})
		}
	}, pageBody).Style(
		style.Grow(1),
		style.Width(style.Percent(100)),
		style.MinHeight(0),
		style.Overflow(style.Clip),
	)

	// 4. Compact Bottom Pagination Dock: < icon + clickable dots + page indicator + > icon
	ui.Row().Key("lp-pagination-dock").
		Style(
			style.Width(style.Percent(100)),
			style.Height(32),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Gap(10),
			style.Shrink(0),
		).Children(func() {
		prev := uk.toolbar().IconButton(c, svgBack, loc.T("launchpad.prev_page"), false, lp.Page <= 0).Key("lp-prev").OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: lp.Page - 1})
		})

		l.pageDrop(prev, lp, lp.Page-1)
		ui.Row().Key("lp-page-dots").Tooltip(loc.T("launchpad.drag_hint")).
			Style(
				style.Align(style.Center),
				style.Gap(6),
				style.Padding(1, 8),
				style.Radius(999),
				style.Background(sem.SurfaceAlt),
				style.BorderWidth(1),
				style.BorderColor(sem.Divider),
			).Children(func() {
			maxDots := lp.TotalPages
			if maxDots > 10 {
				maxDots = 10
			}
			first := max(0, min(lp.Page-maxDots/2, lp.TotalPages-maxDots))
			for i := 0; i < maxDots; i++ {
				pageIdx := first + i
				active := pageIdx == lp.Page
				dotW := float32(7)
				dotBg := palette.TextMuted.Alpha(0.35)
				if active {
					dotW = 20
					dotBg = palette.Accent
				}
				dot := ui.ButtonBase().Key(fmt.Sprintf("lp-dot-%d", pageIdx)).
					Label(loc.Tf("launchpad.page_indicator", pageIdx+1, lp.TotalPages)).
					Tooltip(loc.Tf("launchpad.page_indicator", pageIdx+1, lp.TotalPages)).
					Style(style.Width(max(16, dotW)), style.Height(22), style.Radius(10), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(sem.AccentSoft))).
					OnClick(func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: pageIdx}) })
				l.pageDrop(dot, lp, pageIdx)
				dot.Children(func() {
					ui.Box().PassThrough(true).Style(style.Width(dotW), style.Height(7), style.Radius(999), style.Dynamic(func() style.Attr {
						if l.lpHoverDropKey.Get() == fmt.Sprintf("page:%d", pageIdx) {
							return style.Background(palette.Accent)
						}
						return style.Background(dotBg)
					}))
				})
			}
			ui.Text(loc.Tf("launchpad.page_indicator", lp.Page+1, lp.TotalPages)).Style(
				style.TextColor(palette.TextMuted),
				style.FontSize(float32(max(10, mat.Tokens.FontSize-2))),
				style.Margin(0, 0, 0, 4),
			)
		})

		next := uk.toolbar().IconButton(c, svgChevronRight, loc.T("launchpad.next_page"), false, lp.Page+1 >= lp.TotalPages).Key("lp-next").OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: lp.Page + 1})
		})
		l.pageDrop(next, lp, lp.Page+1)
	})
}

func effectiveLaunchpadLabel(app appcore.AppItemView) string {
	if strings.TrimSpace(app.LaunchpadLabel) != "" {
		return strings.TrimSpace(app.LaunchpadLabel)
	}
	if aliases := app.Override.AllAliases(); len(aliases) > 0 {
		return aliases[0]
	}
	return app.Entry.DisplayName
}

func (l *LauncherUI) renderLaunchpadTile(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, app appcore.AppItemView, iconSize int, labelMaxChars int, tileW float32, multiSelect bool, checked bool) {
	palette := c.Theme()
	item := app.SearchItem
	menuKey := "lp:" + app.Entry.AppID
	menuOpen := l.contextMenuSignal(menuKey)
	dropKey := "app:" + app.Entry.AppID

	primaryLabel := effectiveLaunchpadLabel(app)
	displayLabel := truncateLabelRunes(primaryLabel, labelMaxChars)
	tooltip := app.Entry.DisplayName
	if primaryLabel != "" && primaryLabel != app.Entry.DisplayName {
		tooltip = primaryLabel + " (" + app.Entry.DisplayName + ")"
	}

	tile := ui.Column().Key("lp-tile-"+app.Entry.AppID).
		Role(ui.RoleListItem).
		Label(primaryLabel).
		AccessSelected(func() bool { return l.lpCursor.Get() == dropKey || multiSelect && checked }).
		Tooltip(tooltip).
		Style(
			style.Width(tileW),
			style.Shrink(0),
			style.Height(style.Percent(100)),
			style.Padding(6, 6),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Gap(5),
			style.Radius(10),
			style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				if l.lpHoverDropKey.Get() == dropKey {
					return style.Of(
						style.Background(sem.AccentSoft),
						style.BorderWidth(2),
						style.BorderColor(palette.Accent),
					)
				}
				if l.lpCursor.Get() == dropKey || multiSelect && checked {
					return style.Of(
						style.Background(sem.AccentSoft),
						style.BorderWidth(1),
						style.BorderColor(palette.Accent),
					)
				}
				return style.Of(
					style.Background(style.Transparent),
					style.BorderWidth(1),
					style.BorderColor(style.Transparent),
					style.Hover(style.Background(mat.RowHoverBg)),
				)
			}),
		).OnClick(func() {
		if multiSelect {
			toggleSelection(l.lpSelectedIDs, app.Entry.AppID)
			return
		}
		l.core.Dispatch(appcore.Action{
			Type:       appcore.ActionInvokeItem,
			ResultID:   item.ResultID,
			ItemAction: model.ActionLaunch,
		})
	})

	l.gridDrop(tile, lpDragApp{AppID: app.Entry.AppID}, dropKey, loc)
	uk.AttachContextMenu(c, tile, menuOpen, func() []controls.ContextAction {
		return l.buildAppTileContextActions(loc, app)
	})

	sz := float32(iconSize)
	tile.Children(func() {
		l.renderAppIconBox(item, primaryLabel, sz, palette, sem)

		ui.Row().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(4), style.MaxWidth(style.Percent(100))).Children(func() {
			if multiSelect {
				boxBg := style.Transparent
				boxBorder := palette.TextMuted.Alpha(0.5)
				if checked {
					boxBg = palette.Accent.Alpha(1.0)
					boxBorder = palette.Accent.Alpha(1.0)
				}
				ui.Box().Style(
					style.Width(13),
					style.Height(13),
					style.Radius(3),
					style.Background(boxBg),
					style.BorderWidth(1.5),
					style.BorderColor(boxBorder),
					style.Shrink(0),
				)
			} else if app.Override.Pinned {
				ui.Box().Style(style.Width(5), style.Height(5), style.Radius(999), style.Background(palette.Accent), style.Shrink(0))
			}
			ui.Text(displayLabel).Style(
				style.TextColor(palette.Text),
				style.FontSize(float32(max(10, mat.Tokens.FontSize-2))),
				style.FontWeight(style.Weight(500)),
				style.MaxLines(1),
				style.Ellipsis("…"),
			)
			if app.Entry.Origin == model.AppOriginWSL {
				ui.Box().Style(
					style.Padding(0, 4),
					style.Radius(3),
					style.Background(sem.BadgeBg),
					style.Shrink(0),
				).Children(func() {
					ui.Text(loc.T("badge.wsl")).Style(style.TextColor(palette.TextMuted), style.FontSize(9), style.FontWeight(style.Weight(600)))
				})
			}
		})
	})
}

// renderLaunchpadFolderTile renders a macOS/iPadOS Launchpad Folder in 1x1, 2x1, or 2x2 size.
func (l *LauncherUI) renderLaunchpadFolderTile(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, fv appcore.LaunchpadFolderView, iconSize int, labelMaxChars int, colSpan int, tileW, tileH float32) {
	palette := c.Theme()
	folder := fv.Folder
	dropKey := "folder:" + folder.ID
	menuOpen := l.contextMenuSignal("lp-folder:" + folder.ID)

	tile := ui.Column().Key("lp-folder-"+folder.ID).
		Role(ui.RoleListItem).
		Label(folder.Name).
		AccessSelected(func() bool { return l.lpCursor.Get() == dropKey }).
		Tooltip(folder.Name).
		Style(
			style.Width(tileW*float32(colSpan)+6*float32(colSpan-1)),
			style.Shrink(0),
			style.Height(style.Percent(100)),
			style.Padding(6, 8),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Gap(5),
			style.Radius(12),
			style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				if l.lpHoverDropKey.Get() == dropKey || l.lpCursor.Get() == dropKey {
					return style.Of(
						style.Background(sem.AccentSoft),
						style.BorderWidth(2),
						style.BorderColor(palette.Accent),
					)
				}
				return style.Of(
					style.Background(sem.SurfaceAlt),
					style.BorderWidth(1),
					style.BorderColor(mat.RowBorder),
					style.Hover(style.Background(mat.RowHoverBg)),
				)
			}),
		).OnClick(func() {
		l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: folder.ID})
	})

	l.gridDrop(tile, lpDragApp{FolderID: folder.ID}, dropKey, loc)
	uk.AttachContextMenu(c, tile, menuOpen, func() []controls.ContextAction {
		return []controls.ContextAction{
			{
				Label: loc.T("folder.rename"),
				Run: func() {
					l.folderRenameID = folder.ID
					l.folderRenameInput.Set(folder.Name)
					l.folderRenaming.Set(true)
					l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: folder.ID})
				},
			},
			{
				Label: loc.T("folder.size") + ": " + loc.T("folder.size.1x1"),
				Run: func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: folder.ID, FolderSize: model.FolderSize1x1})
				},
			},
			{
				Label: loc.T("folder.size") + ": " + loc.T("folder.size.2x1"),
				Run: func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: folder.ID, FolderSize: model.FolderSize2x1})
				},
			},
			{
				Label: loc.T("folder.size") + ": " + loc.T("folder.size.2x2"),
				Run: func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionResizeLaunchpadFolder, FolderID: folder.ID, FolderSize: model.FolderSize2x2})
				},
			},
			{
				Label: loc.T("folder.ungroup"),
				Run: func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteLaunchpadFolder, FolderID: folder.ID})
				},
			},
		}
	})

	sz := float32(iconSize)
	tile.Children(func() {
		switch folder.Size {
		case model.FolderSize2x1, model.FolderSize2x2:
			rows, columns := 1, 4
			if folder.Size == model.FolderSize2x2 {
				rows, columns = 2, 2
			}
			columns = min(columns, max(1, len(fv.Apps)))
			limit := min(rows*columns, len(fv.Apps))
			cellW := (tileW*2 - 20) / float32(columns)
			cellH := (tileH*float32(rows) - 38) / float32(rows)
			miniSz := max(16, min(sz, cellW-8, cellH-4))
			ui.Column().Key("lp-folder-preview-"+folder.ID).Style(style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				for row := 0; row < rows && row*columns < limit; row++ {
					ui.Row().Style(style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						for col := 0; col < columns; col++ {
							idx := row*columns + col
							if idx >= limit {
								ui.Box().Style(style.Width(cellW), style.Height(cellH))
								continue
							}
							app := fv.Apps[idx]
							id, lbl := app.Entry.AppID, effectiveLaunchpadLabel(app)
							child := ui.ButtonBase().Key("folder-direct-"+id).Label(lbl).Tooltip(lbl).Style(
								style.Width(cellW), style.Height(cellH), style.Radius(10), style.Cursor(style.CursorPointer), style.Justify(style.Center), style.Align(style.Center),
								style.Hover(style.Background(mat.RowHoverBg)), style.Dynamic(func() style.Attr {
									if l.lpMultiSelect.Get() && (*l.lpSelectedIDs.Get())[id] {
										return style.Background(sem.AccentSoft)
									}
									return style.Background(style.Transparent)
								}),
							).OnClick(func() { l.activateFolderApp(app) })
							if !l.lpMultiSelect.Peek() {
								child.Drag(lpDragApp{AppID: id})
							}
							l.attachFolderActions(c, uk, child, loc, folder.ID, app, "direct")
							child.Children(func() {
								if rows == 2 && cellH >= 55 {
									ui.Column().Style(style.Align(style.Center), style.Gap(3), style.MaxWidth(cellW-4)).Children(func() {
										l.renderAppIconBox(app.SearchItem, lbl, min(miniSz, cellH-22), palette, sem)
										ui.Text(truncateLabelRunes(lbl, labelMaxChars)).Style(style.TextColor(palette.Text), style.FontSize(11), style.MaxWidth(cellW-6), style.MaxLines(1), style.Ellipsis("…"))
									})
								} else {
									l.renderAppIconBox(app.SearchItem, lbl, miniSz, palette, sem)
								}
							})
						}
					})
				}
			})
		default:
			miniSz := (sz - 10) / 2
			if miniSz < 12 {
				miniSz = 12
			}
			ui.Column().Style(
				style.Width(sz),
				style.Height(sz),
				style.Padding(4),
				style.Gap(2),
				style.Radius(sz*0.26),
				style.Background(mat.RowBg),
				style.BorderWidth(1),
				style.BorderColor(sem.Divider),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.Shrink(0),
			).Children(func() {
				for r := 0; r < 2; r++ {
					ui.Row().Style(style.Gap(2), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						for col := 0; col < 2; col++ {
							idx := r*2 + col
							if idx < len(fv.Apps) {
								a := fv.Apps[idx]
								l.renderAppIconBox(a.SearchItem, effectiveLaunchpadLabel(a), miniSz, palette, sem)
							} else {
								ui.Box().Style(style.Width(miniSz), style.Height(miniSz))
							}
						}
					})
				}
			})
		}

		ui.Row().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(4), style.MaxWidth(style.Percent(100))).Children(func() {
			ui.Text(truncateLabelRunes(folder.Name, labelMaxChars)).Style(style.MinWidth(0), style.Shrink(1),
				style.TextColor(palette.Text),
				style.FontSize(float32(max(10, mat.Tokens.FontSize-2))),
				style.FontWeight(style.Weight(600)),
				style.MaxLines(1),
				style.Ellipsis("…"),
			)
			ui.Box().Style(style.Padding(0, 4), style.Radius(999), style.Background(sem.BadgeBg), style.Shrink(0)).Children(func() {
				ui.Text(fmt.Sprintf("%d ›", len(fv.Apps))).Style(style.TextColor(palette.TextMuted), style.FontSize(9), style.FontWeight(style.Weight(600)))
			})
		})
	})
}

func (l *LauncherUI) activateFolderApp(app appcore.AppItemView) {
	if l.lpMultiSelect.Peek() {
		toggleSelection(l.lpSelectedIDs, app.Entry.AppID)
		return
	}
	l.core.Dispatch(appcore.Action{Type: appcore.ActionInvokeItem, ResultID: app.SearchItem.ResultID, ItemAction: model.ActionLaunch})
}

func (l *LauncherUI) attachFolderActions(c *ui.Context, uk desktopKit, tile ui.Element, loc i18n.Localizer, folderID string, app appcore.AppItemView, scope string) {
	id := app.Entry.AppID
	uk.AttachContextMenu(c, tile, l.contextMenuSignal(scope+":"+folderID+":"+id), func() []controls.ContextAction {
		actions := []controls.ContextAction{
			{Label: loc.T("action.launch"), Run: func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionInvokeItem, ResultID: app.SearchItem.ResultID, ItemAction: model.ActionLaunch})
			}},
			{Label: loc.T("folder.remove_app"), Run: func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveAppFromFolder, FolderID: folderID, AppID: id})
			}},
			{Label: loc.T("action.hide_app"), Run: func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionHideApp, AppID: id}) }},
		}
		if app.Entry.SourceKind == model.AppSourceManual {
			actions = append(actions, l.removeManualAction(loc, id))
		}
		return actions
	})
}

func (l *LauncherUI) renderFolderOverlay(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	openID := vm.Launchpad.OpenFolderID
	if openID == "" {
		return
	}
	var active *appcore.LaunchpadFolderView
	for i := range vm.Launchpad.Folders {
		if vm.Launchpad.Folders[i].Folder.ID == openID {
			cp := vm.Launchpad.Folders[i]
			active = &cp
			break
		}
	}
	if active == nil {
		return
	}
	labelMaxChars := vm.LaunchpadLabelMaxChars
	if labelMaxChars < 6 || labelMaxChars > 28 {
		labelMaxChars = 12
	}
	palette := c.Theme()

	width, height := l.winWidth.Get(), l.winHeight.Get()
	multi, selected := l.lpMultiSelect.Get(), l.lpSelectedIDs.Get()
	commitRename := func() {
		name := strings.TrimSpace(l.folderRenameInput.Peek())
		l.folderRenaming.Set(false)
		if name != "" && name != active.Folder.Name {
			l.core.Dispatch(appcore.Action{
				Type:     appcore.ActionRenameLaunchpadFolder,
				FolderID: active.Folder.ID,
				Name:     name,
			})
		}
	}

	ui.Overlay(func() {
		// Dimmed backdrop (click outside folder card closes overlay cleanly)
		ui.Box().Key("tablet-folder-backdrop").
			Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Right(0),
				style.Bottom(0),
				style.Left(0),
				style.Background(mat.dialogBackdrop()),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.ZIndex(80),
			).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: ""})
		}).Children(func() {
			cols := folderColumns(len(active.Apps), width)
			size := float32(max(30, min(54, vm.LaunchpadIconSize)))
			cellH := size + float32(max(40, mat.Tokens.FontSize+26))
			bodyH := min(float32(max(108, min(380, height-176))), float32((len(active.Apps)+cols-1)/cols)*(cellH+8))
			card := mat.dialogSurface(c).Style(mat.underlay(c, func() bool { return l.previewSig.Get() != nil })).Key("tablet-folder-card").
				Role(ui.RoleDialog).
				Label(active.Folder.Name).
				Style(
					style.Width(530),
					style.MaxWidth(style.Percent(92)),
					style.Padding(18),
					style.Gap(14),
				).OnClick(func() {
				// Stop click propagation to backdrop
			})

			card.Children(func() {

				// Tablet Folder Top Bar: Clickable Title (inline rename!) + Size pills + Dissolve icon + single Close (×) icon!
				ui.Row().Key("tablet-folder-header").
					Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).
					Children(func() {
						ui.Dynamic(func() {
							if l.folderRenaming.Get() {
								ui.Row().Key("tablet-folder-rename-row").Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(6)).Children(func() {
									inp := uk.inputs().TextField(c, l.folderRenameInput, loc.T("folder.rename")).
										Placeholder(loc.T("folder.default_name")).
										AutoFocus()
									inp.Style(style.Grow(1), style.MinWidth(0))
									inp.OnKey(func(k ui.KeyEvent) bool {
										if k.Key == ui.KeyEnter {
											commitRename()
											return true
										}
										if k.Key == ui.KeyEscape {
											l.folderRenameInput.Set(active.Folder.Name)
											l.folderRenaming.Set(false)
											return true
										}
										return false
									})
									primary(c, loc.T("modal.save"), false).Key("folder-rename-save").OnClick(commitRename)
								})
							} else {
								ui.ButtonBase().Key("tablet-folder-title-btn").
									Label(active.Folder.Name).
									Tooltip(loc.T("folder.click_to_rename")).
									Style(
										style.Grow(1),
										style.MinWidth(0),
										style.Padding(4, 8),
										style.Radius(8),
										style.Align(style.Center),
										style.Justify(style.Start),
										style.Gap(6),
										style.Cursor(style.CursorPointer),
										style.Hover(style.Background(palette.SurfaceHover)),
									).OnClick(func() {
									l.folderRenameInput.Set(active.Folder.Name)
									l.folderRenaming.Set(true)
								}).Children(func() {
									ui.Text(active.Folder.Name).Style(
										style.TextColor(palette.Text),
										style.FontSize(17),
										style.FontWeight(style.Weight(700)),
										style.MaxLines(1),
										style.Ellipsis("…"),
									).PassThrough(true)
									ui.Icon(svgEdit).Style(style.Width(13), style.Height(13), style.TextColor(palette.TextMuted)).PassThrough(true)
								})
							}
						})

						// Authentic deziro-ui segmented 1x1 / 2x1 / 2x2 size switcher (v0.1.5 REG-026)
						if width >= 490 {
							ui.Box().Key("tablet-folder-sizes").Hidden(l.folderRenaming.Get).Style(style.Shrink(0)).Children(func() {
								sizeOpts := []controls.RadioOption{
									{Value: string(model.FolderSize1x1), Label: loc.T("folder.size.1x1")},
									{Value: string(model.FolderSize2x1), Label: loc.T("folder.size.2x1")},
									{Value: string(model.FolderSize2x2), Label: loc.T("folder.size.2x2")},
								}
								uk.form().Choices(c, loc.T("folder.size"), func() string {
									return string(active.Folder.Size)
								}, sizeOpts, true, nil, func(val string) {
									l.core.Dispatch(appcore.Action{
										Type:       appcore.ActionResizeLaunchpadFolder,
										FolderID:   active.Folder.ID,
										FolderSize: model.FolderSize(val),
									})
								})
							})

						}
						// Authentic deziro-ui Liquid Glass top-right Dissolve & single Close icon buttons!
						uk.toolbar().IconButton(c, svgUngroup, loc.T("folder.ungroup"), false, false).Key("folder-ungroup-btn").OnClick(func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteLaunchpadFolder, FolderID: active.Folder.ID})
						})
						uk.toolbar().IconButton(c, svgClose, loc.T("nav.close"), false, false).Key("folder-close-btn").OnClick(func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: ""})
						})
					})

				ui.ScrollView().Key("tablet-folder-grid-scroll").Style(style.Width(style.Percent(100)), style.Height(bodyH)).Children(func() {
					ui.Box().Key("tablet-folder-icon-grid").Style(style.Width(style.Percent(100)), style.MaxWidth(float32(cols*155)), style.AlignSelf(style.Center), style.Columns(style.Repeat(cols, style.Fr(1))), style.Gap(8), style.Padding(4)).Children(func() {
						for _, app := range active.Apps {
							id, lbl := app.Entry.AppID, effectiveLaunchpadLabel(app)
							bg, edge := sem.SurfaceAlt, mat.Hairline
							if multi && (*selected)[id] {
								bg, edge = sem.AccentSoft, palette.Accent
							}
							focused := func() bool { return l.lpCursor.Get() == app.SearchItem.ResultID }
							tile := ui.Column().Key("folder-app-"+id).Role(ui.RoleButton).Label(lbl).Tooltip(lbl).AccessSelected(focused).Style(
								style.MinWidth(0), style.Height(cellH), style.Padding(4), style.Radius(13), style.Align(style.Center), style.Justify(style.Center), style.Gap(6),
								style.BorderWidth(1), style.Cursor(style.CursorPointer), style.Dynamic(func() style.Attr {
									if focused() {
										return style.Of(style.Background(sem.AccentSoft), style.BorderColor(palette.Accent))
									}
									return style.Of(style.Background(bg), style.BorderColor(edge), style.Hover(style.Background(mat.RowHoverBg)))
								}),
							).OnClick(func() { l.activateFolderApp(app) })
							ui.Watch(focused, func(active, _ bool) {
								if active {
									c.Post(func() { tile.ScrollIntoView(ui.ScrollIntoViewOptions{}) })
								}
							})
							l.attachFolderActions(c, uk, tile, loc, openID, app, "inside")
							if !multi {
								tile.Drag(lpDragApp{AppID: id})
							}
							tile.Children(func() {
								l.renderAppIconBox(app.SearchItem, lbl, size, palette, sem)
								ui.Text(truncateLabelRunes(lbl, labelMaxChars)).Style(style.TextColor(palette.Text), style.FontSize(float32(max(10, mat.Tokens.FontSize-2))), style.FontWeight(style.Weight(500)), style.MaxLines(1), style.MaxWidth(style.Percent(100)), style.Ellipsis("…"))
							})
						}
					})
				})
				if !multi {
					ui.Box().Key("folder-drag-out").Style(style.Width(style.Percent(100)), style.Height(32), style.Radius(10), style.Align(style.Center), style.Justify(style.Center),
						style.Dynamic(func() style.Attr {
							if l.lpHoverDropKey.Get() == "outside" {
								return style.Background(sem.AccentSoft)
							}
							return style.Background(sem.SurfaceAlt)
						})).
						OnDragOver(func(_ lpDragApp, over bool) {
							if over {
								l.lpHoverDropKey.Set("outside")
							} else {
								l.lpHoverDropKey.Set("")
							}
						}).
						OnDrop(func(d lpDragApp, _ ui.Point) {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveAppFromFolder, FolderID: openID, AppID: d.AppID})
						}).
						Children(func() {
							ui.Text(loc.T("folder.drag_out")).Style(style.TextColor(palette.Text), style.FontSize(12))
						})
				}
			})
		})
	})
}

func (l *LauncherUI) prefetchPage(lp appcore.LaunchpadViewModel) {
	left := 48
	for _, tile := range lp.AllGridItems {
		if tile.Page > lp.Page+1 || left == 0 {
			break
		}
		if tile.Page != lp.Page+1 {
			continue
		}
		if tile.App != nil {
			l.queueItemIcon(tile.App.SearchItem, 48, true)
			left--
		} else if tile.Folder != nil {
			for _, app := range tile.Folder.Apps[:min(4, left, len(tile.Folder.Apps))] {
				l.queueItemIcon(app.SearchItem, 48, true)
				left--
			}
		}
	}
}

func (l *LauncherUI) renderAppIconBox(item model.SearchItem, displayName string, sz float32, palette *ui.Theme, sem SemanticColors) {
	iconPx := int(sz)
	if iconPx < 16 {
		iconPx = 16
	}
	ui.Box().Style(
		style.Width(sz),
		style.Height(sz),
		style.Justify(style.Center),
		style.Align(style.Center),
		style.Shrink(0),
	).Children(func() {
		ui.Dynamic(func() {
			_ = l.iconRev.Get()
			if bmp := l.resolveItemIcon(item, iconPx); bmp != nil {
				ui.Image(bmp).Style(style.Width(sz), style.Height(sz))
			} else {
				monogram := firstRuneUpper(displayName)
				ui.Box().Style(
					style.Width(sz),
					style.Height(sz),
					style.Radius(sz*0.26),
					style.Background(sem.AccentSoft),
					style.Justify(style.Center),
					style.Align(style.Center),
				).Children(func() {
					ui.Text(monogram).Style(
						style.TextColor(palette.Accent),
						style.FontSize(sz*0.44),
						style.FontWeight(style.Weight(700)),
					)
				})
			}
		})
	})
}

func firstRuneUpper(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "D"
	}
	r, _ := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r))
}

func (l *LauncherUI) renderFlatPill(key, label string, active bool, palette *ui.Theme, sem SemanticColors, onClick func()) {
	bg := sem.SurfaceAlt
	fg := palette.TextMuted
	borderCol := sem.Divider
	if active {
		bg = palette.Accent
		fg = style.Hex("#ffffff")
		borderCol = palette.Accent
	}
	ui.ButtonBase().
		Key(key).
		Role(ui.RoleToggleButton).
		Label(label).
		Checked(active).
		FocusRing(true).
		Style(
			style.Height(26),
			style.Padding(0, 10),
			style.Radius(999),
			style.Background(bg),
			style.BorderWidth(1),
			style.BorderColor(borderCol),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Shrink(0),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(func() style.Color {
				if active {
					return palette.Accent
				}
				return palette.SurfaceHover
			}())),
		).OnClick(onClick).Children(func() {
		ui.Text(label).Style(
			style.TextColor(fg),
			style.FontSize(12),
			style.FontWeight(style.Weight(500)),
		).PassThrough(true)
	})
}
