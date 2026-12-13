package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Crisp custom vector SVG icons (24x24 viewBox, 1.85px round stroke) rendered natively via MyGo ui.Icon,
// inheriting theme text color automatically in Light/Dark & all 4 Deziro materials.
var (
	svgSearch       = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.8-3.8"/></svg>`)
	svgLaunchpad    = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="3.5" width="6.5" height="6.5" rx="1.6"/><rect x="14" y="3.5" width="6.5" height="6.5" rx="1.6"/><rect x="3.5" y="14" width="6.5" height="6.5" rx="1.6"/><rect x="14" y="14" width="6.5" height="6.5" rx="1.6"/></svg>`)
	svgSettings     = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.85" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.01a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.01a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>`)
	svgDiagnostics  = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><polyline points="22 12 18 12 15 20 9 4 6 12 2 12"/></svg>`)
	svgSun          = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="4"/><path d="M12 2.5v2"/><path d="M12 19.5v2"/><path d="m4.93 4.93 1.41 1.41"/><path d="m17.66 17.66 1.41 1.41"/><path d="M2.5 12h2"/><path d="M19.5 12h2"/><path d="m4.93 19.07 1.41-1.41"/><path d="m17.66 6.34 1.41-1.41"/></svg>`)
	svgMoon         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M20.5 14.5A8.5 8.5 0 1 1 9.5 3.5a7 7 0 0 0 11 11z"/></svg>`)
	svgMinimize     = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M5 12h14"/></svg>`)
	svgClose        = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M18 6 6 18"/><path d="m6 6 12 12"/></svg>`)
	svgBack         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m15 18-6-6 6-6"/></svg>`)
	svgChevronLeft  = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m15 18-6-6 6-6"/></svg>`)
	svgChevronRight = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m9 18 6-6-6-6"/></svg>`)
	svgChevronDown  = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m6 9 6 6 6-6"/></svg>`)
	svgOpen         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M15 3h6v6"/><path d="M10 14 21 3"/><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/></svg>`)
	svgLaunch       = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><polygon points="6.5 4.5 19.5 12 6.5 19.5 6.5 4.5"/></svg>`)
	svgReveal       = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M3 7a2 2 0 0 1 2-2h4.2l2 2.2H19a2 2 0 0 1 2 2v1H3z"/><path d="M3 10h18l-1.6 8.2A2 2 0 0 1 17.4 20H6.6a2 2 0 0 1-2-1.8z"/></svg>`)
	svgCopy         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="11" height="11" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>`)
	svgCopyID       = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="5" width="18" height="14" rx="2"/><path d="M7 9h4"/><path d="M7 13h2"/><path d="M14 15v-6h2.2a1.8 1.8 0 0 1 0 3.6H14"/></svg>`)
	svgPin          = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17v5"/><path d="M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16h14v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V6a1 1 0 0 1 1-1h.5V3h-9v2H8a1 1 0 0 1 1 1z"/></svg>`)
	svgUnpin        = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M12 17v5"/><path d="M15 9.34V6a1 1 0 0 1 1-1h.5V3h-9v2H8a1 1 0 0 1 1 1v.5"/><path d="m2 2 20 20"/><path d="M9 9v1.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16h11"/></svg>`)
	svgHide         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M9.88 9.88a3 3 0 1 0 4.24 4.24"/><path d="M10.73 5.08A10.43 10.43 0 0 1 12 5c7 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68"/><path d="M6.61 6.61A13.526 13.526 0 0 0 2 12s3 7 10 7a9.74 9.74 0 0 0 5.39-1.61"/><path d="m2 2 20 20"/></svg>`)
	svgEdit         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M12 20h9"/><path d="M16.5 3.5a2.12 2.12 0 0 1 3 3L7 19l-4 1 1-4Z"/></svg>`)
	svgAdd          = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><path d="M12 5v14"/><path d="M5 12h14"/></svg>`)
	svgGridPlus     = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="3.5" width="6.5" height="6.5" rx="1.5"/><rect x="14" y="3.5" width="6.5" height="6.5" rx="1.5"/><rect x="3.5" y="14" width="6.5" height="6.5" rx="1.5"/><path d="M17.25 14v6.5"/><path d="M14 17.25h6.5"/></svg>`)
	svgFolderPlus   = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6.5A2.5 2.5 0 0 1 5.5 4h3.8l2 2.4h7.2A2.5 2.5 0 0 1 21 8.9v8.6a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 17.5z"/><path d="M12 10.5v5"/><path d="M9.5 13h5"/></svg>`)
	svgTrash        = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6h18"/><path d="M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6"/><path d="M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/></svg>`)
	svgRefresh      = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 1 1-2.64-6.36"/><path d="M21 3v6h-6"/></svg>`)
	svgPause        = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"><rect x="6" y="4" width="4" height="16" rx="1"/><rect x="14" y="4" width="4" height="16" rx="1"/></svg>`)
	svgPlay         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polygon points="6 4 20 12 6 20 6 4"/></svg>`)
	svgMore         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="currentColor"><circle cx="5" cy="12" r="1.7"/><circle cx="12" cy="12" r="1.7"/><circle cx="19" cy="12" r="1.7"/></svg>`)
	svgTags         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M12 2H2v10l9.29 9.29a1 1 0 0 0 1.41 0l6.59-6.59a1 1 0 0 0 0-1.41Z"/><circle cx="7.5" cy="7.5" r="1.2" fill="currentColor"/></svg>`)
	svgFile         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z"/><path d="M14 2v6h6"/></svg>`)
	svgDocText      = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8Z"/><path d="M14 2v6h6"/><path d="M8 13h8"/><path d="M8 17h6"/></svg>`)
	svgRestoreEye   = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7-10-7-10-7Z"/><circle cx="12" cy="12" r="3"/></svg>`)
	svgUngroup      = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6.5A2.5 2.5 0 0 1 5.5 4h3.8l2 2.4h7.2A2.5 2.5 0 0 1 21 8.9v8.6a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 17.5z"/><path d="M9.5 13h5"/></svg>`)
	svgLinkURI      = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M10 13a5 5 0 0 0 7.54.54l3-3a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M14 11a5 5 0 0 0-7.54-.54l-3 3a5 5 0 0 0 7.07 7.07l1.71-1.71"/></svg>`)
	svgQuoteCopy    = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round"><path d="M6 10h4v5H6z"/><path d="M6 10c0-3 1.5-5 4-6"/><path d="M14 10h4v5h-4z"/><path d="M14 10c0-3 1.5-5 4-6"/></svg>`)
)

