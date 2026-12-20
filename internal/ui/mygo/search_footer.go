package mygoui

import (
	"math"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

type footerKeys struct {
	command                 bool
	scope                   model.SearchScope
	search, actions, reveal model.HotkeyBinding
}

func (k footerKeys) hints(loc i18n.Localizer) []string {
	enter, space, esc := loc.T("shortcut.hint.enter"), loc.T("shortcut.hint.space"), loc.T("shortcut.hint.esc")
	actions := strings.TrimSpace(FormatHotkeyBindingLoc(loc, k.actions) + " " + loc.T("cmd.actions"))
	special := loc.Tf("shortcut.hint.reveal", FormatHotkeyBindingLoc(loc, k.reveal))
	if k.command {
		special = loc.T("cmd.hint")
	}
	join := func(values ...string) string { return strings.Join(values, " · ") }
	return []string{
		join(enter, loc.T("prv.space"), special, actions, esc),
		join(enter, space, special, actions, esc),
		join(enter, space, actions, esc),
		join(enter, space, esc),
		join(enter, space),
		enter,
	}
}

func footerStatus(loc i18n.Localizer, scope model.SearchScope, sc scanStatusState, cs contentStatusState) (full, short string, active bool) {
	if cs.ProgressText != "" && (scope == model.ScopeContent || (!sc.Active && cs.Active)) {
		key := "footer.content"
		switch cs.Stage {
		case "dormant":
			key = "footer.content_standby"
		case model.IndexStageLoadingContent:
			key = "footer.content_loading"
		case model.IndexStageCommitting:
			key = "footer.content_saving"
		case model.IndexStageReady:
			key = "footer.content_ready"
		}
		return cs.ProgressText, loc.T(key), cs.Active
	}
	if sc.SummaryText == "" {
		return "", "", false
	}
	key := "footer.indexing"
	switch sc.Stage {
	case model.IndexStageReady:
		key = "footer.ready"
	case model.IndexStageCommitting:
		key = "footer.committing"
	case "paused":
		key = "footer.paused"
	}
	return sc.SummaryText, loc.T(key), sc.Active
}

// Fit whole labels using the selected font, including fallback glyphs and
// customized shortcuts. Never split a key chord or cut off the scan mode.
func fitFooter(room float32, measure func(string) float32, hints []string, full, short, material, hotkey string) (left, status, right string) {
	pick := func(options ...string) string {
		for _, s := range options {
			if s == "" {
				continue
			}
			if w := measure(s); w <= room {
				room -= w
				return s
			}
		}
		return ""
	}
	// First reserve a meaningful state and the summon key. Prefer the full
	// state whenever one keyboard hint still fits alongside it.
	minHint := measure(hints[len(hints)-1])
	if short != "" && measure(short)+measure(hotkey) > room {
		status = pick(short)
	}
	right = pick(hotkey)
	if status == "" && full != "" {
		if measure(full)+minHint <= room {
			status = pick(full)
		} else {
			status = pick(short, full)
		}
	}
	left = pick(hints...)
	if material != "" && left == hints[0] {
		withMaterial := material
		if right != "" {
			withMaterial += " · " + right
		}
		if measure(withMaterial)-measure(right) <= room {
			right = withMaterial
		}
	}
	return
}

func searchFooterFont(mat MaterialSpec) float32   { return float32(max(10, mat.Tokens.FontSize-2)) }
func searchFooterHeight(mat MaterialSpec) float32 { return max(24, searchFooterFont(mat)*1.5+6) }

func (l *LauncherUI) renderSearchFooter(c *ui.Context, palette *ui.Theme, sem SemanticColors, mat MaterialSpec, loc i18n.Localizer) {
	const gap = 10
	font := searchFooterFont(mat)
	row := ui.Row().Key("search-footer").Style(
		style.Width(style.Percent(100)), style.Height(searchFooterHeight(mat)),
		style.Padding(2, 4, 0, 4), style.BorderWidth(1, 0, 0, 0), style.BorderColor(sem.Divider),
		style.Align(style.Center), style.Gap(gap), style.Shrink(0))
	width := row.Size()
	keys := ui.NewMemo(func() footerKeys {
		vm := l.vm.Get()
		if vm == nil {
			return footerKeys{}
		}
		return footerKeys{vm.CommandMode, vm.Scope, vm.SearchHotkey, vm.ActionShortcuts[model.ShortcutActions], vm.ActionShortcuts[model.ShortcutRevealItem]}
	})
	material := loc.T("settings.material." + string(mat.Material))
	row.Children(func() {
		ui.Dynamic(func() {
			k := keys.Get()
			hints := k.hints(loc)
			full, short, active := footerStatus(loc, k.scope, l.scanStatusSig.Get(), l.contentStatusSig.Get())
			measure := func(s string) float32 {
				if s == "" {
					return 0
				}
				return float32(math.Ceil(float64(c.ShapeText(s, style.FontSize(font), 0).Width)))
			}
			// Row.Size is zero before the first layout. Use the same inset
			// as search-surface for that frame only, then the actual box.
			w := width.Get().Width
			if w <= 0 {
				w = c.Size().Get().Width - 2*float32(mat.Tokens.Padding+6)
			}
			left, status, right := fitFooter(w-8-2*gap-6, measure, hints, full, short, material, FormatHotkeyBindingLoc(loc, k.search))
			text := style.Of(style.FontSize(font), style.MaxLines(1), style.Shrink(0), style.TextColor(palette.TextMuted))
			ui.Text(left).Key("search-footer-hints").Tooltip(hints[0]).Style(text, style.Grow(1))
			if status != "" {
				color := palette.TextMuted
				if active {
					color = palette.Accent
				}
				ui.Text(status).Key("search-footer-scan-progress").Tooltip(full).Style(text, style.TextColor(color))
			}
			if right != "" {
				ui.Text(right).Key("search-footer-hotkey").Tooltip(material + " · " + FormatHotkeyBindingLoc(loc, k.search)).Style(text)
			}
		})
	})
}
