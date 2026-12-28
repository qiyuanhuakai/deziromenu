package mygoui

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// These are inert source snippets. Completion never starts the worker.
var menuExamples = []string{
	"menu.context().selection", "menu.context().selected", "menu.context().language",
	"menu.result.detail{text=args.text}", "menu.result.list{items={{id='1',title='Hello'}}}",
	"menu.result.table{columns={'A','B'},items={{id='1',cells={'a','b'}}}}",
	"menu.result.grid{items={{id='1',title='Hello'}}}",
	"menu.result.buttons{actions={{id='ok',title='OK'}}}",
	"menu.result.form{fields={{name='value',type='text'}}}",
	"menu.result.rename{names={'new.txt'}}", "menu.config.get('key')",
	"menu.clipboard.read_text()", "menu.clipboard.write_text(args.text)",
	"menu.storage.get('key')", "menu.storage.set('key', args.text)",
	"menu.fs.read(menu.context().selected.path)", "menu.search.apps(args.query)",
	"menu.json.pretty(args.text)", "menu.json.compact(args.text)", "menu.url.encode(args.text)", "menu.url.decode(args.text)",
	"menu.regex.find('[0-9]+', args.text)", "menu.text.diff(args.first, args.second)",
	"menu.time.convert('0', 's', 'UTC', 'Asia/Shanghai')", "menu.time.days('2024-02-28', '2024-03-01')",
	"menu.open.url('https://example.com')",
}

func completions(value string, caret int) (int, []string) {
	text := []rune(value)
	end := max(0, min(caret, len(text)))
	start := end
	for start > 0 {
		r := text[start-1]
		if r != '_' && r != '.' && (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') {
			break
		}
		start--
	}
	prefix := string(text[start:end])
	if prefix == "" {
		return end, menuExamples
	}
	var out []string
	for _, snippet := range menuExamples {
		if strings.HasPrefix(snippet, prefix) {
			out = append(out, snippet)
		}
	}
	if len(out) == 0 {
		return end, menuExamples
	}
	return start, out
}

func (v extView) codeArea(name string, code *ui.Signal[string], readOnly bool) {
	field := v.uk.inputs().TextArea(v.c, code, name)
	height := float32(207)
	if readOnly {
		height = 315
	}
	field.ReadOnly(readOnly).Style(style.Width(style.Percent(100)), style.Height(height), style.Font("Cascadia Mono, Consolas, DejaVu Sans Mono, monospace"))
	if readOnly {
		return
	}
	v.trackInput("code:"+name, field, field.Element, func(a, b int) { field.SetTextSelection(a, b) }, false)
	if !strings.HasSuffix(name, ".lua") {
		return
	}
	type hint struct {
		at, to  int
		before  string
		choices []string
	}
	signal := ui.NewSignal[*hint](nil)
	show := func() {
		if field.Composing() {
			return
		}
		if signal.Peek() != nil {
			signal.Set(nil)
			return
		}
		x, y := field.TextSelection()
		value := code.Peek()
		at, choices := completions(value, min(x, y))
		if x != y {
			at = min(x, y)
			choices = menuExamples
		}
		signal.Set(&hint{at: at, to: max(x, y), before: value, choices: choices})
	}
	insert := func(h *hint, snippet string) {
		signal.Set(nil)
		if field.Composing() || code.Peek() != h.before {
			return
		}
		field.ReplaceText(h.at, h.to, snippet)
		caret := h.at + utf8.RuneCountInString(snippet)
		field.SetTextSelection(caret, caret)
		field.Focus()
	}
	field.OnTextKey(func(k ui.TextKey) bool {
		if field.Composing() {
			return false
		}
		if k.Key == ui.KeySpace && k.Mods == ui.Ctrl {
			show()
			return true
		}
		if h := signal.Peek(); h != nil {
			if k.Key == ui.KeyEscape {
				signal.Set(nil)
				return true
			}
			if k.Mods == 0 && (k.Key == ui.KeyTab || k.Key == ui.KeyEnter) {
				insert(h, h.choices[0])
				return true
			}
			signal.Set(nil)
		}
		return false
	})
	v.row(func() {
		v.button("code-complete", v.t("script.api")+"  Ctrl+Space", show)
	})
	ui.Dynamic(func() {
		h := signal.Get()
		if h == nil || code.Get() != h.before || field.Composing() {
			return
		}
		v.note(v.t("script.apitip"))
		v.scroll("api-completions", min(142, float32(len(h.choices))*48), func() {
			for _, snippet := range h.choices {
				secondary(v.c, snippet, false).Key(snippet).Tooltip(snippet).Style(style.Width(style.Percent(100)), style.MinWidth(0)).OnClick(func() { insert(h, snippet) })
			}
		})
	})
}
