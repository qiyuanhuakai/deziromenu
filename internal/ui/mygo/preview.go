package mygoui

import (
	"fmt"
	"image"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Keep one modal and one focus owner as the selection changes. Only the
// viewer's content (including its bitmap, zoom and scroll state) is replaced.
func (l *LauncherUI) previewViewer(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	ui.Show(func() bool { return l.previewSig.Get() != nil }, func() {
		open := ui.NewSignal(true)
		closeViewer := func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview}) }
		ui.Watch(open.Get, func(on, _ bool) {
			if !on {
				closeViewer()
			}
		})
		controls.DialogView(open, controls.DialogOptions{Title: loc.T("builtin.text-preview")}, func(backdrop, panel ui.Element) {
			backdrop.Style(style.Background(mat.dialogBackdrop()))
			backdrop.OverlayShortcut(0, ui.KeySpace, func() {
				if !c.ShortcutRepeated() {
					closeViewer()
				}
			})
			var documentScroll *previewScroller
			for _, key := range []ui.Key{ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown} {
				backdrop.OverlayShortcut(0, key, func() {
					if documentScroll != nil {
						documentScroll.move(key)
					} else if key == ui.KeyPageUp || key == ui.KeyPageDown {
						l.browse(key)
					}
				})
			}
			for _, key := range []ui.Key{ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown} {
				backdrop.OverlayShortcut(0, key, func() { l.browse(key) })
			}
			panel.Key("preview").Style(style.Width(func() float32 { return max(0, min(830, c.Size().Get().Width-40)) }),
				style.Height(func() float32 { return max(0, min(620, c.Size().Get().Height-40)) }))
			mat.dialogSurface(c).Style(style.Width(style.Percent(100)), style.Height(style.Percent(100)), style.Gap(8),
				style.Padding(10, 14, 12, 14), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
				ui.Dynamic(func() {
					v := l.previewSig.Get()
					if v == nil {
						return
					}
					l.drawPreview(c, uk, mat, sem, loc, v, closeViewer, &documentScroll)
				})
			})
		})
	})
}

func (l *LauncherUI) openPreviewItem(v *appcore.PreviewPanel) {
	vm := l.vm.Peek()
	if vm == nil || vm.Preview != v {
		return
	}
	l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview})
	switch {
	case v.EntryID != "":
		if e, ok := vm.Library.Find(v.EntryID); ok {
			l.libraryOp("run", e)
		}
	case v.FolderID != "":
		l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpadFolder, FolderID: v.FolderID})
	default:
		action := model.ActionOpen
		if v.Item.Kind == model.ItemKindApp {
			action = model.ActionLaunch
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionInvokeItem, ResultID: v.Target, ItemAction: action})
	}
}

