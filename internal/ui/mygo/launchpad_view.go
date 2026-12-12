package mygoui

import (
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// lpDragApp is the typed drag-and-drop payload when dragging an app tile onto another app or folder.
type lpDragApp struct {
	AppID string
}

// launchpadGridDims returns exact non-scrolling (cols, rows) fitting cleanly inside the 920x640 viewport
// for any Launchpad icon size (28..64px) with ZERO vertical scrollbar!
func launchpadGridDims(iconSize int) (cols, rows int) {
	if iconSize <= 0 {
		iconSize = 40
	}
	switch {
	case iconSize <= 34:
		return 7, 4
	case iconSize <= 48:
		return 6, 4
	default:
		return 5, 3
	}
}

func (l *LauncherUI) syncLPFilterSignalFromVM(vm appcore.ViewModel) {
	lp := vm.Launchpad
	want := "all"
	switch {
	case lp.ActiveCategoryID == "__pinned__":
		want = "pinned"
	case lp.OriginFilter != "":
		want = "origin:" + string(lp.OriginFilter)
	case lp.ActiveCategoryID != "":
		want = "cat:" + lp.ActiveCategoryID
	}
	if l.lpFilterModeSig.Peek() != want {
		l.syncingLPFilter = true
		l.lpFilterModeSig.Set(want)
		l.syncingLPFilter = false
	}
}

func (l *LauncherUI) applyLPFilterSelection(val string) {
	if l.syncingLPFilter {
		return
	}
	switch {
	case val == "" || val == "all":
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetOriginFilter, OriginFilter: ""})
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: ""})
	case val == "pinned":
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetOriginFilter, OriginFilter: ""})
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: "__pinned__"})
	case strings.HasPrefix(val, "origin:"):
		orig := model.AppOrigin(strings.TrimPrefix(val, "origin:"))
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: ""})
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetOriginFilter, OriginFilter: orig})
	case strings.HasPrefix(val, "cat:"):
		catID := strings.TrimPrefix(val, "cat:")
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetOriginFilter, OriginFilter: ""})
		l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: catID})
	}
}

