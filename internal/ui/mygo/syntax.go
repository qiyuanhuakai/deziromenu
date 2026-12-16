package mygoui

import (
	"math"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

func (l *LauncherUI) dismissSyntax() {
	l.syntaxOpen.Set(false)
	l.syntaxDismissed.Set(true)
	l.searchInput.Focus()
}

func (l *LauncherUI) useSyntax(raw string, option query.Completion) {
	field := l.searchInput
	insert := func(text string) {
		vm := l.vm.Peek()
		if field != l.searchInput || field.Composing() || l.queryText.Peek() != raw ||
			vm == nil || vm.Surface != model.SurfaceSearch || vm.ActiveView != appcore.ViewLauncher ||
			vm.CommandMode || vm.Modal != appcore.ModalNone || vm.Scope == model.ScopeApps {
			return
		}
		field.ReplaceText(option.Start, math.MaxInt, text)
		if option.SelectValue && option.Field != "in" {
			start := option.Start + strings.IndexByte(text, ':') + 1
			field.SetTextSelection(start, option.Start+utf8.RuneCountInString(text))
		}
		l.dismissSyntax()
	}
	if option.Field == "in" {
		l.pickDirectory(i18n.T(l.vm.Peek().ActiveLocale, "dir.pick"), func(path string) {
			insert(option.Text + `"` + strings.ReplaceAll(filepath.ToSlash(path), `"`, `\"`) + `"`)
		})
		return
	}
	insert(option.Text)
}

func (l *LauncherUI) completeSyntax() bool {
	vm := l.vm.Peek()
	if vm == nil || vm.CommandMode || vm.CompactCollapsed() || vm.Scope == model.ScopeApps || l.syntaxDismissed.Peek() || l.searchInput == nil {
		return false
	}
	a, b := l.searchInput.TextSelection()
	raw := l.queryText.Peek()
	if a != b || b != utf8.RuneCountInString(raw) {
		return false
	}
	opts := query.Suggestions(raw, l.syntaxOpen.Peek())
	if len(opts) == 0 {
		return false
	}
	l.useSyntax(raw, opts[0])
	return true
}

func (l *LauncherUI) renderSyntaxHints(c *ui.Context, sem SemanticColors, loc i18n.Localizer) {
	ui.Dynamic(func() {
		vm := l.vm.Get()
		if vm == nil || vm.CompactCollapsed() || vm.CommandMode || vm.Scope == model.ScopeApps || l.syntaxDismissed.Get() || l.searchInput.Composing() {
			return
		}
		all, raw := l.syntaxOpen.Get(), l.queryText.Get()
		opts := query.Suggestions(raw, all)
		if len(opts) == 0 {
			return
		}
		p := c.Theme()
		label := func(field string) string {
			if field == "in" {
				return loc.T("filter.location")
			}
			return loc.T("filter." + field)
		}
		ui.Row().Key("syntax-hints").Role(ui.RoleToolbar).Label(loc.T("search.syntax")).Style(
			style.Width(style.Percent(100)), style.Gap(5), style.Wrap(true), style.Shrink(0), style.Align(style.Center),
		).Children(func() {
			if !all {
				ui.Text(label(opts[0].Field)).Style(style.TextColor(p.TextMuted), style.FontSize(11))
			}
			for _, opt := range opts {
				name := strings.TrimSpace(opt.Text)
				if all {
					name = label(opt.Field) + " " + name
				}
				if opt.Field == "in" {
					name += "…"
				}
				l.renderCompactChip("syntax-"+strings.TrimSpace(opt.Text), name, false, p, sem, func() { l.useSyntax(raw, opt) })
			}
			if !all {
				ui.Text(loc.T("search.complete")).Style(style.TextColor(p.TextMuted), style.FontSize(11))
			}
			renderIconBtn("syntax-hide", svgClose, loc.T("search.syntax.close"), 23, p, sem, false, false, false, l.dismissSyntax)
		})
	})
}