func (l *LauncherUI) drawPreview(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, v *appcore.PreviewPanel, closeViewer func(), documentScroll **previewScroller) {
	p := c.Theme()
	title := v.Item.DisplayName
	if title == "" && v.Path != "" {
		title = filepath.Base(v.Path)
	}
	if title == "" {
		title = loc.T("builtin.text-preview")
	}
	info := loc.T("action.open")
	if v.Item.Kind == model.ItemKindApp {
		info = loc.T("action.launch")
	}
	bar := uikit.ViewerToolbarOptions{Title: title, Actions: []uikit.ViewerToolbarAction{
		{Icon: "back", Label: loc.T("prv.previous"), Run: func() { l.stepPreview(v, 0) }},
		{Icon: "forward", Label: loc.T("prv.next"), Run: func() { l.stepPreview(v, 1) }},
		{Icon: "open", Label: info, Disabled: v.Item.Offline || v.Item.Unavailable || v.Item.Stale, Run: func() { l.openPreviewItem(v) }},
		{Icon: "close", Label: loc.T("nav.close"), Run: closeViewer},
	}}
	d := v.Data
	var img uikit.PreviewImage
	mode := previewFormat(v)
	code := ui.NewSignal(mode == "" || mode == "svg" && len(d.Image) == 0 || (mode == "typst" || mode == "json") && d.Rendered == "")
	if d != nil && (d.Kind == "image" || mode == "svg" && len(d.Image) > 0) {
		bar.Zoom = &uikit.ViewerMagnification{Labels: uikit.ImageZoomLabels{In: loc.T("prv.zoomIn"), Out: loc.T("prv.zoomOut"), Actual: loc.T("prv.actual"), Fit: loc.T("prv.fit"), FitLabel: loc.T("prv.fitLabel")}, Change: img.SetZoom, Scale: func() float32 { z, _ := img.Zoom(); return z }, Fit: func() bool { _, fit := img.Zoom(); return fit }}
	}
	// Search providers may add results while the viewer is already open.
	// Refresh just the controls, preserving image zoom and reading position.
	steps := ui.NewMemo(func() previewSteps { return l.previewSteps(v) })
	ui.Dynamic(func() {
		for i, step := range steps.Get() {
			bar.Actions[i].Disabled = step.id == ""
		}
		toolbar := bar
		if mode == "svg" && code.Get() {
			toolbar.Zoom = nil
		}
		uk.ViewerToolbar(c, toolbar).Key("preview-toolbar").Style(style.Shrink(0))
	})
	ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8), style.Shrink(0)).Children(func() {
		if v.EntryKind != "" {
			l.renderMiniTag(loc.T("lib."+v.EntryKind), sem.BadgeBg, p.Text)
		} else {
			l.renderResultKind(v.Item.Kind, loc, p, sem)
		}
		var parts []string
		if d != nil {
			if v.Path != "" && !v.Folder {
				if ext := strings.ToUpper(strings.TrimPrefix(filepath.Ext(d.Name), ".")); ext != "" {
					parts = append(parts, ext)
				}
				parts = append(parts, FormatBytesValue(d.Size))
			}
			if d.Kind != "folder" {
				parts = append(parts, loc.T("prv."+d.Kind))
			}
			if d.Kind == "image" {
				parts = append(parts, fmt.Sprintf("%d × %d", d.OriginalWidth, d.OriginalHeight))
			}
			if d.Encoding != "" {
				parts = append(parts, d.Encoding)
			}
		}
		ui.Text(strings.Join(parts, " · ")).Style(style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"), style.TextColor(p.TextMuted), style.FontSize(max(11, p.FontSize-2)))
		if mode != "" {
			ui.Dynamic(func() {
				source := code.Get()
				l.renderCompactChip("preview-render", loc.T("prv.render"), !source, p, sem, func() { code.Set(false) })
				l.renderCompactChip("preview-source", loc.T("prv.source"), source, p, sem, func() { code.Set(true) })
			})
		} else if d != nil && d.Modified != 0 {
			uikit.PreviewMetadataIcon(c, "clock")
			ui.Text(time.Unix(0, d.Modified).Local().Format("2006-01-02 15:04")).Style(style.TextColor(p.TextMuted), style.FontSize(12), style.Shrink(0))
		}
		if !v.Native && v.Plugin != "" {
			secondary(c, loc.T("ext.nativePreview"), false).Key("native-preview").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionPreview, Enabled: true, ResultID: v.Target})
			})
		}
	})
	ui.Box().Style(style.Height(1), style.Width(style.Percent(100)), style.Background(sem.Divider), style.Shrink(0))
	ui.Column().Key("preview-content").Style(style.Width(style.Percent(100)), style.MinHeight(0), style.Grow(1), style.Gap(6), style.Overflow(style.Clip)).Children(func() {
		switch {
		case v.FolderID != "":
			l.previewLaunchpadFolder(v, p, sem, mat)
		case v.Error != "":
			previewNotice(p, loc.T("prv.unavailable"))
		case v.Private:
			previewNotice(p, loc.T("prv.private"))
		case v.EntryID != "" && v.Item.Unavailable:
			previewNotice(p, loc.T("ext.disabled"))
		case v.Path == "" && v.EntryKind != library.Snippet:
			ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Width(style.Percent(100)), style.Align(style.Center), style.Justify(style.Center), style.Gap(12)).Children(func() {
				if v.Item.Kind == model.ItemKindApp {
					l.renderAppIconBox(v.Item, title, 72, p, sem)
				} else {
					ui.Icon(svgCommand).Style(style.Width(44), style.Height(44), style.TextColor(p.Accent))
				}
				ui.Text(title).Style(style.MaxWidth(style.Percent(95)), style.MaxLines(2), style.Ellipsis("…"), style.FontWeight(style.Weight(600)), style.FontSize(p.FontSize+5), style.TextColor(p.Text))
				if v.Detail != "" {
					ui.Text(v.Detail).Style(style.MaxWidth(style.Percent(93)), style.MaxLines(5), style.Ellipsis("…"), style.FontSize(p.FontSize), style.TextColor(p.TextMuted))
				}
			})
		case d == nil:
			previewNotice(p, loc.T("prv.busy"))
		case d.Kind == "image":
			bmp := ui.NewBitmap(&image.RGBA{Pix: d.Image, Stride: d.Width * 4, Rect: image.Rect(0, 0, d.Width, d.Height)})
			img.Draw(c, bmp, title)
		case d.Error != "":
			previewNotice(p, loc.T(previewErrorKey(d.Error)))
		case v.Folder && d.Kind == "metadata":
			ui.Column().Style(style.Grow(1), style.Width(style.Percent(100)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				secondary(c, loc.T("prv.more"), false).Key("preview-list").OnClick(func() {
					a := appcore.Action{Type: appcore.ActionPreview, ResultID: v.Target, Enabled: true, ItemAction: model.ActionOpen}
					if v.EntryID != "" {
						a.Entry, _ = l.vm.Peek().Library.Find(v.EntryID)
					}
					l.core.Dispatch(a)
				})
			})
		case d.Text != "":
			positions := [2]int{}
			ui.Dynamic(func() {
				source := code.Get()
				switch {
				case !source && mode == "svg":
					if len(d.Image) == 0 {
						previewNotice(p, loc.T("prv.renderUnavailable"))
						return
					}
					bmp := ui.NewBitmap(&image.RGBA{Pix: d.Image, Stride: d.Width * 4, Rect: image.Rect(0, 0, d.Width, d.Height)})
					img.Draw(c, bmp, title)
				case !source && mode == "markdown":
					previewDocument(c, loc, d.Text, d, false, true, documentScroll, &positions[1])
				case !source && (mode == "typst" || mode == "json"):
					if mode == "typst" {
						ui.Text(loc.T("prv.staticTypst")).Style(style.FontSize(12), style.TextColor(p.TextMuted), style.Shrink(0))
					}
					if d.Rendered == "" {
						previewNotice(p, loc.T("prv.renderUnavailable"))
						return
					}
					previewDocument(c, loc, d.Rendered, d, mode == "json", mode == "typst", documentScroll, &positions[1])
				default:
					previewDocument(c, loc, d.Text, d, d.Kind == "text" && v.EntryKind != library.Snippet, false, documentScroll, &positions[0])
				}
			})
		default:
			previewNotice(p, loc.T("prv.empty"))
		}
	})
	if d != nil && d.Truncated {
		ui.Text(loc.T("prv.limit")).Style(style.FontSize(12), style.TextColor(p.Accent), style.Shrink(0))
	}
	ui.Row().Key("preview-footer").Style(style.Width(style.Percent(100)), style.Shrink(0), style.Gap(10), style.Align(style.Center)).Children(func() {
		source := v.Path
		if !v.Native && v.Plugin != "" {
			if vm := l.vm.Peek(); vm != nil && vm.Extensions != nil {
				if i, _, ok := vm.Extensions.Lookup(v.Plugin); ok {
					source = pluginDisplayName(i, loc) + " · " + source
				}
			}
		}
		if source != "" {
			uikit.PreviewMetadataIcon(c, "source")
		}
		ui.Text(source).Tooltip(source).Style(style.Grow(1), style.MinWidth(0), style.TextColor(p.TextMuted), style.FontSize(12), style.MaxLines(1), style.Ellipsis("…"))
		ui.Text(func() string {
			if d != nil && d.Text != "" && (mode != "svg" || code.Get()) {
				return loc.T("prv.scrollHint")
			}
			return loc.T("prv.hint")
		}).Style(style.Shrink(0), style.TextColor(p.TextMuted), style.FontSize(12))
	})
}