// renderLaunchpadView renders the fixed, non-scrolling paged Launchpad tab inside the unified window (v0.1.3):
// - ONE clean single-row control bar: generous wide search + ONE unified category/origin uikit.Select + action icons!
// - macOS/iPadOS Drag-and-Drop Folders (1x1 / 2x1 / 2x2) + luminous drop-merge ring + themed Folder Overlay!
// - Pure O(1) non-blocking cached icons, adjustable 28..64px size, multi-select batch hide, right-click menu.
func (l *LauncherUI) renderLaunchpadView(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	lp := vm.Launchpad
	iconSize := vm.LaunchpadIconSize
	if iconSize < 28 || iconSize > 64 {
		iconSize = 40
	}
	cols, maxRows := launchpadGridDims(iconSize)
	multiSelect := l.lpMultiSelect.Get()
	selMap := *l.lpSelectedIDs.Get()

	hasWSL := runtime.GOOS == "windows"
	if !hasWSL {
		for _, a := range vm.CatalogApps {
			if a.Entry.Origin == model.AppOriginWSL {
				hasWSL = true
				break
			}
		}
	}

	// Build ONE unified filter dropdown options list (eliminates 2-row pill clutter from Image 2!)
	filterOpts := []uikit.SelectOption{
		{Value: "all", Label: loc.T("launchpad.category.all")},
		{Value: "pinned", Label: loc.T("launchpad.category.pinned")},
	}
	if hasWSL {
		filterOpts = append(filterOpts,
			uikit.SelectOption{Value: "origin:" + string(model.AppOriginWindows), Label: loc.T("category.windows")},
			uikit.SelectOption{Value: "origin:" + string(model.AppOriginWSL), Label: loc.T("category.wsl")},
			uikit.SelectOption{Value: "origin:" + string(model.AppOriginManual), Label: loc.T("launchpad.origin.manual")},
		)
	}
	for _, cat := range vm.Categories {
		filterOpts = append(filterOpts, uikit.SelectOption{
			Value: "cat:" + cat.ID,
			Label: cat.Name,
		})
	}

	// Unified top-level grid items (folders + ungrouped apps)
	gridItems := lp.GridItems
	if len(gridItems) == 0 && len(lp.PageApps) > 0 {
		gridItems = make([]appcore.LaunchpadGridItem, len(lp.PageApps))
		for i := range lp.PageApps {
			a := lp.PageApps[i]
			gridItems[i] = appcore.LaunchpadGridItem{Kind: "app", App: &a}
		}
	}

	ui.Column().Key("launchpad-surface").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(10, 18),
			style.Gap(8),
			style.Overflow(style.Clip),
		).Children(func() {
		// 1. SINGLE clean horizontal control row: wide SearchField + ONE unified filter Select + compact action buttons!
		ui.Row().Key("lp-toolbar").
			Style(
				style.Width(style.Percent(100)),
				style.Align(style.Center),
				style.Gap(8),
				style.Shrink(0),
			).Children(func() {
			// Generous wide search box (Grow(1), MinWidth(240) — fixes cramped Image 2 search!)
			ui.Box().Key("lp-filter-wrap").Style(style.Grow(1), style.MinWidth(240)).Children(func() {
				uk.ClipboardSearch(c, uikit.HeaderOptions{
					Query:       l.lpFilterText,
					Placeholder: loc.T("launchpad.search"),
					FocusQuery:  l.focusLP,
					OnQueryEdit: func(composing bool) {
						l.composing.Store(composing)
						if composing || l.syncingLP {
							return
						}
						next := l.lpFilterText.Peek()
						if next == l.vm.Peek().Launchpad.FilterQuery {
							return
						}
						l.core.Dispatch(appcore.Action{
							Type:  appcore.ActionLaunchpadFilter,
							Query: next,
						})
					},
					OnQueryKey: l.handleLaunchpadTextKey,
				})
			})

			// Unified Category / Windows / WSL / Manual filter dropdown (replaces 2 rows of pills!)
			ui.Box().Key("lp-unified-filter").Style(style.Width(160), style.Shrink(0)).Children(func() {
				uk.Select(c, l.lpFilterModeSig, loc.T("launchpad.category.all"), filterOpts, false)
			})

			// Compact right action icon buttons: Multi-select, Hidden Apps Manager, Categories, Add App
			uk.IconButton(c, "manage", loc.T("launchpad.multiselect.toggle"), multiSelect, false).Key("lp-multi-toggle").OnClick(func() {
				l.ToggleLaunchpadMultiSelect(!multiSelect)
			})
			renderIconBtn("lp-hidden-mgr", svgRestoreEye, loc.T("hidden.title"), 30, palette, sem, false, false, false, func() {
				l.hiddenFilterText.Set("")
				l.hiddenOriginFilt.Set("")
				empty := make(map[string]bool)
				l.hiddenSelectedIDs.Set(&empty)
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalHiddenApps})
			})
			uk.IconButton(c, "tag", loc.T("launchpad.manage_categories"), false, false).Key("lp-manage-cats").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalManageCategories})
			})
			uk.IconButton(c, "add", loc.T("launchpad.add_app"), false, false).Key("lp-add-app").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp})
			})
		})

		// 2. Slim Multi-Select Batch Action Bar (ONLY shown while multi-select mode is actively toggled ON!)
		if multiSelect {
			count := len(selMap)
			ui.Row().Key("lp-multiselect-bar").
				Style(
					style.Width(style.Percent(100)),
					style.Padding(4, 10),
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
				uk.CompactSettingsAction(c, loc.T("launchpad.multiselect.select_page"), false).OnClick(func() {
					next := make(map[string]bool, len(selMap)+len(lp.PageApps))
					for k, v := range selMap {
						next[k] = v
					}
					for _, a := range lp.PageApps {
						next[a.Entry.AppID] = true
					}
					l.lpSelectedIDs.Set(&next)
				})
				uk.Button(c, uikit.ButtonOptions{
					Label:    loc.Tf("launchpad.multiselect.hide_selected", count),
					Primary:  count > 0,
					Disabled: count == 0,
				}).OnClick(func() {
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
				uk.CompactSettingsAction(c, loc.T("launchpad.multiselect.cancel"), false).OnClick(func() {
					l.ToggleLaunchpadMultiSelect(false)
				})
			})
		}

		// 3. Fixed Non-Scrolling Viewport Grid (supports Apps + 1x1/2x1/2x2 Drag-and-Drop Folders + Wheel paging!)
		pageBody := func() {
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
					uk.Button(c, uikit.ButtonOptions{
						Label:   loc.T("launchpad.add_app"),
						Primary: true,
					}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp})
					})
				})
				return
			}

			// Pack gridItems into rows honoring 2x1 / 2x2 folder column spans (2 cols) vs 1x1 (1 col)
			rows := packLaunchpadRows(gridItems, cols, maxRows)
			ui.Column().Key(fmt.Sprintf("lp-grid-p%d-s%d", lp.Page, iconSize)).
				Role(ui.RoleList).
				Label(loc.T("launchpad.title")).
				Style(
					style.Grow(1),
					style.Width(style.Percent(100)),
					style.MinHeight(0),
					style.Gap(6),
					style.Justify(style.Start),
				).Children(func() {
				for rowIdx, rowItems := range rows {
					rowIdx := rowIdx
					rowItems := rowItems
					usedCols := 0
					ui.Row().Key(fmt.Sprintf("lp-row-%d-%d", lp.Page, rowIdx)).
						Style(
							style.Width(style.Percent(100)),
							style.Grow(1),
							style.MinHeight(0),
							style.Gap(6),
						).Children(func() {
						for _, gi := range rowItems {
							span := launchpadItemColSpan(gi)
							usedCols += span
							if gi.Kind == "folder" && gi.Folder != nil {
								l.renderLaunchpadFolderTile(c, uk, mat, sem, loc, *gi.Folder, iconSize, span)
							} else if gi.App != nil {
								l.renderLaunchpadTile(c, uk, mat, sem, loc, *gi.App, iconSize, multiSelect, selMap[gi.App.Entry.AppID])
							}
						}
						for pad := usedCols; pad < cols; pad++ {
							ui.Box().Key(fmt.Sprintf("lp-pad-%d-%d", rowIdx, pad)).Style(style.Grow(1), style.MinWidth(0))
						}
					})
				}
			})
		}

		uikit.WheelHotZone(c, func(ev ui.ScrollEvent) {
			if l.HasOpenContextMenu() || lp.OpenFolderID != "" {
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
			uk.IconButton(c, "back", loc.T("launchpad.prev_page"), false, lp.Page <= 0).Key("lp-prev").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: lp.Page - 1})
			})

			ui.Row().Key("lp-page-dots").
				Style(
					style.Align(style.Center),
					style.Gap(6),
					style.Padding(4, 12),
					style.Radius(999),
					style.Background(sem.SurfaceAlt),
					style.BorderWidth(1),
					style.BorderColor(sem.Divider),
				).Children(func() {
				maxDots := lp.TotalPages
				if maxDots > 10 {
					maxDots = 10
				}
				for i := 0; i < maxDots; i++ {
					pageIdx := i
					active := pageIdx == lp.Page
					dotW := float32(7)
					dotBg := palette.TextMuted.Alpha(0.35)
					if active {
						dotW = 20
						dotBg = palette.Accent
					}
					ui.ButtonBase().
						Key(fmt.Sprintf("lp-dot-%d", pageIdx)).
						Label(loc.Tf("launchpad.page_indicator", pageIdx+1, lp.TotalPages)).
						Tooltip(loc.Tf("launchpad.page_indicator", pageIdx+1, lp.TotalPages)).
						Style(
							style.Width(dotW),
							style.Height(7),
							style.Radius(999),
							style.Background(dotBg),
							style.Cursor(style.CursorPointer),
						).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: pageIdx})
					})
				}
				ui.Text(loc.Tf("launchpad.page_indicator", lp.Page+1, lp.TotalPages)).Style(
					style.TextColor(palette.TextMuted),
					style.FontSize(11),
					style.Margin(0, 0, 0, 4),
				)
			})

			uk.IconButton(c, "forward", loc.T("launchpad.next_page"), false, lp.Page+1 >= lp.TotalPages).Key("lp-next").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: lp.Page + 1})
			})
		})
	})
	_ = kit
}

