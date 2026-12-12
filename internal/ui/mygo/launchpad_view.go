package mygoui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// renderLaunchpadView renders the separated macOS / tablet-desktop style paged Launchpad surface (v0.1.0).
// Built 100% with deziro-ui themed controls and active MaterialSpec (Flat / Liquid Glass / Mica / Acrylic).
func (l *LauncherUI) renderLaunchpadView(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	lp := vm.Launchpad

	ui.Column().Key("launchpad-surface").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(20, 24),
			style.Gap(16),
		).Children(func() {
		// 1. Top Floating Glass/Material Bar: Deziro Brand + Centered Pill Filter + Surface Switch & Controls
		topBar := ui.Row().Key("lp-topbar").
			Style(
				style.Width(style.Percent(100)),
				style.Padding(10, 14),
				style.Align(style.Center),
				style.Gap(12),
			)
		mat.ApplyCardSurface(topBar, false, palette.Accent, sem.AccentSoft, false)
		topBar.Children(func() {
			// Brand icon + Launchpad Title
			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.Shrink(0)).Children(func() {
				if l.logoBitmap != nil {
					ui.Image(l.logoBitmap).Style(style.Width(28), style.Height(28), style.Shrink(0))
				}
				ui.Text(loc.T("launchpad.title")).Style(
					style.TextColor(palette.Text),
					style.FontSize(float32(mat.Tokens.FontSize+3)),
					style.FontWeight(style.Weight(700)),
				)
			})

			// Centered macOS-style pill search/filter input
			ui.Box().Key("lp-filter-wrap").Style(style.Grow(1), style.MaxWidth(360), style.MinWidth(180)).Children(func() {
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

			ui.Box().Style(style.Grow(1))

			// Quick Light/Dark Toggle
			nextScheme := model.ColorSchemeDark
			schemeLabel := loc.T("settings.color_scheme.dark")
			if mat.Dark {
				nextScheme = model.ColorSchemeLight
				schemeLabel = loc.T("settings.color_scheme.light")
			}
			kit.Button(c, controls.ButtonOptions{Label: schemeLabel}).
				Tooltip(loc.T("settings.appearance.color_scheme")).
				OnClick(func() {
					l.core.Dispatch(appcore.Action{
						Type:        appcore.ActionSetTheme,
						ColorScheme: nextScheme,
					})
				})

			// Switch to Card-List Search surface
			kit.Button(c, controls.ButtonOptions{
				Label:   loc.T("surface.switch_search"),
				Primary: true,
			}).Tooltip(FormatHotkeyBindingLoc(loc, vm.SearchHotkey)).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
			})

			// Add Manual App
			kit.Button(c, controls.ButtonOptions{Label: "+ " + loc.T("launchpad.add_app")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp})
			})

			// Settings
			kit.Button(c, controls.ButtonOptions{Label: loc.T("nav.settings")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
			})
		})

		// 2. Centered Flat Category Pills Row
		ui.Row().Key("lp-categories").
			Role(ui.RoleTabList).
			Label(loc.T("launchpad.title")).
			Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Wrap(true), style.Gap(8)).
			Children(func() {
				l.renderThemedPill(c, kit, palette, sem, mat, "lp-cat-all", loc.T("launchpad.category.all"), lp.ActiveCategoryID == "", func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: ""})
				})
				l.renderThemedPill(c, kit, palette, sem, mat, "lp-cat-pinned", loc.T("launchpad.category.pinned"), lp.ActiveCategoryID == "__pinned__", func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: "__pinned__"})
				})
				for _, cat := range vm.Categories {
					cat := cat
					l.renderThemedPill(c, kit, palette, sem, mat, "lp-cat-"+cat.ID, cat.Name, lp.ActiveCategoryID == cat.ID, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetCategory, CategoryID: cat.ID})
					})
				}
				l.renderThemedPill(c, kit, palette, sem, mat, "lp-cat-manage", loc.T("launchpad.manage_categories"), false, func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalManageCategories})
				})
			})

		// 3. Main Paged Tablet-Desktop App Icon Grid
		ui.Column().Key("lp-grid-wrap").
			Style(
				style.Grow(1),
				style.Width(style.Percent(100)),
				style.MinHeight(0),
				style.Justify(style.Center),
				style.Align(style.Center),
			).Children(func() {
			if len(lp.PageApps) == 0 {
				emptyCard := ui.Column().Style(style.Padding(28, 36), style.Align(style.Center), style.Gap(10))
				mat.ApplyCardSurface(emptyCard, false, palette.Accent, sem.AccentSoft, false)
				emptyCard.Children(func() {
					ui.Text(loc.T("launchpad.empty")).Style(
						style.TextColor(palette.Text),
						style.FontSize(float32(mat.Tokens.FontSize+2)),
						style.FontWeight(style.Weight(600)),
					)
					kit.Button(c, controls.ButtonOptions{Label: loc.T("launchpad.add_app"), Primary: true}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalAddApp})
					})
				})
				return
			}

			ui.ScrollView().Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).Children(func() {
				ui.Row().Key("lp-icon-grid").
					Style(
						style.Width(style.Percent(100)),
						style.Justify(style.Center),
						style.Wrap(true),
						style.Gap(14),
						style.Padding(6, 4),
					).Children(func() {
					for _, app := range lp.PageApps {
						app := app
						l.renderLaunchpadAppTile(c, kit, palette, sem, mat, loc, app)
					}
				})
			})
		})

		// 4. Bottom Pagination Bar: Prev + Interactive Page Dots (● ○ ○) + Page Counter + Next
		totalPages := max(1, lp.TotalPages)
		curPage := lp.Page
		ui.Row().Key("lp-pagination").
			Style(
				style.Width(style.Percent(100)),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Gap(14),
			).Children(func() {
			kit.Button(c, controls.ButtonOptions{
				Label:    "← " + loc.T("launchpad.prev_page"),
				Disabled: curPage <= 0,
			}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: -1})
			})

			// Crisp macOS-style page dots
			dotsBar := ui.Row().Role(ui.RoleGroup).Label(loc.Tf("launchpad.page_indicator", curPage+1, totalPages)).
				Style(style.Padding(6, 12), style.Align(style.Center), style.Gap(8))
			mat.ApplyCardSurface(dotsBar, false, palette.Accent, sem.AccentSoft, false)
			dotsBar.Children(func() {
				maxDots := min(totalPages, 12)
				for i := 0; i < maxDots; i++ {
					pageIdx := i
					active := pageIdx == curPage
					dotW := float32(8)
					dotColor := palette.Border
					if active {
						dotW = 22
						dotColor = palette.Accent
					}
					ui.ButtonBase().
						Key(fmt.Sprintf("lp-dot-%d", pageIdx)).
						Label(loc.Tf("launchpad.page_indicator", pageIdx+1, totalPages)).
						AccessSelected(active).
						FocusRing(true).
						Style(
							style.Width(dotW),
							style.Height(8),
							style.Radius(4),
							style.Background(dotColor),
							style.Cursor(style.CursorPointer),
						).
						OnClick(func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, Page: pageIdx})
						})
				}
				ui.Text(loc.Tf("launchpad.page_indicator", curPage+1, totalPages)).Style(
					style.TextColor(palette.TextMuted),
					style.FontSize(11),
				)
			})

			kit.Button(c, controls.ButtonOptions{
				Label:    loc.T("launchpad.next_page") + " →",
				Disabled: curPage+1 >= totalPages,
			}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLaunchpadSetPage, MoveDelta: 1})
			})
		})
	})
}