func previewNotice(p *ui.Theme, text string) {
	ui.Column().Style(style.Width(style.Percent(100)), style.Grow(1), style.Justify(style.Center), style.Align(style.Center), style.Gap(15)).Children(func() {
		ui.Icon(svgFile).Style(style.Width(40), style.Height(40), style.TextColor(p.TextMuted))
		ui.Text(text).Style(style.MaxWidth(style.Percent(90)), style.TextColor(p.Text), style.FontSize(p.FontSize))
	})
}

func previewErrorKey(code string) string {
	switch code {
	case "format_unsupported", "encoding_unsupported", "undecodable":
		return "prv.unsupported"
	case "corrupted", "encrypted", "scanned_no_text", "permission_denied", "size_exceeded":
		return "prv." + code
	default:
		return "prv.unavailable"
	}
}

func (l *LauncherUI) previewLaunchpadFolder(v *appcore.PreviewPanel, p *ui.Theme, sem SemanticColors, mat MaterialSpec) {
	ui.ScrollView().Style(style.Width(style.Percent(100)), style.Grow(1), style.MinHeight(0)).Children(func() {
		cols := max(2, min(6, (l.winWidth.Get()-80)/120))
		ui.Box().Style(style.Width(style.Percent(100)), style.Columns(style.Repeat(cols, style.Fr(1))), style.Gap(8)).Children(func() {
			for _, item := range v.Members {
				ui.Column().Style(style.MinWidth(0), style.Padding(10), style.Align(style.Center), style.Gap(6), style.Background(sem.SurfaceAlt), style.Radius(mat.RowRadius)).Children(func() {
					l.renderAppIconBox(item, item.DisplayName, 40, p, sem)
					ui.Text(item.DisplayName).Style(style.MaxWidth(style.Percent(100)), style.MaxLines(1), style.Ellipsis("…"), style.TextColor(p.Text), style.FontSize(p.FontSize))
				})
			}
		})
	})
}
