package mygoui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/selector"
)

type selectorList struct {
	indices []int
	keys    []any
	query   string
}

type Selector struct {
	catalog   *selector.Catalog
	input     *ui.Signal[string]
	page      *ui.Signal[*selectorList]
	current   *ui.Signal[int]
	focus     *ui.Signal[bool]
	list      patterns.VirtualListState
	loc       i18n.Localizer
	prompt    string
	dark      bool
	composing bool
	complete  func(int)
	finished  bool
}

// A single native view. No LauncherUI, AppCore or desktop service is required.
func NewSelector(input selector.Input, rows []string, lang model.Language, dark bool, finish func(int)) *Selector {
	x := &Selector{catalog: selector.New(rows), input: ui.NewSignal(input.Query), page: ui.NewSignal[*selectorList](nil), current: ui.NewSignal(0), focus: ui.NewSignal(true), loc: i18n.New(lang, ""), prompt: input.Prompt, dark: dark, complete: finish}
	if x.prompt == "" {
		x.prompt = x.loc.T("sel.title")
	}
	x.filter()
	return x
}
func (x *Selector) filter() {
	q := x.input.Peek()
	if old := x.page.Peek(); old != nil && old.query == q {
		return
	}
	page := &selectorList{indices: x.catalog.Filter(q), query: q}
	page.keys = make([]any, len(page.indices))
	for n, id := range page.indices {
		page.keys[n] = id
	}
	x.current.Set(0)
	x.page.Set(page)
	if x.list.List != nil && len(page.keys) > 0 {
		x.list.List.ScrollTo(0, style.Start)
	}
}
func (x *Selector) selectIndex(i int) {
	if x.finished || x.composing {
		return
	}
	x.finished = true
	x.complete(i)
}
func (x *Selector) key(k ui.TextKey) bool {
	if x.composing || k.Mods != 0 {
		return false
	}
	if k.Key == ui.KeyEscape {
		x.selectIndex(-1)
		return true
	}
	page := x.page.Peek()
	size := len(page.indices)
	pos := x.current.Peek()
	switch k.Key {
	case ui.KeyUp:
		pos--
	case ui.KeyDown:
		pos++
	case ui.KeyPageUp:
		pos -= 8
	case ui.KeyPageDown:
		pos += 8
	case ui.KeyEnter:
		if pos >= 0 && pos < size {
			x.selectIndex(page.indices[pos])
		}
		return true
	default:
		return false
	}
	if size > 0 {
		pos = min(size-1, max(0, pos))
		x.current.Set(pos)
		if x.list.List != nil {
			first, last := x.list.List.Visible()
			if pos <= first {
				x.list.List.ScrollTo(pos, style.Start)
			} else if pos >= last-1 {
				x.list.List.ScrollTo(pos, style.End)
			}
		}
	}
	return true
}

func (x *Selector) Render() {
	c := ui.Current()
	prefs := DefaultAppearancePrefs()
	prefs.Material = model.MaterialFlat
	uk, kit, mat := BuildDeziroKit(prefs, x.dark)
	uk.Apply(c)
	p := *c.Theme()
	ApplyMaterialPalette(&p, mat)
	c.SetTheme(&p)
	sem := DeriveSemanticColors(mat.Dark, kit.Theme(c))
	c.SetMotion(ui.MotionReduced)
	ui.Column().Key("select").Role(ui.RoleRegion).Label(x.prompt).Style(
		style.Width(style.Percent(100)), style.Height(style.Percent(100)), style.Padding(14, 16), style.Gap(9),
		style.Font(mat.FontStack), style.FontSize(14), style.Background(mat.CanvasBgForOpacity(1)), style.TextColor(p.Text),
	).Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Width(style.Percent(100)), style.Gap(10)).Children(func() {
			ui.Icon(svgSearch).Style(style.Width(17), style.Height(17), style.TextColor(p.Accent))
			ui.Text(x.prompt).Style(style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.FontWeight(style.Weight(600)), style.Ellipsis("…"))
			ui.Dynamic(func() {
				n := len(x.page.Get().indices)
				ui.Text(fmt.Sprintf("%d / %d", min(x.current.Get()+1, n), n)).Style(style.TextColor(p.TextMuted), style.FontSize(12))
			})
			uk.IconButton(c, "close", x.loc.T("nav.close"), false, false).Key("cancel").OnClick(func() { x.selectIndex(-1) })
		})
		uk.ClipboardSearch(c, uikit.HeaderOptions{Query: x.input, FocusQuery: x.focus, Placeholder: x.loc.T("sel.filter"), OnQueryKey: x.key, OnQueryEdit: func(composing bool) {
			x.composing = composing
			if !composing {
				x.filter()
			}
		}})
		patterns.VirtualList(&x.list, patterns.VirtualListOptions{
			Items: func() []any { return x.page.Get().keys },
			Label: x.prompt, Gap: 2,
			Empty: func() {
				ui.Text(x.loc.T("search.no_results.title")).Style(style.Padding(16), style.TextColor(p.TextMuted))
			},
			Row: func(row ui.ListRow) {
				i := ui.Untrack(row.Index)
				page := x.page.Peek()
				if i < 0 || i >= len(page.indices) {
					return
				}
				index := page.indices[i]
				label := x.catalog.Rows[index]
				if label == "" {
					label = x.loc.T("sel.empty")
				}
				active := func() bool { return x.current.Get() == row.Index() }
				ui.Row().Key(fmt.Sprintf("choice-%d", index)).Role(ui.RoleListItem).Label(label).AccessSelected(active).
					Tooltip(label).Style(style.Align(style.Center), style.Width(style.Percent(100)), style.Height(37), style.Padding(4, 11),
					style.Radius(9), style.BorderWidth(1), style.Cursor(style.CursorPointer), style.Gap(12),
					style.Dynamic(func() style.Attr {
						if active() {
							return style.Of(style.BorderColor(p.Accent), style.Background(sem.AccentSoft))
						}
						return style.Of(style.BorderColor(style.Transparent), style.Hover(style.Background(sem.AccentSoft)))
					})).OnClick(func() {
					n := ui.Untrack(row.Index)
					items := x.page.Peek().indices
					if n >= 0 && n < len(items) && items[n] == index {
						x.selectIndex(index)
					}
				}).Children(func() {
					ui.Text(fmt.Sprintf("%d", index+1)).Style(style.MinWidth(27), style.TextColor(p.TextMuted), style.FontSize(11))
					ui.Dynamic(func() {
						before, hit, after := x.catalog.Highlight(index, x.page.Get().query)
						if x.catalog.Rows[index] == "" {
							before = label
						}
						ui.RichText(func() {
							if before != "" {
								ui.Text(before)
							}
							if hit != "" {
								ui.Text(hit).Style(style.TextColor(p.Accent), style.FontWeight(style.Weight(700)))
							}
							if after != "" {
								ui.Text(after)
							}
						}).Style(style.MinWidth(0), style.Grow(1), style.MaxLines(1), style.Ellipsis("…"))
					})
				})
			},
		}).Key("choices").Style(style.Width(style.Percent(100)), style.Grow(1), style.MinHeight(0))
		ui.Text(x.loc.T("sel.hint")).Style(style.TextColor(p.TextMuted), style.FontSize(12))
	})
}
