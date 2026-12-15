package mygoui

import (
	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Secondary panels float above already drawn text and icons. Frost the
// underlying app once and tint the face separately. The desktop itself
// keeps its configured opacity, including zero.
func (m MaterialSpec) overlayFace(panel ui.Element, p *ui.Theme, radius float32) {
	edge := p.Border
	if m.Material == model.MaterialLiquidGlass && m.SpecularRim.A > 0 {
		edge = m.SpecularRim
	}
	panel.Style(style.Radius(radius), style.BorderColor(edge), style.BorderWidth(1), style.Shadow(m.SurfaceElevated))
	if m.UseGlass {
		panel.Material(glass.Glass{Style: glass.Regular, Tint: m.GlassTint})
	} else if m.UseFrostBlur {
		panel.Material(glass.Blur{Radius: 24})
	}
	ui.Box().PassThrough(true).Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left(0), style.Right(0), style.Radius(radius-1), style.Background(m.OverlayCardBg()))
}

type panelOptions struct {
	key, title, closeLabel, backLabel string
	width                             float32
	back, close                       func()
	footer                            func()
}

func (l *LauncherUI) dialog(c *ui.Context, open *ui.Signal[bool], opt panelOptions, body func(backdrop ui.Element)) {
	p, mat := c.Theme(), l.overlayMaterial
	sem := DeriveSemanticColors(mat.Dark, p)
	if opt.width == 0 {
		opt.width = 628
	}
	if opt.close == nil {
		opt.close = func() { open.Set(false) }
	}
	controls.DialogView(open, controls.DialogOptions{Title: opt.title}, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(style.RGBA(9, 16, 30, .22)))
		panel.Key("dialog-"+opt.key).Style(
			style.Width(func() float32 { return max(0, min(c.Size().Get().Width-32, opt.width)) }),
			style.Padding(15, 18, 17, 18), style.Gap(12))
		mat.overlayFace(panel, p, 17)
		ui.Row().Key("dialog-heading").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(9), style.Shrink(0)).Children(func() {
			if opt.back != nil {
				renderIconBtn("dialog-back", svgBack, opt.backLabel, controlHeight(p), p, sem, false, false, false, opt.back)
			}
			ui.Text(opt.title).Style(style.TextColor(p.Text), style.FontWeight(style.Weight(650)), style.FontSize(p.FontSize+4), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"))
			renderIconBtn("dialog-close", svgClose, opt.closeLabel, controlHeight(p), p, sem, false, false, false, opt.close)
		})
		ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(sem.Divider), style.Shrink(0))
		maxBody := func() float32 {
			chrome := float32(32+34+25) + controlHeight(p)
			if opt.footer != nil {
				chrome += controlHeight(p) + 12
			}
			return max(90, c.Size().Get().Height-chrome)
		}
		ui.ScrollView().Key("dialog-scroll-"+opt.key).Style(style.Width(style.Percent(100)), style.MaxHeight(maxBody), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(10), style.Padding(2, 7, 3, 2)).Children(func() { body(backdrop) })
		})
		if opt.footer != nil {
			opt.footer()
		}
	})
}

func (l *LauncherUI) editorPanel(c *ui.Context, open *ui.Signal[bool], opt uikit.DialogViewOptions, body, footer func()) {
	l.dialog(c, open, panelOptions{key: opt.Title, title: opt.Title, closeLabel: opt.CloseLabel, footer: footer}, func(ui.Element) { body() })
}

func (l *LauncherUI) confirmation(c *ui.Context, open *ui.Signal[bool], opt uikit.ConfirmationOptions) {
	footer := func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8), style.Justify(style.End), style.Shrink(0)).Children(func() {
			cancel := secondary(c, opt.CancelLabel, false).Key("dialog-cancel").OnClick(func() { open.Set(false) })
			controls.RequestDialogFocus(cancel)
			primary(c, opt.ConfirmLabel, false).Key("dialog-confirm").OnClick(opt.Confirm)
		})
	}
	l.dialog(c, open, panelOptions{key: opt.Title, title: opt.Title, closeLabel: opt.CloseLabel, width: 490, footer: footer}, func(ui.Element) {
		ui.Text(opt.Message).Style(style.Width(style.Percent(100)), style.TextColor(c.Theme().Text), style.FontSize(c.Theme().FontSize))
	})
}
