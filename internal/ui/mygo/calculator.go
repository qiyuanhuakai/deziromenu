package mygoui

import (
	"math"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The keypad is a local text editor. The enabled, digest-matched calculator
// provider remains the sole evaluator and the owner of the copy action.
func (v extView) calculator(input *ui.TextInputElement, sig *ui.Signal[string]) {
	p := v.palette
	colors := DeriveSemanticColors(p.Dark, p)
	pending := ui.NewSignal("")
	input.Placeholder("sqrt(81) + 2^3")
	input.Element.Style(style.Height(controlHeight(p)+9), style.FontSize(p.FontSize+3))
	type response struct {
		query, display, answer, copy string
		ready                        bool
	}
	result := ui.NewMemo(func() response {
		q := sig.Get()
		r := response{query: q, display: "…", ready: true}
		current, ok := v.queryResult(q)
		switch {
		case strings.TrimSpace(q) == "":
			r.display = v.t("calc.hint")
		case !ok || input.Composing() || current.busy:
			r.ready = false
		case current.s.Error != "":
			r.display = current.s.Error
		default:
			o := current.s.Result
			r.display = o.Title
			for _, choice := range o.Actions {
				if choice.Kind == "clipboard.write_text" && o.Session != "" {
					r.answer, r.copy = o.Title, choice.ID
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
		if strings.ContainsRune(r.answer, ' ') {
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
		if !input.Composing() && k.Mods == 0 && k.Key == ui.KeyEqual {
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
			secondary(v.c, v.t("calc.copy"), r.copy == "").Key("calc-copy").OnClick(func() {
				if active, ok := v.queryResult(sig.Peek()); ok && !active.busy && r.copy != "" && sig.Peek() == r.query && !input.Composing() {
					active.submit("", r.copy)
				}
			})
		})
	})
	rows := [][]string{
		{"sin", "cos", "tan", "(", ")", "⌫", "AC"},
		{"√", "x²", "^", "7", "8", "9", "÷"},
		{"ln", "log", "!", "4", "5", "6", "×"},
		{"π", "e", "%", "1", "2", "3", "−"},
		{"rad", "deg", ",", "0", ".", "=", "+"},
	}
	ui.Column().Key("calc-keypad").Role(ui.RoleToolbar).Label(v.t("builtin.calculator")).Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
		for row, keys := range rows {
			ui.Row().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
				for col, key := range keys {
					btn := textButton(v.c, key, false, key == "=", key == "AC").Key("calc-key-"+key).Style(
						style.Basis(0), style.Grow(1), style.MinWidth(0), style.Padding(0), style.Height(controlHeight(p)+2))
					if key != "=" && (col == 6 || row == 0 && col >= 5) {
						btn.Style(style.Background(colors.AccentSoft))
					} else if row == 0 || col < 3 {
						btn.Style(style.Background(colors.SurfaceAlt))
					}
					switch key {
					case "AC":
						btn.Tooltip(v.t("calc.clear"))
					case "⌫":
						btn.Tooltip(v.t("calc.delete"))
					case "=":
						btn.Tooltip(v.t("calc.equal"))
					}
					btn.OnClick(func() {
						if input.Composing() {
							return
						}
						if key == "=" {
							equal()
							return
						}
						pending.Set("")
						calculatorKey(input, sig.Peek(), key)
						input.Focus()
					})
				}
			})
		}
	})
	v.row(func() {
		ui.Text(v.t("calc.convert")).Style(style.FontSize(p.FontSize-1), style.TextColor(p.TextMuted))
		for _, sample := range []string{"12 km → mi", "32 °F → °C", "2 GiB → MiB"} {
			v.l.renderCompactChip("calc-unit-"+sample, sample, false, p, colors, func() {
				if input.Composing() {
					return
				}
				pending.Set("")
				input.ReplaceText(0, math.MaxInt, sample)
				input.SetTextSelection(0, strings.IndexByte(sample, ' '))
				input.Focus()
			})
		}
	})
}

func calculatorKey(input *ui.TextInputElement, text, key string) {
	r := []rune(text)
	a, b := input.TextSelection()
	a, b = min(a, b, len(r)), min(max(a, b), len(r))
	value := string(r[a:b])
	switch key {
	case "AC":
		input.ReplaceText(0, math.MaxInt, "")
		return
	case "⌫":
		if a == b && a > 0 {
			if r[a-1] == '(' && b < len(r) && r[b] == ')' {
				b++
			}
			a--
		}
		input.ReplaceText(a, b, "")
		return
	case "√", "sin", "cos", "tan", "ln", "log", "deg", "rad", "(":
		if key == "√" {
			key = "sqrt"
		}
		if key == "(" {
			key = ""
		}
		input.ReplaceText(a, b, key+"("+value+")")
		if a == b {
			caret := a + len(key) + 1
			input.SetTextSelection(caret, caret)
		}
		return
	case ")":
		if a == b && b < len(r) && r[b] == ')' {
			input.SetTextSelection(b+1, b+1)
			return
		}
	case "x²":
		key = "^2"
	}
	switch key {
	case "+", "−", "×", "÷", "^", "!", "%", "^2":
		if value != "" {
			key = "(" + value + ")" + key
		}
	}
	input.ReplaceText(a, b, key)
}
