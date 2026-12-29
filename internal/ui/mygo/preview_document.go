package mygoui

import (
	"image"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/syntax"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func previewFormat(v *appcore.PreviewPanel) string {
	if v == nil || v.Data == nil || !v.Native || v.EntryKind == library.Snippet || v.Data.Kind != "text" || v.Data.Text == "" {
		return ""
	}
	return v.Data.DocumentFormat()
}

// A row is an inexpensive slice of the document. It spans several short
// lines or part of a single very long line. Only materialised rows get
// text shaping, highlighting, wrapping and UI elements.
type documentRow struct {
	at, line     int
	continuation bool
	body         string
	fence        *documentFence
}

// All fragments share the original span. No rendered row has to be kept
// alive to copy the whole block. A truncated block cannot be copied as full.
type documentFence struct {
	at, start            int
	header, marker, code string
	split, closed        bool
}

func documentRows(text string, rich bool) []documentRow {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	rows := make([]documentRow, 0, min(4096, 1+len(text)/512))
	start, line, first := 0, 1, 1
	continued := false
	var fence *documentFence
	add := func(end int, wrapped bool) {
		if fence != nil && !fence.closed {
			fence.split = true
		}
		rows = append(rows, documentRow{at: start, line: first, continuation: continued, body: text[start:end], fence: fence})
		first, start, continued = line, end, wrapped
	}
	limit, lines := 1536, 8
	if rich {
		limit, lines = 4096, 32
	}
	for i := 0; i < len(text); {
		// Search only inside one chunk, keeping a minified file linear.
		edge := min(len(text), start+limit)
		nl := strings.IndexByte(text[i:edge], '\n')
		if nl < 0 && edge < len(text) {
			for edge > i && !utf8.RuneStart(text[edge]) {
				edge--
			}
			if edge == i {
				add(i, false)
				continue
			}
			if i != start {
				add(i, false)
				continue
			}
			add(edge, true)
			i = edge
			continue
		}
		end := edge
		if nl >= 0 {
			end = i + nl
		}
		blank, closed := false, false
		if rich {
			raw := text[i:end]
			value := strings.TrimLeft(raw, " ")
			blank = strings.TrimSpace(value) == ""
			if (!continued || i != start) && len(raw)-len(value) <= 3 {
				value = strings.TrimRight(value, " \t")
				if fence != nil {
					if strings.HasPrefix(value, fence.marker) && strings.TrimLeft(value, fence.marker[:1]) == "" {
						fence.code = text[fence.start:i]
						fence.closed, closed = true, true
					}
				} else if len(value) < 96 && (strings.HasPrefix(value, "```") || strings.HasPrefix(value, "~~~")) {
					info := strings.TrimLeft(value, value[:1])
					if value[0] != '`' || !strings.Contains(info, "`") {
						if i != start {
							add(i, false)
						}
						fence = &documentFence{at: i, start: min(end+1, len(text)), header: value, marker: value[:len(value)-len(info)]}
					}
				}
			}
		}
		i = end
		if nl >= 0 {
			line++
			i++
		}
		// End Markdown blocks together where possible. A long fenced block
		// reopens on the next row for correct highlighting during a jump.
		if closed || i == len(text) || i == edge || line-first >= lines || rich && blank && fence == nil && (line-first >= 8 || i-start >= 1024) {
			add(i, false)
			if closed {
				fence = nil
			}
		}
	}
	return rows
}

type previewScroller struct{ move func(ui.Key) }