func mustSVG(raw string) *ui.SVG {
	s, err := ui.ParseSVG([]byte(raw))
	if err != nil {
		panic("invalid embedded svg: " + err.Error())
	}
	return s
}

// renderIconBtn draws ONE uniform 28x28 deziro-ui themed vector icon button:
// transparent resting background, uniform 7px corner radius, crisp theme hover fill, ZERO mismatched borders!
func renderIconBtn(key string, icon *ui.SVG, label string, size float32, palette *ui.Theme, sem SemanticColors, active, danger, disabled bool, onClick func()) ui.Element {
	if size <= 0 {
		size = 28
	}
	iconSize := size * 0.54
	if iconSize < 14 {
		iconSize = 14
	}
	if iconSize > 18 {
		iconSize = 18
	}

	bg := style.Transparent
	fg := palette.TextMuted
	hoverBg := palette.SurfaceHover
	hoverFg := palette.Text
	if active {
		bg = sem.AccentSoft
		fg = palette.Accent
		hoverBg = sem.AccentSoft
		hoverFg = palette.Accent
	}
	if danger {
		hoverBg = sem.DangerSoft
		hoverFg = sem.Danger
	}
	if disabled {
		fg = palette.TextMuted.Alpha(0.42)
	}

	btn := ui.ButtonBase().
		Key(key).
		Label(label).
		Tooltip(label).
		Disabled(disabled).
		FocusRing(true).
		Style(
			style.Width(size),
			style.Height(size),
			style.Radius(7),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Shrink(0),
			style.Background(bg),
			style.BorderWidth(0),
			style.TextColor(fg),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(hoverBg), style.TextColor(hoverFg)),
			style.Disabled(style.Cursor(style.CursorDefault), style.Opacity(0.45)),
		)
	if onClick != nil && !disabled {
		btn.OnClick(onClick)
	}
	btn.Children(func() {
		ui.Icon(icon).Style(style.Width(iconSize), style.Height(iconSize)).PassThrough(true)
	})
	return btn
}

// renderSecondaryButton renders an authentic deziro-ui Liquid Glass / material secondary action button
// using uikit.SettingsDataAction (which preserves FillRange, BorderRange, Shadows & BackdropBlur — ZERO flat opaque white box!).
func renderSecondaryButton(c *ui.Context, uk uikit.Kit, label string, height float32, disabled bool) ui.Element {
	if height <= 0 {
		height = 32
	}
	return uk.SettingsDataAction(c, label, "", disabled).Style(
		style.Height(height),
		style.Padding(0, 12),
		style.Justify(style.Center),
		style.Align(style.Center),
	)
}