func (l *LauncherUI) renderLaunchpadAppTile(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, mat MaterialSpec, loc i18n.Localizer, app appcore.AppItemView) {
	item := app.SearchItem

	tile := ui.Column().
		Key("lp-tile-"+app.Entry.AppID).
		Role(ui.RoleButton).
		Label(app.Entry.DisplayName).
		Tooltip(app.Entry.DisplayName).
		FocusRing(true).
		Style(
			style.Width(134),
			style.Height(124),
			style.Padding(12, 8, 8, 8),
			style.Align(style.Center),
			style.Justify(style.SpaceBetween),
			style.Gap(6),
			style.Cursor(style.CursorPointer),
		).
		OnClick(func() {
			l.core.Dispatch(appcore.Action{
				Type:       appcore.ActionInvokeItem,
				ResultID:   item.ResultID,
				ItemAction: model.ActionLaunch,
			})
		})
	mat.ApplyCardSurface(tile, false, palette.Accent, sem.AccentSoft, true)

	tile.Children(func() {
		// Large 56x56 macOS-style app icon container
		iconWell := ui.Box().PassThrough(true).Style(
			style.Width(58),
			style.Height(58),
			style.Radius(15),
			style.Background(sem.SurfaceAlt),
			style.BorderWidth(1),
			style.BorderColor(mat.CardBorder),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Shrink(0),
		)
		iconWell.Children(func() {
			ui.Dynamic(func() {
				_ = l.iconRev.Get()
				if bmp := l.resolveItemIcon(item, palette.Dark, 64); bmp != nil {
					ui.Image(bmp).PassThrough(true).Style(style.Width(44), style.Height(44))
				} else {
					ui.Icon(glyphApp).PassThrough(true).Style(style.Width(32), style.Height(32), style.TextColor(palette.Accent))
				}
			})
		})

		// App label + subtle pin badge
		ui.Row().PassThrough(true).Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Align(style.Center), style.Gap(4)).Children(func() {
			if app.Override.Pinned {
				ui.Box().PassThrough(true).Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(sem.MintAccent), style.Shrink(0))
			}
			ui.Text(app.Entry.DisplayName).PassThrough(true).Style(
				style.TextColor(palette.Text),
				style.FontSize(float32(max(11, mat.Tokens.FontSize-1))),
				style.FontWeight(style.Weight(500)),
				style.MaxLines(1),
				style.Ellipsis("…"),
			)
		})

		// Subtle micro-action row (Pin / Hide)
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			pinLabel := loc.T("action.pin")
			pinAct := model.ActionPin
			if app.Override.Pinned {
				pinLabel = loc.T("action.unpin")
				pinAct = model.ActionUnpin
			}
			ui.ButtonBase().Key("lppin-"+app.Entry.AppID).Label(pinLabel).
				Style(
					style.Padding(1, 6),
					style.Radius(5),
					style.Background(sem.BadgeBg),
					style.Cursor(style.CursorPointer),
				).
				OnClick(func() {
					l.core.Dispatch(appcore.Action{
						Type:       appcore.ActionInvokeItem,
						ResultID:   item.ResultID,
						ItemAction: pinAct,
					})
				}).
				Children(func() {
					ui.Text(pinLabel).PassThrough(true).Style(style.TextColor(palette.TextMuted), style.FontSize(10))
				})

			hideLabel := loc.T("action.hide")
			ui.ButtonBase().Key("lphide-"+app.Entry.AppID).Label(hideLabel).
				Style(
					style.Padding(1, 6),
					style.Radius(5),
					style.Background(sem.BadgeBg),
					style.Cursor(style.CursorPointer),
				).
				OnClick(func() {
					l.core.Dispatch(appcore.Action{
						Type:       appcore.ActionInvokeItem,
						ResultID:   item.ResultID,
						ItemAction: model.ActionHide,
					})
				}).
				Children(func() {
					ui.Text(hideLabel).PassThrough(true).Style(style.TextColor(palette.TextMuted), style.FontSize(10))
				})
		})
	})
	_ = kit
}

func (l *LauncherUI) renderThemedPill(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, mat MaterialSpec, key, label string, active bool, onClick func()) {
	btn := kit.Button(c, controls.ButtonOptions{
		Label:   label,
		Primary: active,
	}).Key(key).AccessSelected(active).Checked(active).OnClick(onClick)
	_ = btn
	_ = palette
	_ = sem
	_ = mat
}
