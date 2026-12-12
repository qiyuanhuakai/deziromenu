package mygoui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// renderLaunchpadView renders the fixed, non-scrolling 6x4 paged macOS/tablet-style Launchpad tab
// inside the unified DeziroMenu window (ZERO vertical ScrollView, ZERO card-inside-card nesting,
// O(1) instant page switching, right-click uikit.AttachContextMenu on every tile).
func (l *LauncherUI) renderLaunchpadView(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	lp := vm.Launchpad

	ui.Column().Key("launchpad-surface").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(12, 20),
			style.Gap(10),
			style.Overflow(style.Clip),
		).Children(func() {
		// 1. Flat inline toolbar: pill filter + category tabs + icon buttons (+ Add App, Manage Categories)
		ui.Row().Key("lp-toolbar").
			Style(
				style.Width(style.Percent(100)),
				style.Align(style.Center),
				style.Gap(10),
				style.Shrink(0),
			).Children(func() {
			// Compact inline app filter
			ui.Box().Key("lp-filter-wrap").Style(style.Width(220), style.Shrink(0)).Children(func() {
				in := kit.SearchField(c, l.lpFilterText, controls.SearchFieldOptions{
					Label:       loc.T("launchpad.search"),
					Placeholder: loc.T("launchpad.search"),
					Focus:       l.focusLP,
					OnEdit: func(composing bool) {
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
					OnKey: l.handleLaunchpadTextKey,
				})
				in.Search()
				l.lpInput = in
			})

			// Flat category filter pills (horizontal row, no nested card)
			ui.Row().Key("lp-categories").
				Role(ui.RoleTabList).
				Label(loc.T("launchpad.title")).
				Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(5), style.Overflow(style.Clip)).
				Children(func() {
					l.renderFlatPill("lp-cat-all", loc.T("launchpad.category.all"), lp.ActiveCategoryID == "", palette, sem, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: ""})
					})
					l.renderFlatPill("lp-cat-pinned", loc.T("launchpad.category.pinned"), lp.ActiveCategoryID == "__pinned__", palette, sem, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: "__pinned__"})
					})
					for _, cat := range vm.Categories {
						cat := cat
						l.renderFlatPill("lp-cat-"+cat.ID, cat.Name, lp.ActiveCategoryID == cat.ID, palette, sem, func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: cat.ID})
						})
					}
				})

			// Icon buttons for Manage Categories and Add Manual App
			renderIconBtn("lp-manage-cats", svgTags, loc.T("launchpad.manage_categories"), 28, palette, sem, false, false, false, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalManageCategories})
			})
			renderIconBtn("lp-add-app", svgAdd, loc.T("launchpad.add_app"), 28, palette, sem, false, false, false, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp})
			})
		})

		// 2. Fixed Non-Scrolling 6x4 Viewport Grid (wrapped in WheelHotZone for instant wheel paging!)
		pageBody := func() {
			if len(lp.PageApps) == 0 {
				ui.Column().Key("lp-empty").
					Style(
						style.Grow(1),
						style.Width(style.Percent(100)),
						style.Justify(style.Center),
						style.Align(style.Center),
						style.Gap(10),
					).Children(func() {
					ui.Icon(svgLaunchpad).Style(style.Width(36), style.Height(36), style.TextColor(palette.TextMuted.Alpha(0.5)))
					ui.Text(loc.T("launchpad.empty")).Style(
						style.TextColor(palette.TextMuted),
						style.FontSize(14),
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

			// Exact 6 columns x 4 rows = 24 tiles, zero vertical scroll!
			const cols = 6
			const maxRows = 4
			ui.Column().Key(fmt.Sprintf("lp-grid-p%d", lp.Page)).
				Role(ui.RoleList).
				Label(loc.T("launchpad.title")).
				Style(
					style.Grow(1),
					style.Width(style.Percent(100)),
					style.MinHeight(0),
					style.Gap(8),
					style.Justify(style.Start),
				).Children(func() {
				for rowIdx := 0; rowIdx < maxRows; rowIdx++ {
					start := rowIdx * cols
					if start >= len(lp.PageApps) {
						break
					}
					end := start + cols
					if end > len(lp.PageApps) {
						end = len(lp.PageApps)
					}
					rowApps := lp.PageApps[start:end]
					ui.Row().Key(fmt.Sprintf("lp-row-%d-%d", lp.Page, rowIdx)).
						Style(
							style.Width(style.Percent(100)),
							style.Grow(1),
							style.MinHeight(0),
							style.Gap(8),
						).Children(func() {
						for colIdx := 0; colIdx < cols; colIdx++ {
							if colIdx < len(rowApps) {
								l.renderLaunchpadTile(c, uk, mat, sem, loc, rowApps[colIdx])
							} else {
								// Invisible placeholder cell to keep 6-column alignment crisp on partial last row
								ui.Box().Key(fmt.Sprintf("lp-pad-%d-%d", rowIdx, colIdx)).Style(style.Grow(1), style.MinWidth(0))
							}
						}
					})
				}
			})
		}

		// Wheel paging hot zone: vertical or horizontal mouse wheel flips Launchpad pages instantly!
		uikit.WheelHotZone(c, func(ev ui.ScrollEvent) {
			if l.HasOpenContextMenu() {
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

		// 3. Compact Bottom Pagination Dock: < icon + clickable dots + page indicator + > icon
		ui.Row().Key("lp-pagination-dock").
			Style(
				style.Width(style.Percent(100)),
				style.Height(34),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.Gap(10),
				style.Shrink(0),
			).Children(func() {
			renderIconBtn("lp-prev", svgChevronLeft, loc.T("launchpad.prev_page"), 28, palette, sem, false, false, lp.Page <= 0, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: lp.Page - 1})
			})

			// Clickable page dots
			ui.Row().Key("lp-page-dots").
				Style(
					style.Align(style.Center),
					style.Gap(6),
					style.Padding(5, 12),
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

			renderIconBtn("lp-next", svgChevronRight, loc.T("launchpad.next_page"), 28, palette, sem, false, false, lp.Page+1 >= lp.TotalPages, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: lp.Page + 1})
			})
		})
	})
}

