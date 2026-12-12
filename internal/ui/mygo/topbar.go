package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// renderDezirclipTopBar renders the custom frameless top bar inspired by dezirclip:
// brand icon + unified Search/Launchpad segmented tabs (or Back + view title) + draggable region +
// sleek custom vector icon buttons (Theme toggle, Diagnostics, Settings, Minimize, Close).
// Uses zero nested cards — just a clean 44px bar with a 1px hairline bottom separator.
func (l *LauncherUI) renderDezirclipTopBar(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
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
		// Left cluster: Brand + Unified Tabs (on Launcher) OR Back + Title (on Settings/Diagnostics/Onboarding)
		if vm.ActiveView == appcore.ViewLauncher {
			if l.logoBitmap != nil {
				ui.Image(l.logoBitmap).Style(style.Width(22), style.Height(22), style.Shrink(0))
			}

			// Unified Search | Launchpad segmented tab switcher (single unified window!)
			ui.Row().Key("unified-surface-tabs").
				Role(ui.RoleTabList).
				Label(loc.T("app.name")).
				Style(
					style.Align(style.Center),
					style.Gap(2),
					style.Padding(3, 3),
					style.Radius(9),
					style.Background(sem.SurfaceAlt),
					style.BorderWidth(1),
					style.BorderColor(sem.Divider),
					style.Shrink(0),
				).Children(func() {
				l.renderSurfaceTab(
					"tab-search",
					svgSearch,
					loc.T("surface.search"),
					FormatHotkeyBindingLoc(loc, vm.SearchHotkey),
					vm.Surface != model.SurfaceLaunchpad,
					palette, sem,
					func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenSearch})
					},
				)
				l.renderSurfaceTab(
					"tab-launchpad",
					svgLaunchpad,
					loc.T("surface.launchpad"),
					FormatHotkeyBindingLoc(loc, vm.LaunchpadHotkey),
					vm.Surface == model.SurfaceLaunchpad,
					palette, sem,
					func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
					},
				)
			})
		} else {
			if vm.ActiveView != appcore.ViewOnboarding {
				renderIconBtn("topbar-back", svgBack, loc.T("nav.back"), 28, palette, sem, false, false, false, func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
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
				style.FontSize(14),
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

		// Right cluster: Sleek custom vector icon buttons + window controls
		ui.Row().Key("topbar-actions").Style(style.Align(style.Center), style.Gap(4), style.Shrink(0)).Children(func() {
			// Quick Light/Dark Toggle Icon Button
			nextScheme := model.ColorSchemeDark
			themeIcon := svgMoon
			if mat.Dark {
				nextScheme = model.ColorSchemeLight
				themeIcon = svgSun
			}
			renderIconBtn("topbar-theme", themeIcon, loc.T("window.theme_toggle"), 28, palette, sem, false, false, false, func() {
				l.core.Dispatch(appcore.Action{
					Type:        appcore.ActionSetTheme,
					ColorScheme: nextScheme,
				})
			})

			// Diagnostics Icon Button
			renderIconBtn("topbar-diag", svgDiagnostics, loc.T("nav.diagnostics"), 28, palette, sem, vm.ActiveView == appcore.ViewDiagnostics, false, false, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics})
			})

			// Settings Icon Button
			renderIconBtn("topbar-settings", svgSettings, loc.T("nav.settings"), 28, palette, sem, vm.ActiveView == appcore.ViewSettings, false, false, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
			})

			// Subtle 1px vertical hairline before window controls
			ui.Box().Style(
				style.Width(1),
				style.Height(16),
				style.Background(sem.Divider),
				style.Margin(0, 4),
				style.Shrink(0),
			)

			// Minimize Window Button
			renderIconBtn("topbar-min", svgMinimize, loc.T("window.minimize"), 28, palette, sem, false, false, false, func() {
				if l.hooks.OnMinimize != nil {
					l.hooks.OnMinimize()
				} else if l.hooks.OnHidePanel != nil {
					l.hooks.OnHidePanel()
				}
			})

			// Close / Hide Panel Window Button
			renderIconBtn("topbar-close", svgClose, loc.T("window.close"), 28, palette, sem, false, true, false, func() {
				if l.hooks.OnHidePanel != nil {
					l.hooks.OnHidePanel()
				}
			})
		})
		_ = uk
	})
}

func (l *LauncherUI) renderSurfaceTab(key string, icon *ui.SVG, label, tooltip string, active bool, palette *ui.Theme, sem SemanticColors, onClick func()) {
	bg := style.Transparent
	fg := palette.TextMuted
	hoverBg := palette.SurfaceHover
	if active {
		bg = palette.Accent
		fg = style.Hex("#ffffff")
		hoverBg = palette.Accent
	}
	btn := ui.ButtonBase().
		Key(key).
		Role(ui.RoleTab).
		Label(label).
		Tooltip(tooltip).
		AccessSelected(active).
		Checked(active).
		FocusRing(true).
		Style(
			style.Height(26),
			style.Padding(0, 11),
			style.Radius(6),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Gap(5),
			style.Background(bg),
			style.TextColor(fg),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(hoverBg)),
		).OnClick(onClick)
	btn.Children(func() {
		ui.Icon(icon).Style(style.Width(13), style.Height(13)).PassThrough(true)
		ui.Text(label).Style(
			style.TextColor(fg),
			style.FontSize(12),
			style.FontWeight(style.Weight(600)),
		).PassThrough(true)
	})
	_ = sem
}
