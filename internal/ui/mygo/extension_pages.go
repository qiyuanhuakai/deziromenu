package mygoui

import (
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
		if !d.visible(a, false) {
			continue
		}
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
	if v.busy || v.l.composing.Load() || v.draft.composing() || v.l.vm.Peek().ExtensionBusy {
		return
	}
	var args map[string]any
	var e error
	if v.s.Page != "query" {
		args, e = v.draft.arguments()
	}
	if e != nil {
		v.draft.warning.Set("ext.invalid")
		v.draft.scroll("panel").ScrollTo(0, 0)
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
	first := d.firstTextField()
	for n, a := range d.fields {
		if a.When == "" {
			v.formField(a, n == first)
			continue
		}
		ui.Dynamic(func() {
			if d.visible(a, true) {
				v.formField(a, false)
			}
		})
	}
}
func (v extView) formField(a command.Arg, auto bool) {
	d := v.draft
	label := a.Title
	if label == "" {
		label = a.Name
	}
	if a.Required {
		label += " *"
	}
	ui.Column().Key("param-"+a.Name).Style(style.Width(style.Percent(100)), style.Gap(5)).Children(func() {
		if a.Type != "boolean" {
			v.uk.form().Label(v.c, label).Style(style.FontSize(max(12, v.palette.FontSize-1)))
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
				if v.s.Page == "result" && len(v.s.Result.Actions) == 1 && v.s.Result.Actions[0].Kind == "submit" {
					v.submit("", v.s.Result.Actions[0].ID)
				}
			}
			if a.Multiline {
				field := v.uk.inputs().TextArea(v.c, d.values[a.Name], label)
				field.Style(style.Width(style.Percent(100)), style.FontSize(v.palette.FontSize), style.Height(max(108, v.palette.FontSize*6)))
				v.trackInput(a.Name, field, field.Element, func(a, b int) { field.SetTextSelection(a, b) }, auto)
			} else {
				field := v.uk.inputs().TextField(v.c, d.values[a.Name], label)
				field.Password(a.Sensitive).OnSubmit(submit).Style(style.Width(style.Percent(100)), fieldType(v.c), style.Height(controlHeight(v.palette)))
				v.trackInput(a.Name, field, field.Element, func(a, b int) { field.SetTextSelection(a, b) }, auto)
			}
		}
	})
}
func (v extView) renderPage() {
	o := v.s.Result
	if o.Title != "" && v.s.Page == "query" {
		ui.Text(o.Title).Tooltip(o.Title).Style(style.Width(style.Percent(100)), style.FontWeight(style.Weight(600)), style.MaxLines(1), style.Ellipsis("…"))
	}
	if o.Truncated {
		v.note(v.t("ext.more"))
	}
	if (o.Type == "list" || o.Type == "table" || o.Type == "grid") && len(o.Items) > 0 {
		v.listPage(o.Items)
		return
	}
	if o.Text != "" {
		v.uk.inputs().TextArea(v.c, ui.NewSignal(o.Text), v.t("ext.titleView")).ReadOnly(true).Style(style.Width(style.Percent(100)), style.FontSize(v.palette.FontSize), style.Height(v.outputHeight(o.Text)))
	} else if o.Type == "grid" || o.Type == "table" || o.Type == "list" {
		v.note(v.t("search.no_results.title"))
	}
	if !v.fixedChoices() {
		v.resultChoices()
	}
}

func (v extView) outputHeight(text string) float32 {
	font := v.palette.FontSize
	width := max(84, min(540, v.c.Size().Get().Width-126))
	lines := 0
	for line := range strings.SplitSeq(text, "\n") {
		lines += 1 + int(float32(len([]rune(line)))*font/width)
		if lines >= 8 {
			break
		}
	}
	return min(max(controlHeight(v.palette)+10, 22+float32(lines)*font*1.5), max(78, min(224, v.c.Size().Get().Height-271)))
}

