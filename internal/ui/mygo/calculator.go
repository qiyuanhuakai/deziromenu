package mygoui

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
)

// A key edits only this field. Evaluations still use the ordinary isolated
// query path and late answers cannot be inserted into a subsequent edit.
func (v extView) queryKeypad(input *ui.TextInputElement, sig *ui.Signal[string], layout *extension.Keypad, calculator bool) {
	p := v.palette
	colors := DeriveSemanticColors(p.Dark, p)
	pending := ui.NewSignal("")
	input.Placeholder(layout.Placeholder)
	input.Element.Style(style.Height(controlHeight(p)+9), style.FontSize(p.FontSize+3))
	type response struct {
		query, display, answer, copy string
		ready, busy                  bool
	}
	result := ui.NewMemo(func() response {
		q := sig.Get()
		r := response{query: q, display: "…", ready: true}
		current, ok := v.queryResult(q)
		switch {
		case strings.TrimSpace(q) == "":
			r.display = layout.Hint
			if calculator {
				r.display = v.t("calc.hint")
			}
		case !ok || input.Composing() || current.busy:
			r.ready = false
			r.busy = ok && current.busy
		case current.s.Error != "":
			r.display = current.s.Error
		default:
			o := current.s.Result
			r.display, r.answer = o.Title, o.Answer
			for _, choice := range o.Actions {
				if choice.Kind == "clipboard.write_text" && o.Session != "" {
					r.copy = choice.ID
					if calculator && r.answer == "" {
						r.answer = o.Title
					}
					break
				}
			}
		}
		return r
	})
	ui.Watch(sig.Get, func(next, prev string) {
		if pending.Peek() != "" && pending.Peek() != next {
			pending.Set("")
		}
	})
	// '=' can precede the debounce timer and worker reply. Consume only
	// the answer for the exact text present when the user pressed it.
	ui.Watch(func() response {
		text := pending.Get()
		if text == "" {
			return response{}
		}
		r := result.Get()
		if r.query == text && r.ready {
			return r
		}
		return response{}
	}, func(r, _ response) {
		request := pending.Peek()
		if request == "" {
			return
		}
		pending.Set("")
		if request != r.query || r.answer == "" || request != sig.Peek() || input.Composing() {
			return
		}
		// A converted quantity such as "2048 MiB" isn't a standalone
		// expression. Keep the valid conversion and its copy action.
		if calculator && strings.ContainsRune(r.answer, ' ') {
			input.SetTextSelection(0, utf8.RuneCountInString(r.query))
			return
		}
		input.ReplaceText(0, math.MaxInt, r.answer)
		input.SetTextSelection(0, utf8.RuneCountInString(r.answer))
	})
	equal := func() {
		if !input.Composing() {
			pending.Set(sig.Peek())
			input.Focus()
		}
	}
	input.OnSubmit(equal)
	input.OnTextKey(func(k ui.TextKey) bool {
		if calculator && !input.Composing() && k.Mods == 0 && k.Key == ui.KeyEqual {
			equal()
			return true
		}
		return false
	})
	ui.Row().Key("calc-output").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Height(controlHeight(p)+4), style.Gap(8)).Children(func() {
		ui.Dynamic(func() {
			r := result.Get()
			size, color := p.FontSize, p.TextMuted
			if r.answer != "" {
				size, color = p.FontSize+5, p.Accent
			}
			ui.Text(r.display).Tooltip(r.display).Style(style.Grow(1), style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"), style.TextColor(color), style.FontSize(size), style.FontWeight(style.Weight(600)))
			if r.busy {
				secondary(v.c, v.t("modal.cancel"), false).OnClick(func() { pending.Set(""); v.op("cancel") })
				return
			}
			if r.copy == "" && !calculator {
				return
			}
			secondary(v.c, v.t("calc.copy"), r.copy == "").Key("calc-copy").OnClick(func() {
				if active, ok := v.queryResult(sig.Peek()); ok && !active.busy && r.copy != "" && sig.Peek() == r.query && !input.Composing() {
					active.submit("", r.copy)
				}
			})
		})
	})
	title := v.s.Descriptor.Title
	if calculator {
		title = v.t("builtin.calculator")
	}
	ui.Column().Key("calc-keypad").Role(ui.RoleToolbar).Label(title).Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
		for _, keys := range layout.Rows {
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				for _, key := range keys {
					op, arg := layout.Binding(key)
					btn := textButton(v.c, key, false, op == "accept", op == "clear").Key("calc-key-"+key).Style(
						style.Basis(0), style.Grow(1), style.MinWidth(0), style.Padding(0), style.Height(controlHeight(p)+2))
					if op == "operator" || op == "backspace" || op == "clear" {
						btn.Style(style.Background(colors.AccentSoft))
					} else if op == "wrap" || op == "close" {
						btn.Style(style.Background(colors.SurfaceAlt))
					}
					switch op {
					case "clear":
						btn.Tooltip(v.t("calc.clear"))
					case "backspace":
						btn.Tooltip(v.t("calc.delete"))
					case "accept":
						btn.Tooltip(v.t("calc.equal"))
					}
					btn.OnClick(func() {
						if input.Composing() {
							return
						}
						if op == "accept" {
							equal()
							return
						}
						pending.Set("")
						editKey(input, sig.Peek(), op, arg)
						input.Focus()
					})
				}
			})
		}
	})
	if len(layout.Samples) == 0 {
		return
	}
	v.row(func() {
		if calculator {
			ui.Text(v.t("calc.convert")).Style(style.FontSize(p.FontSize-1), style.TextColor(p.TextMuted))
		}
		for _, sample := range layout.Samples {
			v.l.renderCompactChip("calc-unit-"+sample, sample, false, p, colors, func() {
				if input.Composing() {
					return
				}
				pending.Set("")
				input.ReplaceText(0, math.MaxInt, sample)
				input.SetTextSelection(0, utf8.RuneCountInString(strings.SplitN(sample, " ", 2)[0]))
				input.Focus()
			})
		}
	})
}

func editKey(input *ui.TextInputElement, text, op, key string) {
	r := []rune(text)
	a, b := input.TextSelection()
	a, b = min(a, b, len(r)), min(max(a, b), len(r))
	value := string(r[a:b])
	switch op {
	case "clear":
		input.ReplaceText(0, math.MaxInt, "")
		return
	case "backspace":
		if a == b && a > 0 {
			if r[a-1] == '(' && b < len(r) && r[b] == ')' {
				b++
			}
			a--
		}
		input.ReplaceText(a, b, "")
		return
	case "wrap":
		input.ReplaceText(a, b, key+"("+value+")")
		if a == b {
			caret := a + utf8.RuneCountInString(key) + 1
			input.SetTextSelection(caret, caret)
		}
		return
	case "close":
		key = ")"
		if a == b && b < len(r) && r[b] == ')' {
			input.SetTextSelection(b+1, b+1)
			return
		}
	case "operator":
		if value != "" {
			key = "(" + value + ")" + key
		}
	}
	input.ReplaceText(a, b, key)
}
