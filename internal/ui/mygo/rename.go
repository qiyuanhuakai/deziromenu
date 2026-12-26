package mygoui

import (
	"fmt"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
)

func (v extView) renameTitle() string {
	if v.s.Page == "rename_report" {
		if v.s.RenameUndo() {
			return v.t("rename.undone")
		}
		return v.t("rename.report")
	}
	if v.s.RenameUndo() {
		return v.t("rename.undoTitle")
	}
	return v.t("rename.title")
}

func (v extView) renameFooter(undo bool) func() {
	rows := v.s.RenameRows()
	count := 0
	preview := v.s.Page == "rename_preview"
	for _, r := range rows {
		if preview && r.Status == "ready" || !preview && (r.Status == "done" || r.Status == "unverified") {
			count++
		}
	}
	return func() {
		v.row(func() {
			key := "rename.done"
			if preview {
				key = "rename.ready"
			}
			ui.Text(fmt.Sprintf("%s  %d / %d", v.t(key), count, len(rows))).Style(style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"), style.FontWeight(style.Weight(600)))
			if preview && count > 0 {
				action := "rename.confirm"
				if v.s.RenameUndo() {
					action = "rename.reverse"
				}
				v.primary("confirm-rename", v.t(action), func() { v.op("apply_rename") })
			} else if !preview && undo {
				v.button("review-undo", v.t("rename.undo"), func() { v.op("undo_rename") })
			}
		})
	}
}

func (v extView) renamePage() {
	rows := v.s.RenameRows()
	if v.s.Page == "rename_preview" {
		v.note(v.t("rename.once"))
	}
	p := v.palette
	rowHeight := max(86, p.FontSize*6)
	list := ui.List(rows, func(r capfs.RenameRow) string { return r.From }, func(r capfs.RenameRow, _ ui.ListRow) {
		color := p.Danger
		switch r.Status {
		case "ready", "done":
			color = p.Accent
		case "same", "cancelled":
			color = p.TextMuted
		}
		// Invalid controls must not spoof the host's confirmation labels.
		name := strings.Map(func(c rune) rune {
			if unicode.IsControl(c) || unicode.Is(unicode.Bidi_Control, c) {
				return '�'
			}
			return c
		}, r.Name)
		ui.Column().Style(style.Width(style.Percent(100)), style.Padding(6, 3), style.Gap(4), style.BorderWidth(0, 0, 1, 0), style.BorderColor(p.Border)).Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				ui.Text(filepath.Dir(r.From)).Tooltip(r.From).Style(style.MinWidth(0), style.Grow(1), style.MaxLines(1), style.Ellipsis("…"), style.TextColor(p.TextMuted))
				ui.Text(v.t("rename."+r.Status)).Style(style.TextColor(color), style.FontWeight(style.Weight(600)))
			})
			ui.Text(filepath.Base(r.From)).Selectable().Style(style.Width(style.Percent(100)), style.BreakAll(true), style.TextColor(p.TextMuted))
			ui.Text("→  "+name).Selectable().Style(style.Width(style.Percent(100)), style.BreakAll(true), style.TextColor(p.Text), style.FontWeight(style.Weight(600)))
		})
	}).EstimatedRowHeight(rowHeight).Overscan(1)
	list.Key("rename-rows").Style(style.Width(style.Percent(100)), style.Height(func() float32 {
		return min(float32(len(rows))*rowHeight, max(116, min(370, v.c.Size().Get().Height-292)))
	}))
}

func (v extView) selectionPage() {
	review := v.s.SelectionReview()
	source, target := "ext.original", "ext.output"
	if review.Tool != "" {
		source, target = "ext.dir", "ext.program"
		v.note(v.t("ext.projectNotice"))
	} else {
		size := v.t("ext.imageSize")
		if review.Options.Edge > 0 {
			size = fmt.Sprintf("%d px", review.Options.Edge)
		}
		if review.Options.Quality != 0 {
			size += fmt.Sprintf("  ·  %d%%", review.Options.Quality)
		}
		ui.Text(strings.ToUpper(review.Options.Format) + "  ·  " + size).Style(style.FontWeight(style.Weight(600)))
		v.note(v.t("ext.imageNotice"))
	}
	for _, pair := range [][2]string{{source, review.Source}, {target, review.Destination}} {
		v.section(func() {
			v.note(v.t(pair[0]))
			ui.Text(pair[1]).Selectable().Style(style.Width(style.Percent(100)), style.TextColor(v.palette.Text), style.BreakAll(true))
		})
	}
}