func previewDocument(c *ui.Context, loc i18n.Localizer, text string, data *worker.Preview, numbers, rich bool, scroll **previewScroller, position *int) {
	p := c.Theme()
	name := data.Name
	rows := documentRows(text, rich)
	if len(rows) == 0 {
		return
	}
	var lang *syntax.Language
	if numbers {
		lang = syntax.LanguageFor(name)
	}
	if numbers && strings.EqualFold(filepath.Ext(name), ".svg") {
		lang = syntax.LanguageNamed("xml")
	}
	colors := markdown.DefaultCodeColors()
	opts := previewMarkdownOptions(data, p)
	gutter := float32(len(strconv.Itoa(rows[len(rows)-1].line+8)))*p.FontSize*.68 + 12
	list := ui.List(rows, func(r documentRow) int { return r.at }, func(r documentRow, row ui.ListRow) {
		if rich {
			value := r.body
			options := opts
			if f := r.fence; f != nil && f.split {
				if r.at != f.at {
					value = f.header + "\n" + value
				}
				// Options owns a cache. Never copy it between mounted rows.
				options = &markdown.Options{
					Extensions: opts.Extensions, WrapCode: opts.WrapCode, OnLink: opts.OnLink,
					CodeBlock: func(b *markdown.CodeBlockView) {
						renderFencePart(c, loc, b, f, r.at == f.at)
					},
				}
			}
			if strings.TrimSpace(value) == "" {
				ui.Box().Style(style.Height(4))
				return
			}
			markdown.View(value, options).Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Padding(3, 8, 4, 4))
			return
		}
		code := strings.TrimSuffix(r.body, "\n")
		number := r.line
		state := uint64(0)
		for raw := range strings.SplitSeq(code, "\n") {
			value := strings.ReplaceAll(raw, "\t", "    ")
			if value == "" {
				value = " "
			}
			ui.Row().Style(style.Width(style.Percent(100)), style.MinWidth(0), style.Padding(1, 8, 1, 0), style.Align(style.Start)).Children(func() {
				if numbers {
					label := ""
					if number != r.line || !r.continuation {
						label = strconv.Itoa(number)
					}
					ui.Text(label).Style(style.Width(gutter), style.Shrink(0), style.TextAlign(style.End), style.Padding(0, 9, 0, 0), style.TextColor(p.TextMuted), style.FontSize(max(10, p.FontSize-1)))
				}
				var el ui.Element
				if lang != nil && lang.Tokenizer != nil {
					var tokens []syntax.Token
					tokens, state = lang.Tokenizer.Tokenize(value, state, nil)
					el = ui.Spans(highlightLine(colors, value, tokens))
				} else {
					el = ui.Text(value)
				}
				el.Selectable().Style(style.Grow(1), style.MinWidth(0), style.FontSize(p.FontSize), style.TextColor(p.Text), style.BreakAll(true))
				if numbers {
					el.Style(style.Font("Cascadia Mono, Consolas, DejaVu Sans Mono, monospace"))
				}
			})
			number++
		}
	}).EstimatedRowHeight(max(24, p.FontSize*6)).Overscan(1)
	list.Key("preview-document").Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0), style.MinWidth(0))
	if *position > 0 {
		list.ScrollTo(min(*position, len(rows)-1), style.Start)
	}
	current := &previewScroller{}
	*scroll = current
	current.move = func(k ui.Key) {
		step := max(62, min(390, c.Size().Peek().Height-250))
		switch k {
		case ui.KeyPageUp:
			list.ScrollBy(-step)
		case ui.KeyPageDown:
			list.ScrollBy(step)
		case ui.KeyHome:
			list.ScrollTo(0, style.Start)
		case ui.KeyEnd:
			list.ScrollToEnd()
		}
	}
	ui.OnCleanup(func() {
		*position, _ = list.Visible()
		// A dynamic replacement can mount its list before releasing ours.
		if *scroll == current {
			*scroll = nil
		}
	})
}