// renderNoWrapSelect renders a single-line, adequate-width, scrollable themed dropdown built on
// MyGo's accessible ui.SelectBase with authentic translucent Liquid Glass / material surfaces
// (Fix #2 Image 4: eliminates mid-word wrapping in both trigger and popup!).
func renderNoWrapSelect(c *ui.Context, mat MaterialSpec, selected *ui.Signal[string], label string, options []uikit.SelectOption, minWidth float32, disabled bool) ui.Element {
	palette := c.Theme()
	if minWidth < 150 {
		minWidth = 220
	}
	name := func() string {
		val := selected.Get()
		for _, opt := range options {
			if opt.Value == val {
				return opt.Label
			}
		}
		return label
	}

	parts := ui.SelectBase(selected)
	trigger := parts.Trigger.Label(label).Disabled(disabled).DimDisabled(false).FocusRing(true)
	bg := style.RGBA(255, 255, 255, 0.78)
	hoverBg := style.RGBA(255, 255, 255, 0.92)
	if mat.Dark {
		bg = style.RGBA(42, 56, 82, 0.72)
		hoverBg = style.RGBA(62, 82, 118, 0.86)
	}
	if mat.Material == model.MaterialFlat {
		bg = palette.Surface
		hoverBg = palette.SurfaceHover
	}
	border := palette.Border
	trigger.Style(
		style.Width(style.Percent(100)),
		style.MinWidth(minWidth),
		style.Height(32),
		style.Padding(0, 8, 0, 10),
		style.Radius(palette.Radius),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.Align(style.Center),
		style.Gap(6),
		style.Cursor(style.CursorPointer),
		style.Hover(style.Background(hoverBg), style.BorderColor(palette.Accent.Alpha(0.45))),
		style.Focused(style.BorderColor(palette.Accent)),
		style.Disabled(style.Cursor(style.CursorDefault), style.Opacity(0.5)),
	)

	trigger.Children(func() {
		ui.Text(name).PassThrough(true).Style(
			style.Grow(1),
			style.MinWidth(0),
			style.SingleLine(true),
			style.Ellipsis("…"),
			style.TextColor(palette.Text),
			style.FontSize(13),
		)
		ui.Icon(svgChevronDown).PassThrough(true).Style(
			style.Width(14),
			style.Height(14),
			style.Shrink(0),
			style.TextColor(palette.TextMuted),
		)
	})

	trigSize := trigger.Size()
	popupBg := style.RGBA(255, 255, 255, 0.94)
	if mat.Dark {
		popupBg = style.RGBA(28, 32, 44, 0.95)
	}
	parts.Popup(func(panel ui.Element) {
		panel.Style(
			style.MinWidth(func() float32 {
				w := trigSize.Get().Width
				if w < minWidth {
					return minWidth
				}
				return w
			}),
			style.Padding(4),
			style.Radius(10),
			style.Background(popupBg),
			style.BorderWidth(1),
			style.BorderColor(border),
			style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 22, Color: style.RGBA(0, 0, 0, 0.16)}),
			style.MarginTop(4),
		)
		ui.ScrollView().Style(style.Width(style.Percent(100)), style.MaxHeight(260)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(2)).Children(func() {
				for _, opt := range options {
					opt := opt
					item := parts.Item(opt.Value).Key(opt.Value).Label(opt.Label).Disabled(opt.Disabled).DimDisabled(false)
					item.Style(
						style.Width(style.Percent(100)),
						style.MinHeight(30),
						style.Padding(0, 10),
						style.Radius(7),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(palette.Selection)),
						style.Focused(style.Background(palette.Selection)),
						style.Checked(style.Background(palette.Selection)),
						style.Disabled(style.Cursor(style.CursorDefault), style.Opacity(0.45)),
					)
					item.Children(func() {
						ui.Text(opt.Label).PassThrough(true).Style(
							style.Grow(1),
							style.MinWidth(0),
							style.SingleLine(true),
							style.Ellipsis("…"),
							style.FontSize(13),
							style.TextColor(func() style.Color {
								if opt.Disabled {
									return palette.TextMuted
								}
								if selected.Get() == opt.Value {
									return palette.Accent
								}
								return palette.Text
							}),
						)
					})
				}
			})
		})
	})
	return trigger
}