func (v extView) fixedChoices() bool {
	if v.s.Page != "result" {
		return false
	}
	o := v.s.Result
	if len(o.Actions) > 0 {
		return len(o.Actions) == 1 && o.Actions[0].Group == "" && len(o.Items) == 0
	}
	if len(o.Items) == 0 {
		return false
	}
	for _, r := range o.Items {
		if len(r.Actions) != 1 || r.Actions[0].Group != "" {
			return false
		}
	}
	return true
}

func (v extView) resultChoices() {
	o := v.s.Result
	if rows := o.Items; len(rows) > 0 {
		ui.Dynamic(func() {
			r := rows[min(len(rows)-1, v.draft.offset.Get())]
			v.choices(r.ID, r.Actions)
		})
	}
	v.choices("", o.Actions)
}

func (v extView) choices(item string, choices []command.Choice) {
	if len(choices) == 0 {
		return
	}
	for len(choices) > 0 {
		group := choices[0].Group
		n := 1
		for n < len(choices) && choices[n].Group == group {
			n++
		}
		part := choices[:n]
		choices = choices[n:]
		if group != "" {
			v.note(group)
		}
		v.row(func() {
			for _, a := range part {
				title := a.Title
				if a.Kind == "submit" && a.ID == "submit" && title == "Submit" {
					title = v.t("ext.run")
				}
				if strings.HasPrefix(a.Kind, "open.") || a.Kind == "clipboard.write_text" {
					title += " ↗"
				}
				show := v.button
				if a.Kind == "submit" {
					show = v.primary
				}
				show("ext-action-"+item+"-"+a.ID, title, func() { v.submit(item, a.ID) })
			}
		})
	}
}
func (v extView) listPage(rows []command.Row) {
	d := v.draft
	o := v.s.Result
	if len(d.rows) > 0 && &d.rows[0] != &rows[0] {
		id := d.rows[min(len(d.rows)-1, d.offset.Peek())].ID
		position := 0
		for n, r := range rows {
			if r.ID == id {
				position = n
				break
			}
		}
		d.offset.Set(position)
	}
	d.rows = rows
	if o.Text != "" {
		v.note(o.Text)
	}
	cols := 1
	if o.Type == "grid" {
		cols = o.GridColumns
		if cols == 0 {
			cols = 3
		}
		cols = min(cols, max(1, int(min(v.c.Size().Get().Width-100, 568)/max(106, v.palette.FontSize*7))))
	}
	step := max(1, 4*cols)
	move := func(delta int) {
		if !v.l.composing.Load() && !d.composing() {
			d.offset.Set(max(0, min(len(rows)-1, d.offset.Peek()+delta)))
		}
	}
	v.backdrop.OverlayShortcut(0, ui.KeyDown, func() { move(cols) })
	v.backdrop.OverlayShortcut(0, ui.KeyUp, func() { move(-cols) })
	if cols > 1 && v.s.Page != "query" {
		v.backdrop.OverlayShortcut(0, ui.KeyLeft, func() { move(-1) })
		v.backdrop.OverlayShortcut(0, ui.KeyRight, func() { move(1) })
	}
	v.backdrop.OverlayShortcut(0, ui.KeyPageDown, func() { move(step) })
	v.backdrop.OverlayShortcut(0, ui.KeyPageUp, func() { move(-step) })
	v.backdrop.OverlayShortcut(0, ui.KeyEnter, func() {
		row := rows[min(d.offset.Peek(), len(rows)-1)]
		if len(row.Actions) == 1 {
			v.submit(row.ID, row.Actions[0].ID)
		}
	})
	p := v.palette
	compact := len(o.Columns) > 0 && min(568, v.c.Size().Get().Width-90) < float32(len(o.Columns))*max(98, p.FontSize*6)
	if o.Type == "table" && !compact {
		ui.Row().Key("ext-table-heading").Style(style.Width(style.Percent(100)), style.Gap(8), style.Padding(4, 12)).Children(func() {
			for _, header := range o.Columns {
				ui.Text(header).Tooltip(header).Style(style.Basis(0), style.Grow(1), style.MinWidth(0), style.FontWeight(style.Weight(600)), style.MaxLines(1), style.Ellipsis("…"))
			}
		})
	}
	var lines [][]command.Row
	for n := 0; n < len(rows); n += cols {
		lines = append(lines, rows[n:min(len(rows), n+cols)])
	}
	colors := DeriveSemanticColors(p.Dark, p)
	rowHeight := max(48, p.FontSize*3.6)
	if cols > 1 {
		rowHeight = max(84, p.FontSize*5)
	}
	list := ui.List(lines, func(r []command.Row) string { return r[0].ID }, func(line []command.Row, h ui.ListRow) {
		ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6), style.Padding(2, 4, 2, 0)).Children(func() {
			for c, r := range line {
				index := h.Index()*cols + c
				chosen := func() bool { return d.offset.Get() == index }
				ui.Column().Key("row-"+r.ID).Role(ui.RoleButton).Label(r.Title+" "+strings.Join(r.Cells, " ")).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Padding(7, 10), style.Gap(3), style.Radius(9), style.BorderWidth(1),
					style.BorderColor(func() style.Color {
						if chosen() {
							return p.Accent
						}
						return p.Border
					}),
					style.Background(func() style.Color {
						if chosen() {
							return colors.AccentSoft
						}
						return colors.SurfaceAlt
					})).OnClick(func() { d.offset.Set(index) }).Children(func() {
					if r.Group != "" && (index == 0 || rows[index-1].Group != r.Group) {
						v.note(r.Group)
					}
					if r.Color != "" {
						ui.Box().Label(r.Color).Style(style.Width(style.Percent(100)), style.Height(32), style.Radius(6), style.Background(style.Hex(r.Color)), style.BorderWidth(1), style.BorderColor(p.Border))
					}
					if len(r.Cells) > 0 {
						if compact {
							for n, cell := range r.Cells {
								ui.Text(o.Columns[n]+"   "+cell).Style(style.Width(style.Percent(100)), style.BreakAll(true), style.TextColor(p.Text))
							}
						} else {
							ui.Row().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
								for _, cell := range r.Cells {
									ui.Text(cell).Tooltip(cell).Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.TextColor(p.Text), style.BreakAll(true))
								}
							})
						}
					} else {
						title := ui.Text(r.Title).Tooltip(r.Title).Style(style.Width(style.Percent(100)), style.MaxLines(2), style.Ellipsis("…"), style.TextColor(p.Text), style.FontWeight(style.Weight(600)))
						if cols > 1 {
							title.Style(style.TextAlign(style.Center))
						}
					}
					if r.Subtitle != "" {
						ui.Text(r.Subtitle).Tooltip(r.Subtitle).Style(style.Width(style.Percent(100)), style.TextColor(p.TextMuted), style.MaxLines(2), style.Ellipsis("…"))
					}
				})
			}
			for n := len(line); n < cols; n++ {
				ui.Box().Style(style.Basis(0), style.Grow(1))
			}
		})
	}).EstimatedRowHeight(rowHeight).Overscan(1)
	list.Element.TrackScroll(d.scroll("rows"))
	list.Key("ext-result-rows").Style(style.Width(style.Percent(100)), style.Height(func() float32 {
		return min(max(116, rowHeight*float32(len(lines))), max(140, min(275, v.c.Size().Get().Height-275)))
	}))
	ui.Watch(d.offset.Get, func(pos, prev int) {
		if pos == prev {
			return
		}
		start, end := list.Visible()
		if pos/cols < start {
			list.ScrollTo(pos/cols, style.Start)
		} else if pos/cols >= end {
			list.ScrollTo(pos/cols, style.End)
		}
	})
	if !v.fixedChoices() {
		v.resultChoices()
	}
}
