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

// renderLaunchpadView renders the fixed, non-scrolling paged Launchpad tab inside the unified window:
// - Compact default 40px icons (adjustable 28..64px), dynamic cols x rows with ZERO vertical scrollbar
// - Pure O(1) non-blocking cached icons (zero first-visit lag; crisp monogram while pre-warming)
// - Windows / WSL / Manual origin filter pills + subtle WSL badge
// - Multi-select batch hide mode (toggle -> tile selection -> Hide Selected / Select Page / Cancel)
// - Right-click uikit.AttachContextMenu (Launch, Pin/Unpin, Set Alias, Copy App ID, Edit, Hide)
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

	ui.Column().Key("launchpad-surface").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(10, 18),
			style.Gap(8),
			style.Overflow(style.Clip),
		).Children(func() {
		// 1. Flat inline toolbar: uikit themed search box + category pills + authentic uikit.IconButton controls
		ui.Row().Key("lp-toolbar").
			Style(
				style.Width(style.Percent(100)),
				style.Align(style.Center),
				style.Gap(8),
				style.Shrink(0),
			).Children(func() {
			// Authentic deziro-ui uikit search box (ClipboardSearch appearance with full IME support!)
			ui.Box().Key("lp-filter-wrap").Style(style.Width(210), style.Shrink(0)).Children(func() {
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

			// Flat category filter pills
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

			// Authentic uikit.IconButton controls: Multi-select Batch Hide, Manage Categories, Add App
			uk.IconButton(c, "manage", loc.T("launchpad.multiselect.toggle"), multiSelect, false).Key("lp-multi-toggle").OnClick(func() {
				l.ToggleLaunchpadMultiSelect(!multiSelect)
			})
			uk.IconButton(c, "tag", loc.T("launchpad.manage_categories"), false, false).Key("lp-manage-cats").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalManageCategories})
			})
			uk.IconButton(c, "add", loc.T("launchpad.add_app"), false, false).Key("lp-add-app").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp})
			})
		})

		// 2. Compact sub-row: Windows / WSL / Manual Origin Filter Pills + Multi-Select Batch Action Bar
		if hasWSL || multiSelect {
			ui.Row().Key("lp-subbar").
				Style(
					style.Width(style.Percent(100)),
					style.Align(style.Center),
					style.Gap(6),
					style.Shrink(0),
				).Children(func() {
				if hasWSL {
					for _, opt := range []struct {
						origin model.AppOrigin
						key    string
					}{
						{"", "launchpad.origin.all"},
						{model.AppOriginWindows, "launchpad.origin.windows"},
						{model.AppOriginWSL, "launchpad.origin.wsl"},
						{model.AppOriginManual, "launchpad.origin.manual"},
					} {
						opt := opt
						l.renderCompactChip("lp-origin-"+string(opt.origin), loc.T(opt.key), lp.OriginFilter == opt.origin, palette, sem, func() {
							l.core.Dispatch(appcore.Action{
								Type:         appcore.ActionLaunchpadSetOriginFilter,
								OriginFilter: opt.origin,
							})
						})
					}
				}

				ui.Box().Style(style.Grow(1))

				if multiSelect {
					count := len(selMap)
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
				}
			})
		}

		// 3. Fixed Non-Scrolling Viewport Grid (wrapped in WheelHotZone for instant O(1) wheel paging!)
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
							style.Gap(6),
						).Children(func() {
						for colIdx := 0; colIdx < cols; colIdx++ {
							if colIdx < len(rowApps) {
								app := rowApps[colIdx]
								l.renderLaunchpadTile(c, uk, mat, sem, loc, app, iconSize, multiSelect, selMap[app.Entry.AppID])
							} else {
								ui.Box().Key(fmt.Sprintf("lp-pad-%d-%d", rowIdx, colIdx)).Style(style.Grow(1), style.MinWidth(0))
							}
						}
					})
				}
			})
		}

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

func (l *LauncherUI) renderLaunchpadTile(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, app appcore.AppItemView, iconSize int, multiSelect bool, checked bool) {
	palette := c.Theme()
	item := app.SearchItem
	menuKey := "lp:" + app.Entry.AppID
	menuOpen := l.contextMenuSignal(menuKey)

	tileBg := style.Transparent
	borderCol := style.Transparent
	if multiSelect && checked {
		tileBg = sem.AccentSoft
		borderCol = palette.Accent
	}

	tile := ui.Column().Key("lp-tile-"+app.Entry.AppID).
		Role(ui.RoleListItem).
		Label(app.Entry.DisplayName).
		Tooltip(app.Entry.DisplayName).
		Style(
			style.Grow(1),
			style.MinWidth(0),
			style.Height(style.Percent(100)),
			style.Padding(6, 6),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Gap(5),
			style.Radius(10),
			style.Background(tileBg),
			style.BorderWidth(1),
			style.BorderColor(borderCol),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(mat.RowHoverBg)),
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

	// Attach authentic deziro-ui right-click context menu directly to every tile!
	uk.AttachContextMenu(c, tile, menuOpen, func() []uikit.MenuAction {
		return l.buildAppTileContextActions(loc, app)
	})

	sz := float32(iconSize)
	tile.Children(func() {
		// Compact adjustable OS icon (non-blocking O(1) cache lookup -> zero first-visit lag!)
		ui.Box().Style(
			style.Width(sz),
			style.Height(sz),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Shrink(0),
		).Children(func() {
			ui.Dynamic(func() {
				_ = l.iconRev.Get()
				if bmp := l.resolveItemIcon(item, iconSize); bmp != nil {
					ui.Image(bmp).Style(style.Width(sz), style.Height(sz))
				} else {
					// Instant crisp monogram placeholder while background pre-warmer decodes
					monogram := firstRuneUpper(app.Entry.DisplayName)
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

		// Crisp 1-line centered label (+ subtle pin dot / WSL tag / multi-select indicator)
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