// renderAnchoredMoreMenu attaches an accessible ui.MenuBase directly to the clicked "..." trigger button
// so the dropdown ALWAYS opens anchored right beside the "..." button (clamped inside window bounds!)
// instead of jumping to (0,0) (v0.1.5 REG-034).
func renderAnchoredMoreMenu(key, label string, open *ui.Signal[bool], palette *ui.Theme, mat MaterialSpec, actions func() []uikit.MenuAction) ui.Element {
	m := ui.MenuBase(open)
	m.Trigger.
		Key(key).
		Label(label).
		Tooltip(label).
		FocusRing(true).
		Style(
			style.Width(28),
			style.Height(28),
			style.Radius(7),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Shrink(0),
			style.Background(style.Transparent),
			style.BorderWidth(0),
			style.TextColor(palette.TextMuted),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(palette.SurfaceHover), style.TextColor(palette.Text)),
		).
		Children(func() {
			ui.Icon(svgMore).Style(style.Width(15), style.Height(15)).PassThrough(true)
		})

	popupBg := style.RGBA(255, 255, 255, 0.94)
	if mat.Dark {
		popupBg = style.RGBA(28, 32, 44, 0.95)
	}
	border := palette.Border
	if mat.UseGlass {
		border = mat.RowBorder
	}
	m.Popup(func(panel ui.Element) {
		panel.Style(
			style.MinWidth(180),
			style.Padding(4),
			style.Radius(10),
			style.Background(popupBg),
			style.BorderWidth(1),
			style.BorderColor(border),
			style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 22, Color: style.RGBA(0, 0, 0, 0.18)}),
		)
		ui.Column().Style(style.Width(style.Percent(100)), style.Gap(2)).Children(func() {
			for idx, act := range actions() {
				act := act
				if act.Label == "" {
					continue
				}
				it := m.Item().
					Key(key + "-item-" + act.Label).
					Label(act.Label).
					Disabled(act.Disabled).
					Style(
						style.Width(style.Percent(100)),
						style.MinHeight(30),
						style.Padding(0, 10),
						style.Radius(7),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(palette.Selection)),
						style.Focused(style.Background(palette.Selection)),
						style.Disabled(style.Cursor(style.CursorDefault), style.Opacity(0.45)),
					)
				if act.Run != nil && !act.Disabled {
					it.OnClick(act.Run)
				}
				it.Children(func() {
					ui.Text(act.Label).PassThrough(true).Style(
						style.Grow(1),
						style.MinWidth(0),
						style.SingleLine(true),
						style.Ellipsis("…"),
						style.FontSize(13),
						style.TextColor(palette.Text),
					)
				})
				_ = idx
			}
		})
	}, ui.Placement{Offset: 4, EdgeMargin: 6})
	return m.Trigger
}

// renderThemedCheckbox renders MyGo's native accessible CheckboxBase with guaranteed high-contrast
// solid accent fill behind a crisp white checkmark in BOTH Light and Dark modes (Fix #1 Image 1:
// eliminates uikit.Checkbox's FillRange grey-on-white bleed AND eliminates the reactive signal warning!).
func renderThemedCheckbox(c *ui.Context, checked *ui.Signal[bool], label string) ui.Element {
	palette := c.Theme()
	accent := palette.Accent
	if accent.A == 0 {
		accent = style.Hex("#006bd6")
	}
	// Guarantee full opaque solid accent fill so white ✓ is razor-sharp in Light & Dark modes!
	solidAccent := accent.Alpha(1.0)
	checkFg := style.Hex("#ffffff")

	row := ui.CheckboxBase(checked).
		Label(label).
		FocusRing(true).
		Style(
			style.Width(style.Fill),
			style.MinHeight(32),
			style.Align(style.Center),
			style.Gap(8),
			style.Cursor(style.CursorPointer),
			style.Disabled(style.Cursor(style.CursorDefault)),
		)
	row.Children(func() {
		mark := ui.Box().PassThrough(true).Style(
			style.Width(18),
			style.Height(18),
			style.Radius(5),
			style.Shrink(0),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.BorderWidth(1.5),
			style.Dynamic(func() style.Attr {
				if checked.Get() {
					return style.Of(
						style.Background(solidAccent),
						style.BorderColor(solidAccent),
					)
				}
				return style.Of(
					style.Background(palette.Surface),
					style.BorderColor(palette.Border),
					style.Hover(style.BorderColor(solidAccent)),
				)
			}),
		)
		mark.Children(func() {
			ui.Show(checked, func() {
				ui.Text("✓").Style(
					style.TextColor(checkFg),
					style.FontSize(12),
					style.FontWeight(style.Weight(700)),
				).PassThrough(true)
			})
		})
		ui.Text(label).Style(
			style.Grow(1),
			style.TextColor(palette.Text),
			style.FontSize(13),
		).PassThrough(true)
	})
	return row
}
