package mygoui

import (
	"fmt"
	"image"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func (l *LauncherUI) previewPane(c *ui.Context, uk uikit.Kit, loc i18n.Localizer) {
	p := c.Theme()
	ui.Dynamic(func() {
		v := l.previewSig.Get()
		if v == nil {
			return
		}
		ui.Column().Key("preview").Style(style.Width(style.Percent(43)), style.MinWidth(0), style.Height(style.Percent(100)), style.Gap(6), style.Padding(6, 10), style.Shrink(0), style.Overflow(style.Clip)).Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(5)).Children(func() {
				ui.Text(filepath.Base(v.Path)).Tooltip(v.Path).Style(style.TextColor(p.Text), style.FontSize(15), style.FontWeight(style.Weight(600)), style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"))
				renderSecondaryButton(c, uk, loc.T("action.open"), 28, false).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionInvokeItem, ResultID: v.Target, ItemAction: model.ActionOpen})
				})
				uk.IconButton(c, "close", loc.T("nav.close"), false, false).Key("preview-close").OnClick(func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview}) })
			})
			meta := func(s string) {
				ui.Text(s).Tooltip(s).Style(style.Width(style.Percent(100)), style.TextColor(p.TextMuted), style.FontSize(12), style.MaxLines(2), style.Ellipsis("…"))
			}
			meta(v.Path)
			if v.Plugin != "" {
				meta(v.Plugin)
				renderSecondaryButton(c, uk, loc.T("ext.nativePreview"), 28, false).Key("native-preview").OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Enabled: true, ResultID: v.Target})
				})
			}
			d := v.Data
			if v.Error != "" {
				meta(loc.T("prv.unavailable"))
				if v.Plugin != "" {
					meta(v.Error)
				}
				return
			}
			if d == nil {
				meta(loc.T("prv.busy"))
				return
			}
			kind := strings.ToUpper(strings.TrimPrefix(filepath.Ext(d.Name), "."))
			if v.Folder {
				kind = loc.T("prv.folder")
			} else {
				kind += fmt.Sprintf("  ·  %d B", d.Size)
			}
			meta(kind + "  ·  " + time.Unix(0, d.Modified).Local().Format("2006-01-02 15:04"))
			status := loc.T("prv." + d.Kind)
			for _, s := range []string{d.Encoding, d.Error} {
				if s != "" {
					status += "  ·  " + s
				}
			}
			if d.Kind == "image" {
				status += fmt.Sprintf("  ·  %d × %d", d.OriginalWidth, d.OriginalHeight)
			}
			meta(status)
			if d.Truncated {
				ui.Text(loc.T("prv.limit")).Style(style.FontSize(12), style.TextColor(p.Accent))
			}
			if v.Folder && d.Kind == "metadata" {
				renderSecondaryButton(c, uk, loc.T("prv.more"), 30, false).Key("preview-list").OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Enabled: true, ResultID: v.Target, ItemAction: model.ActionOpen})
				})
				return
			}
			if d.Kind == "image" {
				bmp := ui.NewBitmap(&image.RGBA{Pix: d.Image, Stride: d.Width * 4, Rect: image.Rect(0, 0, d.Width, d.Height)})
				ui.Dynamic(func() {
					w, h := float32(d.Width), float32(d.Height)
					scale := min(float32(1), float32(max(100, l.winWidth.Get()*40/100-22))/w, float32(max(80, l.winHeight.Get()-380))/h)
					ui.Image(bmp).Style(style.Width(w*scale), style.Height(h*scale))
				})
				return
			}
			if d.Text != "" {
				previewText(c, uk, d.Text, d.Kind == "text")
			}
		})
	})
}

// Only mount one page. Bound layout work even for a 256 KiB minified line.
func previewText(c *ui.Context, uk uikit.Kit, text string, numbers bool) {
	p := c.Theme()
	pages := previewPages(text, numbers)
	index := ui.NewSignal(0)
	ui.Dynamic(func() {
		i := index.Get()
		if len(pages) > 1 {
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.Shrink(0)).Children(func() {
				renderSecondaryButton(c, uk, "‹", 25, i == 0).OnClick(func() { index.Set(max(0, i-1)) })
				ui.Text(fmt.Sprintf("%d / %d", i+1, len(pages))).Style(style.TextColor(p.TextMuted), style.FontSize(12))
				renderSecondaryButton(c, uk, "›", 25, i+1 == len(pages)).OnClick(func() { index.Set(min(len(pages)-1, i+1)) })
			})
		}
		ui.ScrollView().Key(fmt.Sprintf("preview-page-%d", i)).Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).Children(func() {
			ui.Text(pages[i]).Style(style.Width(style.Percent(100)), style.TextColor(p.Text), style.FontSize(13))
		})
	})
}

func previewPages(text string, numbers bool) []string {
	pages := []string{}
	var b strings.Builder
	line, rows, col := 1, 0, 0
	for _, r := range text {
		if r == '\r' {
			continue
		}
		if rows >= 40 || b.Len() >= 4096 {
			pages = append(pages, b.String())
			b.Reset()
			rows = 0
		}
		if col == 0 && numbers {
			fmt.Fprintf(&b, "%d   ", line)
		}
		if col >= 80 && r != '\n' {
			b.WriteByte('\n')
			rows++
			col = 1
		}
		if r == '\t' {
			b.WriteString("  ")
		} else {
			b.WriteRune(r)
		}
		col++
		if r == '\n' {
			rows++
			line++
			col = 0
		}
	}
	if b.Len() > 0 || len(pages) == 0 {
		pages = append(pages, b.String())
	}
	return pages
}