func launchpadItemColSpan(gi appcore.LaunchpadGridItem) int {
	if gi.Kind == "folder" && gi.Folder != nil {
		if gi.Folder.Folder.Size == model.FolderSize2x1 || gi.Folder.Folder.Size == model.FolderSize2x2 {
			return 2
		}
	}
	return 1
}

func packLaunchpadRows(items []appcore.LaunchpadGridItem, cols, maxRows int) [][]appcore.LaunchpadGridItem {
	var rows [][]appcore.LaunchpadGridItem
	var cur []appcore.LaunchpadGridItem
	used := 0
	for _, gi := range items {
		span := launchpadItemColSpan(gi)
		if span > cols {
			span = cols
		}
		if used+span > cols && len(cur) > 0 {
			rows = append(rows, cur)
			if len(rows) >= maxRows {
				return rows
			}
			cur = nil
			used = 0
		}
		cur = append(cur, gi)
		used += span
	}
	if len(cur) > 0 && len(rows) < maxRows {
		rows = append(rows, cur)
	}
	return rows
}

func (l *LauncherUI) renderLaunchpadTile(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, app appcore.AppItemView, iconSize int, multiSelect bool, checked bool) {
	palette := c.Theme()
	item := app.SearchItem
	menuKey := "lp:" + app.Entry.AppID
	menuOpen := l.contextMenuSignal(menuKey)
	dropKey := "app:" + app.Entry.AppID

	tile := ui.Column().Key("lp-tile-"+app.Entry.AppID).
		Role(ui.RoleListItem).
		Label(app.Entry.DisplayName).
		Tooltip(app.Entry.DisplayName).
		Drag(lpDragApp{AppID: app.Entry.AppID}).
		OnDragOver(func(d lpDragApp, over bool) {
			if d.AppID == "" || d.AppID == app.Entry.AppID {
				return
			}
			if over {
				l.lpHoverDropKey.Set(dropKey)
			} else if l.lpHoverDropKey.Peek() == dropKey {
				l.lpHoverDropKey.Set("")
			}
		}).
		OnDrop(func(d lpDragApp, _ ui.Point) {
			if l.lpHoverDropKey.Peek() == dropKey {
				l.lpHoverDropKey.Set("")
			}
			if d.AppID == "" || d.AppID == app.Entry.AppID {
				return
			}
			// macOS/iPadOS gesture: dropping App A onto App B merges them into a new folder!
			l.core.Dispatch(appcore.Action{
				Type:         appcore.ActionCreateLaunchpadFolder,
				TargetAppID:  app.Entry.AppID,
				DraggedAppID: d.AppID,
				Name:         loc.T("folder.default_name"),
			})
		}).
		Style(
			style.Grow(1),
			style.MinWidth(0),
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
				if multiSelect && checked {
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
			cur := *l.lpSelectedIDs.Peek()
			next := make(map[string]bool, len(cur)+1)
			for k, v := range cur {
				next[k] = v
			}
			if next[app.Entry.AppID] {
				delete(next, app.Entry.AppID)
			} else {
				next[app.Entry.AppID] = true
			}
			l.lpSelectedIDs.Set(&next)
			return
		}
		l.core.Dispatch(appcore.Action{
			Type:       appcore.ActionInvokeItem,
			ResultID:   item.ResultID,
			ItemAction: model.ActionLaunch,
		})
	})

	uk.AttachContextMenu(c, tile, menuOpen, func() []uikit.MenuAction {
		return l.buildAppTileContextActions(loc, app)
	})

	sz := float32(iconSize)
	tile.Children(func() {
		l.renderAppIconBox(item, app.Entry.DisplayName, sz, palette, sem)

		ui.Row().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(4), style.MaxWidth(style.Percent(100))).Children(func() {
			if multiSelect {
				boxBg := style.Transparent
				boxBorder := palette.TextMuted.Alpha(0.5)
				if checked {
					boxBg = palette.Accent
					boxBorder = palette.Accent
				}
				ui.Box().Style(
					style.Width(12),
					style.Height(12),
					style.Radius(3),
					style.Background(boxBg),
					style.BorderWidth(1),
					style.BorderColor(boxBorder),
					style.Shrink(0),
				)
			} else if app.Override.Pinned {
				ui.Box().Style(style.Width(5), style.Height(5), style.Radius(999), style.Background(palette.Accent), style.Shrink(0))
			}
			ui.Text(app.Entry.DisplayName).Style(
				style.TextColor(palette.Text),
				style.FontSize(11),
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

// renderLaunchpadFolderTile renders a macOS/iPadOS Launchpad Folder in 1x1, 2x1, or 2x2 size (Fix #12).
func (l *LauncherUI) renderLaunchpadFolderTile(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, fv appcore.LaunchpadFolderView, iconSize int, colSpan int) {
	palette := c.Theme()
	folder := fv.Folder
	dropKey := "folder:" + folder.ID
	menuOpen := l.contextMenuSignal("lp-folder:" + folder.ID)

	tile := ui.Column().Key("lp-folder-"+folder.ID).
		Role(ui.RoleListItem).
		Label(folder.Name).
		Tooltip(folder.Name).
		OnDragOver(func(d lpDragApp, over bool) {
			if d.AppID == "" {
				return
			}
			if over {
				l.lpHoverDropKey.Set(dropKey)
			} else if l.lpHoverDropKey.Peek() == dropKey {
				l.lpHoverDropKey.Set("")
			}
		}).
		OnDrop(func(d lpDragApp, _ ui.Point) {
			if l.lpHoverDropKey.Peek() == dropKey {
				l.lpHoverDropKey.Set("")
			}
			if d.AppID == "" {
				return
			}
			l.core.Dispatch(appcore.Action{
				Type:     appcore.ActionAddAppToFolder,
				FolderID: folder.ID,
				AppID:    d.AppID,
			})
		}).
		Style(
			style.Grow(float32(colSpan)),
			style.MinWidth(0),
			style.Height(style.Percent(100)),
			style.Padding(6, 8),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Gap(5),
			style.Radius(12),
			style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				if l.lpHoverDropKey.Get() == dropKey {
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

	uk.AttachContextMenu(c, tile, menuOpen, func() []uikit.MenuAction {
		return []uikit.MenuAction{
			{
				Label: loc.T("folder.rename"),
				Run: func() {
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
				Label: loc.T("folder.delete"),
				Run: func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteLaunchpadFolder, FolderID: folder.ID})
				},
			},
		}
	})

	sz := float32(iconSize)
	tile.Children(func() {
		switch folder.Size {
		case model.FolderSize2x1:
			// Wide 2x1 folder card showing up to 4 icons horizontally + folder title
			ui.Row().Style(
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Gap(8),
				style.Padding(4, 10),
				style.Radius(10),
				style.Background(mat.RowBg),
				style.BorderWidth(1),
				style.BorderColor(sem.Divider),
			).Children(func() {
				limit := len(fv.Apps)
				if limit > 4 {
					limit = 4
				}
				miniSz := sz * 0.68
				if miniSz < 24 {
					miniSz = 24
				}
				for i := 0; i < limit; i++ {
					a := fv.Apps[i]
					l.renderAppIconBox(a.SearchItem, a.Entry.DisplayName, miniSz, palette, sem)
				}
			})
		case model.FolderSize2x2:
			// Large 2x2 folder displaying up to 4 directly clickable member app icons!
			ui.Row().Style(
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Gap(8),
				style.Padding(4, 8),
				style.Radius(10),
				style.Background(mat.RowBg),
				style.BorderWidth(1),
				style.BorderColor(sem.Divider),
			).Children(func() {
				limit := len(fv.Apps)
				if limit > 4 {
					limit = 4
				}
				miniSz := sz * 0.78
				if miniSz < 26 {
					miniSz = 26
				}
				for i := 0; i < limit; i++ {
					a := fv.Apps[i]
					ui.ButtonBase().Key("lp-f22-" + folder.ID + "-" + a.Entry.AppID).
						Label(a.Entry.DisplayName).
						Tooltip(a.Entry.DisplayName).
						Style(style.Padding(3), style.Radius(7), style.Cursor(style.CursorPointer), style.Hover(style.Background(palette.SurfaceHover))).
						OnClick(func() {
							l.core.Dispatch(appcore.Action{
								Type:       appcore.ActionInvokeItem,
								ResultID:   a.SearchItem.ResultID,
								ItemAction: model.ActionLaunch,
							})
						}).Children(func() {
						l.renderAppIconBox(a.SearchItem, a.Entry.DisplayName, miniSz, palette, sem)
					})
				}
			})
		default:
			// Classic 1x1 macOS/iPadOS frosted folder icon with crisp 2x2 mini-icon preview!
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
								l.renderAppIconBox(a.SearchItem, a.Entry.DisplayName, miniSz, palette, sem)
							} else {
								ui.Box().Style(style.Width(miniSz), style.Height(miniSz))
							}
						}
					})
				}
			})
		}

		// Folder name + count badge
		ui.Row().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(4), style.MaxWidth(style.Percent(100))).Children(func() {
			ui.Text(folder.Name).Style(
				style.TextColor(palette.Text),
				style.FontSize(11),
				style.FontWeight(style.Weight(600)),
				style.MaxLines(1),
				style.Ellipsis("…"),
			)
			ui.Box().Style(style.Padding(0, 4), style.Radius(999), style.Background(sem.BadgeBg), style.Shrink(0)).Children(func() {
				ui.Text(fmt.Sprintf("%d", len(fv.Apps))).Style(style.TextColor(palette.TextMuted), style.FontSize(9), style.FontWeight(style.Weight(600)))
			})
		})
	})
}

