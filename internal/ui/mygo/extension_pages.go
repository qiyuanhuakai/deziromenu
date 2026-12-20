package mygoui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
)

func (d *extensionDraft) arguments() (map[string]any, error) {
	values := map[string]any{}
	for _, a := range d.fields {
		if a.Type == "boolean" {
			values[a.Name] = d.flags[a.Name].Peek()
			continue
		}
		text := d.values[a.Name].Peek()
		if text == "" && !a.Required {
			continue
		}
		if a.Type == "number" {
			value, err := strconv.ParseFloat(strings.TrimSpace(text), 64)
			if err != nil {
				return nil, err
			}
			values[a.Name] = value
		} else {
			values[a.Name] = text
		}
	}
	return command.ValidateArgs(d.fields, values)
}
func (v extView) submit(item, action string) {
	if v.busy || v.l.composing.Load() {
		return
	}
	var args map[string]any
	var e error
	if v.s.Page != "query" {
		args, e = v.draft.arguments()
	}
	if e != nil {
		v.draft.warning.Set("ext.invalid")
		return
	}
	v.draft.warning.Set("")
	a := appcore.ExtensionAction{Op: "event", Session: v.s.Result.Session, ActionID: action, ItemID: item, Args: args}
	if v.s.Page == "invoke" {
		a.Op = "submit"
	}
	if v.s.Page == "settings" {
		a.Op = "change"
		a.Change = extension.Change{Operation: "settings", Settings: args}
	}
	v.send(a)
}
func (v extView) form() {
	d := v.draft
	for _, a := range d.fields {
		label := a.Title
		if label == "" {
			label = a.Name
		}
		if a.Required {
			label += " *"
		}
		ui.Column().Key("param-"+a.Name).Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
			if a.Type != "boolean" {
				v.uk.form().Label(v.c, label)
			}
			switch a.Type {
			case "boolean":
				renderThemedCheckbox(v.c, d.flags[a.Name], label)
			case "choice", "select":
				v.selectValue(d.values[a.Name], label, a.Options, nil)
			case "directory", "file":
				v.picker(d.values[a.Name], a.Type == "directory")
			default:
				submit := func() {
					if v.s.Page == "invoke" || v.s.Page == "settings" {
						v.submit("", "")
						return
					}
					if len(v.s.Result.Actions) == 1 && v.s.Result.Actions[0].Kind == "submit" {
						v.submit("", v.s.Result.Actions[0].ID)
					}
				}
				v.uk.inputs().TextField(v.c, d.values[a.Name], label).Password(a.Sensitive).OnSubmit(submit).Style(style.Width(style.Percent(100)))
			}
		})
	}
}
func (v extView) renderPage() {
	s := v.s
	if s.Page != "result" && s.Page != "query" {
		if len(v.draft.fields) > 0 {
			v.scroll("params", min(265, float32(len(v.draft.fields)*82)), v.form)
		}
		text := v.t("ext.run")
		if s.Page == "settings" {
			text = v.t("modal.save")
		}
		v.primary("submit", text, func() { v.submit("", "") })
		return
	}
	o := s.Result
	if o.Title != "" {
		ui.Text(o.Title).Tooltip(o.Title).Style(style.Width(style.Percent(100)), style.FontWeight(style.Weight(600)), style.MaxLines(1), style.Ellipsis("…"))
	}
	if o.Truncated {
		v.note(v.t("ext.more"))
	}
	if o.Type == "list" && len(o.Items) > 0 {
		v.listPage(o.Items)
		return
	}
	v.scroll("ext-content", 250, func() {
		if o.Text != "" {
			v.uk.inputs().TextArea(v.c, ui.NewSignal(o.Text), v.t("ext.titleView")).ReadOnly(true).Style(style.Width(style.Percent(100)), style.Height(170))
		}
		if len(o.Fields) > 0 {
			v.form()
		}
		v.choices("", o.Actions)
	})
}
func (v extView) choices(item string, choices []command.Choice) {
	if len(choices) == 0 {
		return
	}
	v.row(func() {
		for _, a := range choices {
			title := a.Title
			if a.Kind == "submit" && a.ID == "submit" && title == "Submit" {
				title = v.t("ext.run")
			}
			if strings.HasPrefix(a.Kind, "open.") || a.Kind == "clipboard.write_text" {
				title += " ↗"
			}
			v.button("ext-action-"+item+"-"+a.ID, title, func() { v.submit(item, a.ID) })
		}
	})
}
func (v extView) listPage(rows []command.Row) {
	d := v.draft
	const batch = 5
	if len(d.rows) > 0 && len(rows) > 0 && &d.rows[0] != &rows[0] {
		// Preserve selection only when the same stable item still exists.
		id := d.rows[min(len(d.rows)-1, d.offset.Peek())].ID
		pos := 0
		for i, r := range rows {
			if r.ID == id {
				pos = i
				break
			}
		}
		d.offset.Set(pos)
	}
	d.rows = rows
	selectRow := func(delta int) {
		if !v.l.composing.Load() {
			d.offset.Set(max(0, min(len(rows)-1, d.offset.Peek()+delta)))
		}
	}
	v.backdrop.OverlayShortcut(0, ui.KeyDown, func() { selectRow(1) })
	v.backdrop.OverlayShortcut(0, ui.KeyUp, func() { selectRow(-1) })
	v.backdrop.OverlayShortcut(0, ui.KeyPageDown, func() { selectRow(batch) })
	v.backdrop.OverlayShortcut(0, ui.KeyPageUp, func() { selectRow(-batch) })
	v.backdrop.OverlayShortcut(0, ui.KeyEnter, func() {
		row := rows[min(len(rows)-1, d.offset.Peek())]
		if len(row.Actions) == 1 {
			v.submit(row.ID, row.Actions[0].ID)
		}
	})
	ui.Dynamic(func() {
		k := max(0, min(d.offset.Get(), len(rows)-1))
		start := (k / batch) * batch
		group := ""
		v.scroll(fmt.Sprintf("list-%d", start), 224, func() {
			for ix, row := range rows[start:min(len(rows), start+batch)] {
				if group != row.Group {
					group = row.Group
					v.note(group)
				}
				ui.Row().Key("row-"+row.ID).Style(style.Gap(6), style.Width(style.Percent(100)), style.Align(style.Center)).Children(func() {
					f := func() { d.offset.Set(start + ix) }
					if k == ix+start {
						v.primary("select", row.Title, f)
					} else {
						v.button("select", row.Title, f)
					}
					if row.Subtitle != "" {
						ui.Text(row.Subtitle).Tooltip(row.Subtitle).Style(style.Grow(1), style.MinWidth(0), style.MaxLines(2), style.Ellipsis("…"), style.TextColor(v.palette.TextMuted))
					}
				})
			}
		})
		v.row(func() {
			if len(rows) > batch {
				v.button("prev", "‹", func() { selectRow(-batch) })
				v.note(fmt.Sprintf("%d / %d", k+1, len(rows)))
				v.button("next", "›", func() { selectRow(batch) })
			}
		})
		if len(rows[k].Actions)+len(v.s.Result.Actions) > 0 {
			v.scroll("row-actions-"+rows[k].ID, 75, func() { v.choices(rows[k].ID, rows[k].Actions); v.choices("", v.s.Result.Actions) })
		}
	})
}
