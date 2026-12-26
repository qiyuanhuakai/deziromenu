package mygoui

import (
	"runtime"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// GTK's AT-SPI bridge assumes that every tab list is backed by a
// GtkNotebook widget. The custom surface has no such widget. Expose its
// two mutually exclusive views as a radio group on Linux.
func surfaceSwitchRoles() (ui.AccessRole, ui.AccessRole) {
	if runtime.GOOS == "linux" {
		return ui.RoleRadioGroup, ui.RoleRadio
	}
	return ui.RoleTabList, ui.RoleTab
}

// renderDezirclipTopBar renders the sleek custom frameless top bar (v0.1.3):
// App Icon + unified Search|Launchpad tabs (or Back + title) + DragWindow() spacer +
// authentic deziro-ui IconButton controls: Pin/Unpin, Settings, Close (NO Minimize button!).
func (l *LauncherUI) renderDezirclipTopBar(c *ui.Context, uk desktopKit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	ui.Row().Key("dezirclip-topbar").
		Role(ui.RoleToolbar).
		Label(loc.T("app.name")).
		Style(
			style.Width(style.Percent(100)),
			style.Height(44),
			style.Padding(0, 12),
			style.Align(style.Center),
			style.Gap(8),
			style.BorderWidth(0, 0, 1, 0),
			style.BorderColor(sem.Divider),
			style.Shrink(0),
		).Children(func() {
		// Left cluster: Brand + Unified Tabs (on Launcher) OR Back + Title (on Settings/Onboarding)
		if vm.ActiveView == appcore.ViewLauncher || vm.ActiveView == appcore.ViewLibrary {
			launcher := vm.ActiveView == appcore.ViewLauncher
			search := launcher && vm.Surface != model.SurfaceLaunchpad
			if l.logoBitmap != nil {
				ui.Image(l.logoBitmap).Style(style.Width(22), style.Height(22), style.Shrink(0))
			}

			// Commands and Favorites are destinations, not file search scopes.
			groupRole, _ := surfaceSwitchRoles()
			groupPaint := style.Of(style.Radius(9), style.Background(sem.SurfaceAlt), style.BorderWidth(1), style.BorderColor(sem.Divider))
			if mat.hasSkinPaint() {
				groupPaint = style.Background(style.Transparent)
			}
			ui.Row().Key("unified-surface-tabs").
				Role(groupRole).
				FocusGroup(ui.Horizontal).
				Label(loc.T("app.name")).
				Style(
					style.Align(style.Center),
					style.Gap(2),
					style.Padding(3, 3),
					groupPaint,
					style.Shrink(0),
				).Children(func() {
				l.renderSurfaceTab(
					"tab-search",
					svgSearch,
					loc.T("surface.search"),
					FormatHotkeyBindingLoc(loc, vm.SearchHotkey),
					search && !vm.CommandMode,
					palette, mat,
					func() {
						action := appcore.ActionOpenSearch
						if vm.CommandMode {
							action = appcore.ActionCommandMode
						}
						l.focusSearch.Set(true)
						l.core.Dispatch(appcore.Action{Type: action})
					},
				)
				l.renderSurfaceTab(
					"tab-launchpad",
					svgLaunchpad,
					loc.T("surface.launchpad"),
					FormatHotkeyBindingLoc(loc, vm.LaunchpadHotkey),
					launcher && vm.Surface == model.SurfaceLaunchpad,
					palette, mat,
					func() {
						l.focusLP.Set(true)
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
					},
				)
				l.renderSurfaceTab("tab-favorites", svgStar, loc.T("lib.title"), loc.T("lib.filter"), vm.ActiveView == appcore.ViewLibrary, palette, mat, func() {
					if vm.ActiveView != appcore.ViewLibrary {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary})
					}
				})
				l.renderSurfaceTab("tab-commands", svgCommand, loc.T("cmd.title"), loc.T("cmd.hint"), search && vm.CommandMode, palette, mat, func() {
					action := appcore.ActionCommandMode
					if vm.CommandMode {
						action = appcore.ActionOpenSearch
					}
					l.focusSearch.Set(true)
					l.core.Dispatch(appcore.Action{Type: action})
				})
			})
		} else {
			if vm.ActiveView != appcore.ViewOnboarding {
				uk.toolbar().IconButton(c, svgBack, loc.T("nav.back"), false, false).Key("topbar-back").OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionViewBack})
				})
			}
			if l.logoBitmap != nil {
				ui.Image(l.logoBitmap).Style(style.Width(22), style.Height(22), style.Shrink(0))
			}
			title := loc.T("app.name")
			switch vm.ActiveView {
			case appcore.ViewSettings:
				title = loc.T("settings.title")
			case appcore.ViewDiagnostics:
				title = loc.T("diag.title")
			case appcore.ViewOnboarding:
				title = loc.T("onboarding.title")
			}
			ui.Text(title).Style(
				style.TextColor(palette.Text),
				style.FontSize(float32(mat.Tokens.FontSize+1)),
				style.FontWeight(style.Weight(600)),
				style.Shrink(0),
			)
		}

		// Middle: Frameless window drag region (dezirclip pattern!)
		ui.Row().Key("topbar-drag-region").
			DragWindow().
			Style(
				style.Grow(1),
				style.MinWidth(24),
				style.Height(style.Percent(100)),
				style.Align(style.Center),
				style.Cursor(style.CursorGrab),
			)

		// Right cluster: Pin/Unpin window + Settings + Close/Hide (NO Minimize, NO Light/Dark toggle, NO Diagnostics!)
		ui.Row().Key("topbar-actions").Style(style.Align(style.Center), style.Gap(4), style.Shrink(0)).Children(func() {
			// Window Pin / Unpin (stays Always-On-Top & disables click-outside hide while pinned!)
			pinIcon := svgPin
			pinLabel := loc.T("window.pin")
			if vm.WindowPinned {
				pinIcon = svgUnpin
				pinLabel = loc.T("window.unpin")
			}
			uk.toolbar().IconButton(c, pinIcon, pinLabel, vm.WindowPinned, false).Key("topbar-pin").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionToggleWindowPin})
			})

			// Settings Icon Button (authentic deziro-ui IconButton)
			uk.toolbar().IconButton(c, svgSettings, loc.T("nav.settings"), vm.ActiveView == appcore.ViewSettings, false).Key("topbar-settings").OnClick(func() {
				if vm.ActiveView == appcore.ViewSettings {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionViewBack})
				} else {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
				}
			})

			// Subtle 1px vertical hairline before close button
			ui.Box().Style(
				style.Width(1),
				style.Height(16),
				style.Background(sem.Divider),
				style.Margin(0, 4),
				style.Shrink(0),
			)

			l.renderWindowClose(c, uk, loc, "topbar-close")
		})
	})
}