// renderFolderOverlay renders the sleek themed Folder Overlay when a Launchpad folder is opened (Fix #12):
// inline editable folder name, 1x1 / 2x1 / 2x2 size switcher, clickable apps + remove-from-folder, and ungroup button!
func (l *LauncherUI) renderFolderOverlay(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	openID := vm.Launchpad.OpenFolderID
	if openID == "" {
		l.folderRenameID = ""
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
	if l.folderRenameID != openID {
		l.folderRenameID = openID
		l.folderRenameInput.Set(active.Folder.Name)
	}

	palette := c.Theme()
	openSig := ui.NewSignal(true)
	first := true
	ui.Watch(openSig.Get, func(open, _ bool) {
		if first {
			first = false
			return
		}
		if !open {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: ""})
		}
	})

	uk.DialogView(c, openSig, uikit.DialogViewOptions{
		Title:      active.Folder.Name,
		CloseLabel: loc.T("nav.close"),
		Layout:     uikit.EditorDialog,
	}, func() {
		ui.Column().Key("folder-overlay-body").Style(style.Width(style.Percent(100)), style.Gap(12)).Children(func() {
			// Inline Rename Row (uikit TextField + Save button)
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Box().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
					uk.TextField(c, l.folderRenameInput, loc.T("folder.rename")).Placeholder(loc.T("folder.default_name"))
				})
				uk.Button(c, uikit.ButtonOptions{Label: loc.T("modal.save"), Primary: true}).Key("folder-rename-save").OnClick(func() {
					name := strings.TrimSpace(l.folderRenameInput.Peek())
					if name != "" {
						l.core.Dispatch(appcore.Action{
							Type:     appcore.ActionRenameLaunchpadFolder,
							FolderID: active.Folder.ID,
							Name:     name,
						})
					}
				})
			})

			// Folder Size Switcher (1x1 / 2x1 / 2x2)
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
				uk.SettingsLabel(c, loc.T("folder.size"))
				ui.Box().Style(style.Grow(1))
				for _, opt := range []struct {
					sz  model.FolderSize
					key string
				}{
					{model.FolderSize1x1, "folder.size.1x1"},
					{model.FolderSize2x1, "folder.size.2x1"},
					{model.FolderSize2x2, "folder.size.2x2"},
				} {
					opt := opt
					l.renderFlatPill("fsize-"+string(opt.sz), loc.T(opt.key), active.Folder.Size == opt.sz, palette, sem, func() {
						l.core.Dispatch(appcore.Action{
							Type:       appcore.ActionResizeLaunchpadFolder,
							FolderID:   active.Folder.ID,
							FolderSize: opt.sz,
						})
					})
				}
			})

			// Member Apps Grid (click to launch; remove icon button to take app out of folder)
			ui.ScrollView().Key("folder-apps-scroll").Style(style.Width(style.Percent(100)), style.MaxHeight(260)).Children(func() {
				ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
					for _, app := range active.Apps {
						app := app
						ui.Row().Key("folder-app-"+app.Entry.AppID).
							Style(
								style.Width(style.Percent(100)),
								style.Padding(6, 10),
								style.Radius(8),
								style.Background(sem.SurfaceAlt),
								style.Align(style.Center),
								style.Gap(10),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(palette.SurfaceHover)),
							).OnClick(func() {
							l.core.Dispatch(appcore.Action{
								Type:       appcore.ActionInvokeItem,
								ResultID:   app.SearchItem.ResultID,
								ItemAction: model.ActionLaunch,
							})
						}).Children(func() {
							l.renderAppIconBox(app.SearchItem, app.Entry.DisplayName, 26, palette, sem)
							ui.Text(app.Entry.DisplayName).Style(
								style.Grow(1),
								style.TextColor(palette.Text),
								style.FontSize(13),
								style.FontWeight(style.Weight(500)),
								style.MaxLines(1),
								style.Ellipsis("…"),
							)
							renderIconBtn("folder-rm-"+app.Entry.AppID, svgClose, loc.T("folder.remove_app"), 26, palette, sem, false, true, false, func() {
								l.core.Dispatch(appcore.Action{
									Type:     appcore.ActionRemoveAppFromFolder,
									FolderID: active.Folder.ID,
									AppID:    app.Entry.AppID,
								})
							})
						})
					}
				})
			})

			// Footer: Ungroup Folder + Close
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
				uk.SettingsRemoveButton(c, loc.T("folder.delete"), false, false).Key("folder-ungroup-btn").OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionDeleteLaunchpadFolder, FolderID: active.Folder.ID})
				})
				ui.Box().Style(style.Grow(1))
				uk.Button(c, uikit.ButtonOptions{Label: loc.T("nav.close")}).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: ""})
				})
			})
		})
	}, nil)
	_ = mat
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
		Role(ui.RoleTab).
		Label(label).
		AccessSelected(active).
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