func renderFencePart(c *ui.Context, loc i18n.Localizer, b *markdown.CodeBlockView, f *documentFence, first bool) {
	p := c.Theme()
	ui.Column().Style(style.Background(p.Text.Alpha(.04)), style.Radius(6), style.MinWidth(0)).Children(func() {
		if first {
			ui.Row().Style(style.Align(style.Center), style.Padding(4, 10, 0, 10)).Children(func() {
				ui.Text(b.Language).Style(style.TextColor(p.TextMuted), style.FontSize(p.FontSize*.85))
				ui.Spacer()
				if !f.closed {
					return
				}
				label := ui.NewSignal(loc.T("preview.copyBlock"))
				var cancel func()
				ui.OnCleanup(func() {
					if cancel != nil {
						cancel()
					}
				})
				ui.Row().Role(ui.RoleButton).Focusable().Label(loc.T("preview.copyBlock")).Style(
					style.Padding(3, 6), style.Radius(5), style.Cursor(style.CursorPointer), style.Hover(style.Background(p.SurfaceHover)),
				).OnClick(func() {
					c.WriteClipboard(f.code)
					label.Set(loc.T("preview.blockCopied"))
					if cancel != nil {
						cancel()
					}
					cancel = c.After(2*time.Second, func() { label.Set(loc.T("preview.copyBlock")) })
				}).Children(func() {
					ui.Text(label.Get).PassThrough(true).Style(style.TextColor(p.TextMuted), style.FontSize(p.FontSize*.85))
				})
			})
		}
		b.Body()
	})
}

func highlightLine(cc *markdown.CodeColors, line string, tokens []syntax.Token) []ui.Span {
	spans := make([]ui.Span, 0, min(129, len(tokens)+1))
	start := 0
	for _, token := range tokens {
		if len(spans) >= 128 || int(token.Kind) >= len(cc.Tokens) || token.End <= start || token.End > len(line) {
			break
		}
		color := cc.Tokens[token.Kind].Color
		if !color.IsSet() {
			color = cc.Text
		}
		spans = append(spans, ui.Span{Text: line[start:token.End], Style: style.TextColor(color)})
		start = token.End
	}
	if start < len(line) {
		spans = append(spans, ui.Span{Text: line[start:]})
	}
	return spans
}

// Rendering never dereferences document URLs. Inline and display math
// share the worker's bounded masks, tinted lazily for this theme.
func previewMarkdownOptions(data *worker.Preview, p *ui.Theme) *markdown.Options {
	opts := &markdown.Options{Extensions: parser.Default | parser.ExtDollarMath, OnLink: func(string) bool { return true }, WrapCode: true}
	if len(data.Formulas) == 0 {
		return opts
	}
	bitmaps := make(map[string]*ui.Bitmap)
	lookup := func(tex string) (*ui.Bitmap, *worker.PreviewFormula) {
		tex = strings.TrimSpace(tex)
		for i := range data.Formulas {
			f := &data.Formulas[i]
			if f.TeX != tex {
				continue
			}
			if bmp := bitmaps[tex]; bmp != nil {
				return bmp, f
			}
			img := image.NewRGBA(image.Rect(0, 0, f.Width, f.Height))
			tone := p.Text
			for n, a := range f.Alpha {
				at := 4 * n
				img.Pix[at] = byte(uint16(tone.R) * uint16(a) / 255)
				img.Pix[at+1] = byte(uint16(tone.G) * uint16(a) / 255)
				img.Pix[at+2] = byte(uint16(tone.B) * uint16(a) / 255)
				img.Pix[at+3] = a
			}
			bmp := ui.NewBitmap(img)
			bitmaps[tex] = bmp
			return bmp, f
		}
		return nil, nil
	}
	opts.Math = func(tex string) {
		bmp, f := lookup(tex)
		if bmp == nil {
			ui.Text(tex).Selectable().Style(style.TextColor(p.Text), style.BreakAll(true))
			return
		}
		scale := max(16, p.FontSize+2) / 32
		ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.Center)).Children(func() {
			ui.Image(bmp).Fit(ui.Contain).Label(tex).Style(style.Width(float32(f.Width)*scale), style.MaxWidth(style.Percent(100)), style.Height(float32(f.Height)*scale))
		})
	}
	opts.InlineMath = func(tex string, size float32) (markdown.InlineObject, bool) {
		bmp, f := lookup(tex)
		if bmp == nil {
			return markdown.InlineObject{}, false
		}
		scale := min(size/32, 360/float32(f.Width))
		return markdown.InlineObject{
			Width: float32(f.Width) * scale, Height: float32(f.Baseline) * scale, Depth: float32(f.Height-f.Baseline) * scale,
			Draw: func(p *ui.Painter, box ui.Rect) { p.Image(bmp, box, ui.Contain) },
		}, true
	}
	return opts
}