// Both window layouts hide through the host so temporary searches restore
// the previous session and the tray icon and global shortcuts stay active.
func (l *LauncherUI) renderWindowClose(c *ui.Context, uk desktopKit, loc i18n.Localizer, key string) {
	uk.toolbar().IconButton(c, svgClose, loc.T("window.close"), false, false).
		Key(key).Style(style.Shrink(0)).OnClick(func() {
		if l.hooks.OnHidePanel != nil {
			l.hooks.OnHidePanel()
		}
	})
}

func (l *LauncherUI) renderSurfaceTab(key string, icon *ui.SVG, label, tooltip string, active bool, palette *ui.Theme, mat MaterialSpec, onClick func()) {
	bg := style.Transparent
	fg := palette.TextMuted
	hoverBg := palette.SurfaceHover
	if active {
		bg = palette.Accent
		fg = palette.AccentText
		hoverBg = palette.Accent
	}
	paint := style.Of(style.Radius(6), style.Background(bg), style.Hover(style.Background(hoverBg)))
	if mat.hasSkinPaint() {
		paint, fg = mat.tabPaint(active)
	}
	_, role := surfaceSwitchRoles()
	btn := ui.ButtonBase().
		Key(key).
		Role(role).
		Label(label).
		Tooltip(tooltip).
		AccessSelected(active).
		Checked(active).
		FocusRing(true).
		Style(
			style.Height(26),
			style.Padding(0, 11),
			paint,
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Gap(5),
			style.TextColor(fg),
			style.Cursor(style.CursorPointer),
		).OnClick(onClick)
	btn.Children(func() {
		ui.Icon(icon).Style(style.Width(13), style.Height(13)).PassThrough(true)
		ui.Text(label).Style(
			style.TextColor(fg),
			style.FontSize(min(16, max(11, palette.FontSize-1))),
			style.FontWeight(style.Weight(600)),
		).PassThrough(true)
	})
}
