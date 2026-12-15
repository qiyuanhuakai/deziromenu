package mygoui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (m MaterialSpec) dialogBackdrop() style.Color {
	opacity := float32(.20)
	if m.Material == model.MaterialFlat {
		opacity = .45
	}
	return style.RGBA(0, 0, 0, opacity)
}

func (m MaterialSpec) dialogSurface(c *ui.Context) ui.Element {
	mode := "light"
	if m.Dark {
		mode = "dark"
	}
	loadCompiledThemes()
	kit, err := dialogThemes[m.Material].Kit(mode)
	if err != nil {
		kit = controls.NewKit(m.Tokens, m.Dark)
	}
	if m.LowPerformance {
		kit = kit.WithOpaqueOverlays()
	}
	return kit.WithInterfaceFont(m.FontStack).WindowSurface(c).Style(style.FontSize(c.Theme().FontSize))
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
		backdrop.Style(style.Background(mat.dialogBackdrop()))
		panel.Key("dialog-" + opt.key).Style(
			style.Width(func() float32 { return max(0, min(c.Size().Get().Width-32, opt.width)) }))
		mat.dialogSurface(c).Style(style.Width(style.Percent(100)), style.Padding(15, 18, 17, 18), style.Gap(12)).Children(func() {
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
	})
}

func (l *LauncherUI) editorPanel(c *ui.Context, open *ui.Signal[bool], opt uikit.DialogViewOptions, body, footer func()) {
	l.dialog(c, open, panelOptions{key: opt.Title, title: opt.Title, closeLabel: opt.CloseLabel, footer: footer}, func(ui.Element) { body() })
}