func (l *LauncherUI) renderLaunchpadTile(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, app appcore.AppItemView) {
	palette := c.Theme()
	item := app.SearchItem
	menuKey := "lp:" + app.Entry.AppID
	menuOpen := l.contextMenuSignal(menuKey)

	// Single-level flat interactive tile (no nested inner icon box card, no bulky Pin/Hide text buttons!)
	tile := ui.Column().Key("lp-tile-"+app.Entry.AppID).
		Role(ui.RoleListItem).
		Label(app.Entry.DisplayName).
		Tooltip(app.Entry.DisplayName).
		Style(
			style.Grow(1),
			style.MinWidth(0),
			style.Height(style.Percent(100)),
			style.Padding(10, 8),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Gap(7),
			style.Radius(10),
			style.Background(style.Transparent),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(mat.RowHoverBg)),
		).OnClick(func() {
		l.core.Dispatch(appcore.Action{
			Type:       appcore.ActionInvokeItem,
			ResultID:   item.ResultID,
			ItemAction: model.ActionLaunch,
		})
	})

	// Attach authentic deziro-ui right-click context menu directly to the tile!
	uk.AttachContextMenu(c, tile, menuOpen, func() []uikit.MenuAction {
		return l.buildAppTileContextActions(loc, app)
	})

	tile.Children(func() {
		// 46px OS app icon (no nested border card!)
		ui.Box().Style(
			style.Width(46),
			style.Height(46),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Shrink(0),
		).Children(func() {
			ui.Dynamic(func() {
				_ = l.iconRev.Get()
				if bmp := l.resolveItemIcon(item, 48); bmp != nil {
					ui.Image(bmp).Style(style.Width(42), style.Height(42))
				} else {
					ui.Icon(svgLaunchpad).Style(style.Width(28), style.Height(28), style.TextColor(palette.Accent))
				}
			})
		})

		// Crisp 1-line centered label (+ subtle pin dot if pinned)
		ui.Row().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(4), style.MaxWidth(style.Percent(100))).Children(func() {
			if app.Override.Pinned {
				ui.Box().Style(style.Width(5), style.Height(5), style.Radius(999), style.Background(palette.Accent), style.Shrink(0))
			}
			ui.Text(app.Entry.DisplayName).Style(
				style.TextColor(palette.Text),
				style.FontSize(12),
				style.FontWeight(style.Weight(500)),
				style.MaxLines(1),
				style.Ellipsis("…"),
			)
		})
	})
	_ = sem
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
